package auth

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	signin "asm/internal/browser"
	"asm/internal/testutil"
)

func TestLoginDoesNotExposeRawAWSOutput(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(map[bool]string{false: "unknown failure", true: "known service error"}[known], func(t *testing.T) {
			diagnostic := "SYNTHETIC_PRIVATE_DIAGNOSTIC"
			if known {
				diagnostic = "An error occurred (AccessDeniedException) when calling the Login operation: " + diagnostic
			}
			script := "#!/bin/sh\nprintf '%s\\n' 'diagnostic URL https://example.invalid/authorize?SYNTHETIC_PRIVATE_QUERY'\nprintf '%s\\n' '" + diagnostic + "' >&2\nexit 254\n"
			testutil.FakeLoginCommands(t, script, "#!/bin/sh\nexit 99\n")
			output, err := os.CreateTemp(t.TempDir(), "output")
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			originalOut, originalErr := os.Stdout, os.Stderr
			os.Stdout, os.Stderr = output, output
			defer func() { os.Stdout, os.Stderr = originalOut, originalErr }()
			err = runAWSLogin(context.Background(), "synthetic", "synthetic@example.com", os.Environ(), func(context.Context, string, string) (*signin.Browser, error) {
				t.Fatal("unexpected browser")
				return nil, nil
			})
			if err == nil {
				t.Fatal("missing AWS failure")
			}
			if _, seekErr := output.Seek(0, io.SeekStart); seekErr != nil {
				t.Fatal(seekErr)
			}
			data, readErr := io.ReadAll(output)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if strings.Contains(string(data)+err.Error(), "SYNTHETIC_PRIVATE_") || strings.Contains(string(data), "example.invalid") {
				t.Fatal("raw authentication output escaped filtering")
			}
			if strings.Contains(err.Error(), "AccessDeniedException") != known || !strings.Contains(err.Error(), "exit status 254") {
				t.Fatal("safe AWS failure details missing")
			}
		})
	}
}

func TestCanceledLoginDoesNotStartAWSOrBrowser(t *testing.T) {
	testutil.FakeLoginCommands(t, "#!/bin/sh\ntouch \"$HOME/aws-started\"\n", "#!/bin/sh\nexit 99\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = runAWSLogin(ctx, "synthetic", "synthetic@example.com", os.Environ(), func(context.Context, string, string) (*signin.Browser, error) {
		t.Fatal("unexpected browser")
		return nil, nil
	})
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), "aws-started")); !os.IsNotExist(err) {
		t.Fatal("AWS started after cancellation")
	}
}

func TestCanceledSignInDoesNotStartBrowser(t *testing.T) {
	temporary, log := testutil.FakeLoginCommands(t, "#!/bin/sh\nexit 99\n", testutil.FakeBrowser)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	browser, err := signin.OpenSignIn(ctx, "https://example.invalid/authorize?synthetic=1", "synthetic@example.com")
	if browser != nil {
		defer browser.Close()
		t.Fatal("created browser after cancellation")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("sign-in did not preserve cancellation")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("Chrome started after cancellation")
	}
	files, err := os.ReadDir(temporary)
	if err != nil || len(files) != 0 {
		t.Fatal("canceled sign-in left temporary browser data")
	}
}
