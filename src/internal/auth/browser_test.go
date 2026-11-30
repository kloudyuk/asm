package auth

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	signin "asm/internal/browser"
	proc "asm/internal/process"
	"asm/internal/testutil"
)

func TestLoginBrowserLifecycle(t *testing.T) {
	for _, mode := range []string{"success", "AWS failure", "cancel", "browser closed", "rejected URL", "missing URL", "browser start failure"} {
		t.Run(mode, func(t *testing.T) {
			aws := `#!/bin/sh
if [ "$1" != sso ] || [ "$2" != login ]; then exit 90; fi
case " $* " in *' --profile example-prod --no-browser '*) ;; *) exit 91;; esac
printf '%s\n' 'https://oidc.eu-west-1.amazonaws.com/authorize?synthetic=1'
until [ -f "$ASM_TEST_READY" ]; do sleep 0.01; done
`
			chrome := testutil.FakeBrowser
			switch mode {
			case "success":
				aws += "touch \"$ASM_TEST_TOKEN\"\n"
			case "AWS failure":
				aws += "exit 42\n"
			case "cancel", "browser closed":
				aws += "while :; do sleep 1; done\n"
			case "rejected URL":
				aws = "#!/bin/sh\nprintf '%s\\n' 'https://example.com/authorize?synthetic=1'\nwhile :; do sleep 1; done\n"
			case "missing URL":
				aws = "#!/bin/sh\nexit 0\n"
			case "browser start failure":
				chrome = "invalid executable\n"
			}
			if mode == "browser closed" {
				chrome = "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ASM_TEST_CHROME_LOG\"\ntouch \"$ASM_TEST_READY\"\n"
			}
			temporary, log := testutil.FakeLoginCommands(t, aws, chrome)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if mode == "cancel" {
				go func() {
					ticker := time.NewTicker(10 * time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							if _, err := os.Stat(os.Getenv("ASM_TEST_READY")); err == nil {
								cancel()
								return
							}
						}
					}
				}()
			}
			err := runAWSLogin(ctx, "example-prod", "admin@example.com", proc.SessionEnvironment("example-prod"), func(_ context.Context, url, _ string) (*signin.Browser, error) { return signin.OpenDisposable(url) })
			if (err == nil) != (mode == "success") {
				t.Fatalf("error=%v", err)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation error=%v", err)
			}
			if mode == "browser closed" && !strings.Contains(err.Error(), "browser closed") {
				t.Fatalf("error=%v", err)
			}
			if mode == "AWS failure" && !strings.Contains(err.Error(), "exit status 42") {
				t.Fatalf("error=%v", err)
			}
			entries, readErr := os.ReadDir(temporary)
			if readErr != nil || len(entries) != 0 {
				t.Fatalf("temporary browser data retained: %v %v", entries, readErr)
			}
			if mode == "success" {
				data, err := os.ReadFile(log)
				if err != nil || !strings.Contains(string(data), "--incognito\n") || !strings.Contains(string(data), "--no-first-run\n") {
					t.Fatalf("Incognito launch missing: %q %v", data, err)
				}
				if _, err := os.Stat(os.Getenv("ASM_TEST_TOKEN")); err != nil {
					t.Fatal("AWS token removed with browser data")
				}
			}
			if mode == "rejected URL" || mode == "missing URL" || mode == "browser start failure" {
				if _, err := os.Stat(log); !os.IsNotExist(err) {
					t.Fatal("unexpected browser execution")
				}
			}
		})
	}
}

// Exercise signal handling in a child test process so the test runner itself
// never receives SIGINT. Its AWS and Chrome commands are both local fakes.
func TestLoginInterruptCleansBrowser(t *testing.T) {
	chrome := testutil.FakeHintBrowser(t)
	temporary, _ := testutil.FakeLoginCommands(t, `#!/bin/sh
printf '%s\n' 'https://oidc.eu-west-1.amazonaws.com/authorize?synthetic=1'
while :; do sleep 1; done
`, chrome)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLoginSignalHelper$")
	command.Env = append(os.Environ(), "ASM_TEST_LOGIN_SIGNAL=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	testutil.WaitForFile(t, os.Getenv("ASM_TEST_READY"))
	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("interrupted helper: %v", err)
	}
	entries, err := os.ReadDir(temporary)
	if err != nil || len(entries) != 0 {
		t.Fatalf("interruption left temporary data: %v %v", entries, err)
	}
}

func TestLoginSignalHelper(t *testing.T) {
	if os.Getenv("ASM_TEST_LOGIN_SIGNAL") != "1" {
		t.Skip("subprocess helper")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := Login(ctx, "example-prod", "admin@example.com", proc.SessionEnvironment("example-prod")); !errors.Is(err, context.Canceled) {
		t.Fatalf("interruption error=%v", err)
	}
}
