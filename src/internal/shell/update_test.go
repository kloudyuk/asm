package shell

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm/internal/auth"
	cfg "asm/internal/config"
	"asm/internal/eks"
	"asm/internal/process"
	"asm/internal/testutil"
)

func TestEKSUpdateReusesWorkflowWithoutLaunchingShell(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "discovery failure", "kubeconfig failure"} {
		t.Run(mode, func(t *testing.T) {
			_, identity := testutil.AuthFixture(t)
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			request, err := os.MkdirTemp(root, "eks.")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("ASM_SHELL_DIRECTORY", root)
			t.Setenv("ASM_SHELL_KIND", "bash")
			path := filepath.Join(request, "update")
			service := auth.Service{Check: func(context.Context, string, cfg.Profile) (auth.Identity, error) { return identity, nil }}
			deps := Dependencies{
				Shell: func(context.Context, []string, io.Reader, io.Writer, io.Writer) error {
					t.Fatal("EKS switch launched a nested shell")
					return nil
				},
				ChooseCluster: func(context.Context, []eks.Cluster, io.Reader, io.Writer) (int, error) {
					if mode == "cancel" {
						return -1, ErrSelectionCancelled
					}
					return 0, nil
				},
				AWS: func(_ context.Context, args, environment []string) ([]byte, error) {
					if arg(args, "--region") != "eu-north-1" {
						t.Fatal("switch ignored selected region")
					}
					if args[1] == "list-clusters" {
						if mode == "discovery failure" {
							return nil, errors.New("synthetic discovery failure")
						}
						return []byte(`{"clusters":["selected-cluster"]}`), nil
					}
					if mode == "kubeconfig failure" {
						return nil, errors.New("synthetic kubeconfig failure")
					}
					return nil, os.WriteFile(arg(args, "--kubeconfig"), []byte("synthetic kubeconfig"), 0600)
				},
			}
			err = Open(context.Background(), "example-prod", Options{EKS: true, Region: "eu-north-1", ShellUpdate: path}, strings.NewReader(""), io.Discard, io.Discard, service, deps)
			if (err != nil) != (strings.Contains(mode, "failure")) {
				t.Fatalf("mode=%s error=%v", mode, err)
			}
			data, readErr := os.ReadFile(path)
			if mode != "success" {
				if !os.IsNotExist(readErr) {
					t.Fatal("unsuccessful switch published an update")
				}
				return
			}
			if readErr != nil || !strings.Contains(string(data), "selected-cluster") || !strings.Contains(string(data), "eu-north-1") {
				t.Fatal("missing context update")
			}
			for _, file := range []string{path, filepath.Join(request, "kubeconfig")} {
				info, err := os.Stat(file)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("switch file missing or not private")
				}
			}
		})
	}
}

func TestShellUpdateRejectsUnsafeDestinationsBeforeAWS(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	request, err := os.MkdirTemp(root, "eks.")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASM_SHELL_DIRECTORY", root)
	t.Setenv("ASM_SHELL_KIND", "bash")
	target := filepath.Join(request, "update")
	if err := validateShellUpdate(target); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "update"), filepath.Join(request, "config"), filepath.Join(root, "update")} {
		if err := Open(context.Background(), "missing", Options{EKS: true, ShellUpdate: path}, nil, io.Discard, io.Discard, auth.Service{}, Dependencies{}); err == nil {
			t.Fatal("unsafe update path accepted")
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "eks.link")); err != nil {
		t.Fatal(err)
	}
	if err := validateShellUpdate(filepath.Join(root, "eks.link", "update")); err == nil {
		t.Fatal("symlink request accepted")
	}
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateShellUpdate(target); err == nil {
		t.Fatal("existing update file accepted")
	}
}

// A synthetic successful handoff used by the shell test below. Generation still
// goes through the real kubeconfig and update writer, without contacting AWS.
func seedShellUpdate(t *testing.T, root string) string {
	t.Helper()
	request, err := os.MkdirTemp(root, "eks.")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(request, "update")
	environment := process.SessionEnvironment("profile'quoted")
	for key, value := range map[string]string{"AWS_REGION": "eu-north-1", "AWS_DEFAULT_REGION": "eu-north-1", "ASM_PROFILE": "profile'quoted", "ASM_REGION": "eu-north-1", "ASM_CLUSTER": "selected-cluster"} {
		environment = process.WithEnvironment(environment, key, value)
	}
	run := func(_ context.Context, args, environment []string) ([]byte, error) {
		return nil, os.WriteFile(arg(args, "--kubeconfig"), []byte("synthetic kubeconfig"), 0600)
	}
	if err := updateEKS(context.Background(), "profile'quoted", eks.Cluster{Name: "selected-cluster", Region: "eu-north-1"}, environment, run, path, io.Discard); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEKSShortcutSwitchesTheCurrentShell(t *testing.T) {
	for _, shell := range []string{"/bin/bash", "zsh", "/bin/sh"} {
		t.Run(shell, func(t *testing.T) {
			executable, err := exec.LookPath(shell)
			if err != nil {
				t.Skip("shell unavailable")
			}
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ASM_SHELL_DIRECTORY", root)
			t.Setenv("ASM_SHELL_KIND", filepath.Base(executable))
			update := seedShellUpdate(t, root)
			home := t.TempDir()
			fake := filepath.Join(home, "fake asm")
			script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 if [ "$1" = --shell-update ]; then destination=$2; shift 2; else shift; fi
done
case "$ASM_TEST_BEHAVIOR" in cancel) exit 0;; fail) exit 9;; esac
cp "$ASM_TEST_UPDATE" "$destination"
`
			if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			environment := promptEnvironment(home)
			for key, value := range map[string]string{"ASM_EXECUTABLE": fake, "ASM_SHELL_DIRECTORY": root, "ASM_TEST_UPDATE": update} {
				environment = process.WithEnvironment(environment, key, value)
			}
			args, environment, err := prepareShell(executable, environment, root, io.Discard, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			input := `original_pid=$$
retained_setting=keep-me
alias retained_alias='printf "ALIAS_OK\n"'
eks
if [ "$$" = "$original_pid" ] && [ "$retained_setting" = keep-me ]; then printf 'SAME_SHELL\n'; fi
printf 'CONTEXT=%s|%s|%s\n' "$AWS_PROFILE" "$AWS_REGION" "$ASM_CLUSTER"
selected_kubeconfig=$KUBECONFIG
printf 'PROMPT=%s\n' "$PS1"
retained_alias
export ASM_TEST_BEHAVIOR=cancel
eks
if [ "$KUBECONFIG" = "$selected_kubeconfig" ]; then printf 'CANCEL_PRESERVED\n'; fi
export ASM_TEST_BEHAVIOR=fail
eks
printf 'FAIL_STATUS=%s\n' "$?"
if [ "$KUBECONFIG" = "$selected_kubeconfig" ]; then printf 'FAILURE_PRESERVED\n'; fi
unset ASM_TEST_BEHAVIOR
eks
if [ "$$" = "$original_pid" ] && [ "$KUBECONFIG" = "$selected_kubeconfig" ]; then printf 'REPEAT_SAME_SHELL\n'; fi
readonly AWS_PROFILE
eks
printf 'READONLY_STATUS=%s\n' "$?"
if [ "$KUBECONFIG" = "$selected_kubeconfig" ]; then printf 'READONLY_PRESERVED\n'; fi
exit 0
`
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, executable, args...)
			command.Env = environment
			command.Stdin = strings.NewReader(input)
			var output, stderr bytes.Buffer
			command.Stdout, command.Stderr = &output, &stderr
			if err := command.Run(); err != nil {
				t.Fatalf("switch shell failed: %v; %s", err, stderr.String())
			}
			want := "SAME_SHELL\nCONTEXT=profile'quoted|eu-north-1|selected-cluster\nPROMPT=profile?quoted | eu-north-1 | selected-cluster > \nALIAS_OK\nCANCEL_PRESERVED\nFAIL_STATUS=9\nFAILURE_PRESERVED\nREPEAT_SAME_SHELL\nREADONLY_STATUS=1\nREADONLY_PRESERVED\n"
			if output.String() != want {
				t.Fatalf("in-place switch failed: output=%q stderr=%q", output.String(), stderr.String())
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			// The seed and two successful switches remain parent-owned; cancelled,
			// failed and unappliable requests must have been removed immediately.
			requests := 0
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), "eks.") {
					requests++
				}
			}
			if requests != 3 {
				t.Fatalf("unexpected retained switch directories: %d", requests)
			}
		})
	}
}
