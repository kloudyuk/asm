package testutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const FakeBrowser = `#!/bin/sh
trap 'exit 0' TERM INT
printf '%s\n' "$@" > "$ASM_TEST_CHROME_LOG"
touch "$ASM_TEST_READY"
while :; do sleep 1; done
`

func FakeLoginCommands(t *testing.T, aws, chrome string) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	temporary := filepath.Join(home, "temporary")
	if err := os.Mkdir(temporary, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", temporary)
	log := filepath.Join(home, "chrome.log")
	t.Setenv("ASM_TEST_CHROME_LOG", log)
	t.Setenv("ASM_TEST_READY", filepath.Join(home, "ready"))
	t.Setenv("ASM_TEST_TOKEN", filepath.Join(home, "synthetic-token"))
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"aws": aws, "google-chrome": chrome} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return temporary, log
}

func WaitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("fake process did not become ready")
}
