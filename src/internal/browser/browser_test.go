package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"asm/internal/testutil"
)

func TestDisposableBrowsersAreIndependentAndCleaned(t *testing.T) {
	testutil.FakeLoginCommands(t, "#!/bin/sh\nexit 90\n", testutil.FakeBrowser)
	first, err := OpenDisposable("https://oidc.eu-west-1.amazonaws.com/authorize?synthetic=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := first.Close(); err != nil {
			t.Error(err)
		}
	})
	second, err := OpenDisposable("https://oidc.eu-west-1.amazonaws.com/authorize?synthetic=2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := second.Close(); err != nil {
			t.Error(err)
		}
	})
	if first.directory == second.directory {
		t.Fatal("browser attempts shared a data directory")
	}
	for _, browser := range []*Browser{first, second} {
		info, err := os.Stat(browser.directory)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatal("temporary browser directory is not private")
		}
	}
	if err := os.WriteFile(filepath.Join(first.directory, "cookie"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(second.directory, "cookie")); !os.IsNotExist(err) {
		t.Fatal("browser attempts shared state")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.directory); !os.IsNotExist(err) {
		t.Fatal("closed browser directory retained")
	}
	select {
	case <-second.done:
		t.Fatal("closing one browser stopped another")
	default:
	}
}

func TestDisposableBrowserForcesShutdownWhenNeeded(t *testing.T) {
	_, log := testutil.FakeLoginCommands(t, "#!/bin/sh\nexit 90\n", strings.Replace(testutil.FakeBrowser, "trap 'exit 0' TERM INT", "trap '' TERM INT", 1))
	browser, err := OpenDisposable("https://oidc.eu-west-1.amazonaws.com/authorize")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := browser.Close(); err != nil {
			t.Error(err)
		}
	})
	testutil.WaitForFile(t, log)
	if err := browser.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(browser.directory); !os.IsNotExist(err) {
		t.Fatal("unresponsive browser directory retained")
	}
	select {
	case <-browser.done:
	default:
		t.Fatal("unresponsive browser was not reaped")
	}
}
