package browser

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestChromeOutputDoesNotReachTerminal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	chrome := "#!/bin/sh\nprintf 'browser stdout noise\\n'\nprintf 'browser stderr noise\\n' >&2\ntouch \"$ASM_TEST_CHROME_MARKER\"\n"
	if err := os.WriteFile(filepath.Join(bin, "google-chrome"), []byte(chrome), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	marker := filepath.Join(home, "browser-started")
	t.Setenv("ASM_TEST_CHROME_MARKER", marker)
	outputPath := filepath.Join(home, "terminal-output")
	output, err := os.Create(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	previousStdout, previousStderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = output, output
	defer func() { os.Stdout, os.Stderr = previousStdout, previousStderr }()
	browser, err := OpenDisposable("https://oidc.eu-west-1.amazonaws.com/authorize")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := browser.Close(); err != nil {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			data, err := os.ReadFile(outputPath)
			if err != nil {
				t.Fatal(err)
			}
			if len(data) != 0 {
				t.Fatalf("Chrome output reached terminal: %q", data)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("fake Chrome did not start")
}
