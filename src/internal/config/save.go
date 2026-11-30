package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileSnapshot records file contents and metadata for concurrent-edit detection.
type FileSnapshot struct {
	path   string
	Data   []byte
	exists bool
	mode   os.FileMode
}

// Snapshot reads a regular file or records its absence; symlinks are refused.
func Snapshot(path string) (FileSnapshot, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return FileSnapshot{}, err
	}
	state := FileSnapshot{path: absolute, mode: 0600}
	info, err := os.Lstat(absolute)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if !info.Mode().IsRegular() {
		return state, fmt.Errorf("configuration %s must be a regular file", absolute)
	}
	state.exists = true
	state.mode = info.Mode().Perm()
	state.Data, err = os.ReadFile(absolute)
	return state, err
}

func (state FileSnapshot) unchanged() error {
	current, err := Snapshot(state.path)
	if err != nil {
		return err
	}
	if current.exists != state.exists || !bytes.Equal(current.Data, state.Data) || current.mode != state.mode {
		return fmt.Errorf("configuration %s changed during configure; rerun to review it", state.path)
	}
	return nil
}

func stageFile(path string, data []byte, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".asm-write-")
	if err != nil {
		return "", err
	}
	name := f.Name()
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(name)
		}
	}()
	if err = f.Chmod(mode); err != nil {
		return "", err
	}
	if _, err = f.Write(data); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	ok = true
	return name, nil
}

func backup(state FileSnapshot) (string, error) {
	if !state.exists {
		return "", nil
	}
	path := state.path + ".asm-backup"
	if err := checkBackupPath(path); err != nil {
		return "", err
	}
	staged, err := stageFile(path, state.Data, 0600)
	if err != nil {
		return "", err
	}
	defer os.Remove(staged)
	if err := os.Rename(staged, path); err != nil {
		return "", err
	}
	return path, nil
}

func checkBackupPath(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("backup %s must be a regular file", path)
	}
	return nil
}

// Resolve parent-directory aliases without following a final file symlink.
// Missing parent directories are resolved through their closest existing ancestor.
func resolvedConfigPath(path string) (string, error) {
	parent := filepath.Dir(path)
	tail := []string{filepath.Base(path)}
	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !os.IsNotExist(err) || parent == filepath.Dir(parent) {
			return "", err
		}
		tail = append([]string{filepath.Base(parent)}, tail...)
		parent = filepath.Dir(parent)
	}
}
func numberedBackup(name, base string) bool {
	suffix, ok := strings.CutPrefix(name, base+".asm-backup-")
	return ok && len(suffix) > 0 && len(suffix) <= 10 && strings.IndexFunc(suffix, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
func backupNamespace(path, config string) bool {
	return filepath.Dir(path) == filepath.Dir(config) && (filepath.Base(path) == filepath.Base(config)+".asm-backup" || numberedBackup(filepath.Base(path), filepath.Base(config)))
}

// Retain one previous version. Only recognise asm's fixed backup and numbered
// regular files, never directories, symlinks or similarly named user files.
func pruneBackups(state FileSnapshot) error {
	fixed := state.path + ".asm-backup"
	if err := checkBackupPath(fixed); err != nil {
		return err
	}
	_, err := os.Lstat(fixed)
	keepFixed := err == nil
	entries, err := os.ReadDir(filepath.Dir(state.path))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var numbered []os.FileInfo
	for _, entry := range entries {
		if !numberedBackup(entry.Name(), filepath.Base(state.path)) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			numbered = append(numbered, info)
		}
	}
	keep := -1
	if !keepFixed {
		for index, info := range numbered {
			if keep < 0 || info.ModTime().After(numbered[keep].ModTime()) || (info.ModTime().Equal(numbered[keep].ModTime()) && info.Name() > numbered[keep].Name()) {
				keep = index
			}
		}
	}
	for index, info := range numbered {
		if index == keep {
			continue
		}
		if err := os.Remove(filepath.Join(filepath.Dir(state.path), info.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// SaveConfiguration replaces changed files with one previous version per file,
// rolling back AWS when preferences fail. Unchanged files are not rewritten.
// Original nil data for absent preferences preserves their absence.
func SaveConfiguration(awsFile, prefsFile FileSnapshot, awsData, prefsData []byte) ([]string, error) {
	return saveConfigurationWithRename(awsFile, prefsFile, awsData, prefsData, os.Rename)
}

func saveConfigurationWithRename(awsFile, prefsFile FileSnapshot, awsData, prefsData []byte, rename func(string, string) error) ([]string, error) {
	awsPath, err := resolvedConfigPath(awsFile.path)
	if err != nil {
		return nil, err
	}
	prefsPath, err := resolvedConfigPath(prefsFile.path)
	if err != nil {
		return nil, err
	}
	if awsPath == prefsPath || backupNamespace(awsPath, prefsPath) || backupNamespace(prefsPath, awsPath) {
		return nil, fmt.Errorf("AWS and asm configurations must use different files outside each other's backup namespace")
	}
	if err := awsFile.unchanged(); err != nil {
		return nil, err
	}
	if err := prefsFile.unchanged(); err != nil {
		return nil, err
	}
	awsChanged := !awsFile.exists || !bytes.Equal(awsFile.Data, awsData)
	prefsChanged := !bytes.Equal(prefsFile.Data, prefsData) || (!prefsFile.exists && prefsData != nil)
	if !awsChanged && !prefsChanged {
		return nil, nil
	}
	for _, state := range []FileSnapshot{awsFile, prefsFile} {
		if err := checkBackupPath(state.path + ".asm-backup"); err != nil {
			return nil, err
		}
	}
	var awsTemp, prefsTemp string
	if awsChanged {
		awsTemp, err = stageFile(awsFile.path, awsData, awsFile.mode)
		if err != nil {
			return nil, err
		}
		defer os.Remove(awsTemp)
	}
	if prefsChanged {
		prefsTemp, err = stageFile(prefsFile.path, prefsData, prefsFile.mode)
		if err != nil {
			return nil, err
		}
		defer os.Remove(prefsTemp)
	}
	backups := []string{}
	for index, state := range []FileSnapshot{awsFile, prefsFile} {
		if (index == 0 && !awsChanged) || (index == 1 && !prefsChanged) {
			continue
		}
		name, err := backup(state)
		if err != nil {
			return backups, err
		}
		if name != "" {
			backups = append(backups, name)
		}
	}
	if err := awsFile.unchanged(); err != nil {
		return backups, err
	}
	if err := prefsFile.unchanged(); err != nil {
		return backups, err
	}
	if awsChanged {
		if err := rename(awsTemp, awsFile.path); err != nil {
			return backups, err
		}
	}
	prefsErr := prefsFile.unchanged()
	if prefsErr == nil && prefsChanged {
		prefsErr = rename(prefsTemp, prefsFile.path)
	}
	if err := prefsErr; err != nil {
		if !awsChanged {
			return backups, fmt.Errorf("save asm preferences: %w", err)
		}
		// Roll back only our own write; do not overwrite a concurrent editor.
		current, readErr := os.ReadFile(awsFile.path)
		if readErr != nil || !bytes.Equal(current, awsData) {
			return backups, fmt.Errorf("asm preferences save failed (%v); AWS file changed again; recover using backups", err)
		}
		var rollbackErr error
		if awsFile.exists {
			var rollback string
			rollback, rollbackErr = stageFile(awsFile.path, awsFile.Data, awsFile.mode)
			if rollbackErr == nil {
				rollbackErr = os.Rename(rollback, awsFile.path)
				os.Remove(rollback)
			}
		} else {
			rollbackErr = os.Remove(awsFile.path)
		}
		return backups, errors.Join(fmt.Errorf("save asm preferences: %w", err), rollbackErr)
	}
	for _, state := range []FileSnapshot{awsFile, prefsFile} {
		if err := pruneBackups(state); err != nil {
			return backups, fmt.Errorf("configuration saved, but could not prune old backups: %w", err)
		}
	}
	return backups, nil
}
