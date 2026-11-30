package config

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// LockConfiguration serializes interactive configuration edits by asm.
func LockConfiguration() (func(), error) {
	root, err := Directory()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(root, "configure.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("another asm configuration change is in progress")
	}
	return func() { _ = file.Close() }, nil
}
