package ssm

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"asm/internal/process"
)

func fakeCommands(t *testing.T, aws, plugin string) string {
	t.Helper()
	bin := t.TempDir()
	for name, script := range map[string]string{"aws": aws, "session-manager-plugin": plugin} {
		if script != "" {
			if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	return bin
}
func value(environment []string, key string) string {
	for _, entry := range environment {
		if val, ok := strings.CutPrefix(entry, key+"="); ok {
			return val
		}
	}
	return ""
}
func TestConnectUsesExplicitArgumentsWithoutShellEvaluation(t *testing.T) {
	bin := fakeCommands(t, "#!/bin/sh\nexit 0\n", "#!/bin/sh\nexit 0\n")
	original := []string{"AWS_PROFILE=selected", "AWS_PAGER=less", "AWS_CLI_AUTO_PROMPT=on", "MARKER=unchanged"}
	saved := append([]string(nil), original...)
	called := false
	err := connect(context.Background(), "selected", "eu-west-1", "i-0123456789abcdef0", original, func(path string, args, environment []string) error {
		called = true
		want := []string{filepath.Join(bin, "aws"), "--profile", "selected", "--region", "eu-west-1", "--no-cli-pager", "--no-cli-auto-prompt", "--cli-connect-timeout", "10", "--cli-read-timeout", "20", "ssm", "start-session", "--target", "i-0123456789abcdef0"}
		if path != want[0] || !reflect.DeepEqual(args, want) {
			t.Fatal("interactive command lost context or used a shell")
		}
		if value(environment, "AWS_PAGER") != "" || value(environment, "AWS_CLI_AUTO_PROMPT") != "off" || value(environment, "AWS_MAX_ATTEMPTS") != "2" {
			t.Fatal("interactive CLI settings not scoped")
		}
		return nil
	})
	if err != nil || !called || !reflect.DeepEqual(original, saved) {
		t.Fatal("connection failed or mutated parent environment")
	}
}
func TestConnectPrerequisitesValidationAndCancellation(t *testing.T) {
	for _, mode := range []string{"missing aws", "missing plugin", "invalid target", "cancelled", "exec failure"} {
		t.Run(mode, func(t *testing.T) {
			aws, plugin := "#!/bin/sh\nexit 0\n", "#!/bin/sh\nexit 0\n"
			if mode == "missing aws" {
				aws = ""
			}
			if mode == "missing plugin" {
				plugin = ""
			}
			bin := fakeCommands(t, aws, plugin)
			t.Setenv("PATH", bin)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				cancel()
			}
			target := "i-01234567"
			if mode == "invalid target" {
				target = "i-123; command"
			}
			called := false
			err := connect(ctx, "selected", "eu-west-1", target, nil, func(string, []string, []string) error { called = true; return errors.New("private-exec-error") })
			if err == nil || strings.Contains(err.Error(), "private-exec-error") {
				t.Fatal("invalid connection accepted or low-level error leaked")
			}
			if mode == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancelled handoff lost cancellation")
			}
			if called != (mode == "exec failure") {
				t.Fatal("invalid connection reached process handoff")
			}
			if mode == "missing plugin" && !strings.Contains(err.Error(), "session-manager-plugin") {
				t.Fatal("missing plugin error has no remediation")
			}
		})
	}
}
func TestExecHandoffPreservesStreamsAndExitStatus(t *testing.T) {
	fakeCommands(t, "#!/bin/sh\nexec session-manager-plugin \"$@\"\n", `#!/bin/sh
printf 'PROFILE=%s REGION=%s\n' "$AWS_PROFILE" "$AWS_REGION"
printf 'ARG=%s\n' "$@"
[ -z "${AWS_ACCESS_KEY_ID+x}" ] || exit 91
IFS= read -r answer
printf 'INPUT=%s\n' "$answer"
exit 7
`)
	t.Setenv("AWS_PROFILE", "parent")
	t.Setenv("AWS_REGION", "eu-west-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "synthetic-parent")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSessionExecHelper$")
	command.Env = append(os.Environ(), "ASM_SSM_EXEC_HELPER=1")
	command.Stdin = strings.NewReader("hello\n")
	data, err := command.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("session exit status lost: %v", err)
	}
	for _, want := range []string{"PROFILE=selected REGION=eu-west-1", "ARG=ssm", "ARG=start-session", "ARG=i-01234567", "INPUT=hello"} {
		if !strings.Contains(string(data), want) {
			t.Fatal("terminal stream or argv lost during handoff")
		}
	}
	if os.Getenv("AWS_PROFILE") != "parent" || os.Getenv("AWS_ACCESS_KEY_ID") != "synthetic-parent" {
		t.Fatal("parent environment changed")
	}
}
func TestSessionExecHelper(t *testing.T) {
	if os.Getenv("ASM_SSM_EXEC_HELPER") != "1" {
		t.Skip("synthetic process handoff helper")
	}
	if err := Connect(context.Background(), "selected", "eu-west-1", "i-01234567", process.SessionEnvironment("selected")); err != nil {
		t.Fatal(err)
	}
	t.Fatal("process handoff unexpectedly returned")
}
