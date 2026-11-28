package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func putConfig(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}
func snapshotForTest(t *testing.T, path string) FileSnapshot {
	t.Helper()
	state, err := Snapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	return state
}
func assertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("unexpected file contents at %s", path)
	}
}

func TestSingleBackupRotationAndUnchangedFiles(t *testing.T) {
	dir := t.TempDir()
	aws, prefs := filepath.Join(dir, "aws"), filepath.Join(dir, "prefs")
	putConfig(t, aws, "aws-0")
	putConfig(t, prefs, "prefs-0")
	for _, path := range []string{aws, prefs} {
		putConfig(t, path+".asm-backup-1", "older")
		putConfig(t, path+".asm-backup-2", "newer")
		when := time.Unix(100, 0)
		if err := os.Chtimes(path+".asm-backup-1", when, when); err != nil {
			t.Fatal(err)
		}
	}
	putConfig(t, aws+".asm-backup-notes", "keep unrelated file")
	if err := os.Symlink(aws+".asm-backup-notes", aws+".asm-backup-3"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(aws+".asm-backup-4", 0700); err != nil {
		t.Fatal(err)
	}
	beforePrefs, err := os.Stat(prefs)
	if err != nil {
		t.Fatal(err)
	}
	backups, err := SaveConfiguration(snapshotForTest(t, aws), snapshotForTest(t, prefs), []byte("aws-1"), []byte("prefs-0"))
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 || backups[0] != aws+".asm-backup" {
		t.Fatal("unchanged file was backed up")
	}
	assertFile(t, aws+".asm-backup", "aws-0")
	assertFile(t, prefs+".asm-backup-2", "newer")
	afterPrefs, _ := os.Stat(prefs)
	if !os.SameFile(beforePrefs, afterPrefs) {
		t.Fatal("unchanged preferences were rewritten")
	}
	for _, path := range []string{aws + ".asm-backup-1", aws + ".asm-backup-2", prefs + ".asm-backup-1"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("obsolete numbered backup retained")
		}
	}
	if _, err := SaveConfiguration(snapshotForTest(t, aws), snapshotForTest(t, prefs), []byte("aws-2"), []byte("prefs-1")); err != nil {
		t.Fatal(err)
	}
	assertFile(t, aws+".asm-backup", "aws-1")
	assertFile(t, prefs+".asm-backup", "prefs-0")
	assertFile(t, aws+".asm-backup-notes", "keep unrelated file")
	if info, err := os.Lstat(aws + ".asm-backup-3"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("numbered symlink was pruned")
	}
	if info, err := os.Stat(aws + ".asm-backup-4"); err != nil || !info.IsDir() {
		t.Fatal("numbered directory was pruned")
	}
	if _, err := os.Stat(prefs + ".asm-backup-2"); !os.IsNotExist(err) {
		t.Fatal("old backup survived fixed-backup creation")
	}
	for _, path := range []string{aws + ".asm-backup", prefs + ".asm-backup"} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("unsafe backup permissions")
		}
	}
	backups, err = saveConfigurationWithRename(snapshotForTest(t, aws), snapshotForTest(t, prefs), []byte("aws-2"), []byte("prefs-1"), func(string, string) error { t.Fatal("no-op save renamed a file"); return nil })
	if err != nil || len(backups) != 0 {
		t.Fatal("no-op save generated backups")
	}
	assertFile(t, aws+".asm-backup", "aws-1")
	assertFile(t, prefs+".asm-backup", "prefs-0")
}

func TestFailedSaveRetainsRecoveryCopies(t *testing.T) {
	dir := t.TempDir()
	aws, prefs := filepath.Join(dir, "aws"), filepath.Join(dir, "prefs")
	putConfig(t, aws, "old AWS")
	putConfig(t, prefs, "old prefs")
	putConfig(t, aws+".asm-backup-1", "earlier version")
	_, err := saveConfigurationWithRename(snapshotForTest(t, aws), snapshotForTest(t, prefs), []byte("new AWS"), []byte("new prefs"), func(from, to string) error {
		if to == prefs {
			return errors.New("injected failure")
		}
		return os.Rename(from, to)
	})
	if err == nil {
		t.Fatal("save did not fail")
	}
	assertFile(t, aws, "old AWS")
	assertFile(t, prefs, "old prefs")
	assertFile(t, aws+".asm-backup", "old AWS")
	assertFile(t, aws+".asm-backup-1", "earlier version")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if bytes.HasPrefix([]byte(entry.Name()), []byte(".asm-write-")) {
			t.Fatal("staging file leaked")
		}
	}
}

func TestBackupPathsCannotOverwriteOtherFiles(t *testing.T) {
	for _, mode := range []string{"symlink", "config collision", "numbered collision", "parent alias collision"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			aws, prefs, other := filepath.Join(dir, "aws"), filepath.Join(dir, "prefs"), filepath.Join(dir, "other")
			putConfig(t, aws, "original AWS")
			putConfig(t, other, "unrelated")
			if mode == "config collision" {
				prefs = aws + ".asm-backup"
			} else if mode == "numbered collision" {
				prefs = aws + ".asm-backup-42"
			} else if mode == "parent alias collision" {
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(dir, alias); err != nil {
					t.Fatal(err)
				}
				prefs = filepath.Join(alias, "aws.asm-backup")
			} else {
				if err := os.Symlink(other, aws+".asm-backup"); err != nil {
					t.Fatal(err)
				}
			}
			putConfig(t, prefs, "original prefs")
			if _, err := SaveConfiguration(snapshotForTest(t, aws), snapshotForTest(t, prefs), []byte("new AWS"), []byte("new prefs")); err == nil {
				t.Fatal("unsafe backup path accepted")
			}
			assertFile(t, aws, "original AWS")
			assertFile(t, prefs, "original prefs")
			assertFile(t, other, "unrelated")
		})
	}
}

func TestPreferencesOnlySaveDoesNotRewriteAWS(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			dir := t.TempDir()
			aws, prefs := filepath.Join(dir, "aws"), filepath.Join(dir, "prefs")
			putConfig(t, aws, "AWS unchanged")
			putConfig(t, prefs, "old prefs")
			backups, err := saveConfigurationWithRename(snapshotForTest(t, aws), snapshotForTest(t, prefs), []byte("AWS unchanged"), []byte("new prefs"), func(from, to string) error {
				if to == aws {
					t.Fatal("unchanged AWS config was rewritten")
				}
				if fail {
					return errors.New("injected preferences failure")
				}
				return os.Rename(from, to)
			})
			if (err != nil) != fail || len(backups) != 1 || backups[0] != prefs+".asm-backup" {
				t.Fatal("incorrect preferences-only save outcome")
			}
			assertFile(t, aws, "AWS unchanged")
			assertFile(t, prefs+".asm-backup", "old prefs")
			want := "new prefs"
			if fail {
				want = "old prefs"
			}
			assertFile(t, prefs, want)
		})
	}
}
