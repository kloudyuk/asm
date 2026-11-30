package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm/internal/process"
)

func promptEnvironment(home string) []string {
	return []string{
		"HOME=" + home, "PATH=/usr/bin:/bin", "TERM=dumb", "NO_COLOR=1",
		"AWS_PROFILE=example-test", "AWS_REGION=eu-west-1", "AWS_DEFAULT_REGION=eu-west-1",
		"KUBECONFIG=synthetic-config", "ASM_PROFILE=example-test",
		"ASM_REGION=eu-west-1", "ASM_CLUSTER=cluster-name",
	}
}

func writeShellFile(t *testing.T, home, name, contents string) {
	t.Helper()
	path := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func runPromptShell(t *testing.T, shell string, environment []string, input string) (string, string, error) {
	t.Helper()
	t.Setenv("SHELL", shell)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var output, stderr bytes.Buffer
	err := Run(ctx, environment, strings.NewReader(input), &output, &stderr)
	return output.String(), stderr.String(), err
}

func TestBashPromptAfterUserHooks(t *testing.T) {
	paths := []string{"/bin/bash"}
	if bash, err := exec.LookPath("bash"); err == nil && bash != paths[0] {
		paths = append(paths, bash)
	}
	for _, bash := range paths {
		for _, file := range []string{".bash_profile", ".bash_login", ".profile", ".bashrc"} {
			t.Run(bash+file, func(t *testing.T) {
				if _, err := os.Stat(bash); err != nil {
					t.Skip("bash is unavailable")
				}
				home := t.TempDir()
				setup := `PS1='NORMAL> '
alias k='printf "ALIAS_OK\n"'
user_prompt() { local previous=$?; PS1='RESET_BY_USER_HOOK> '; return "$previous"; }
PROMPT_COMMAND=user_prompt
`
				writeShellFile(t, home, file, setup)
				output, stderr, err := runPromptShell(t, bash, promptEnvironment(home), "false\nprintf 'STATUS=%s\\n' \"$?\"\nprintf 'PROMPT=%s\\n' \"$PS1\"\nk\nexit\n")
				if err != nil || output != "STATUS=1\nPROMPT=example-test | eu-west-1 | cluster-name > \nALIAS_OK\n" {
					t.Fatalf("output=%q stderr=%q error=%v", output, stderr, err)
				}
				if !strings.Contains(stderr, "example-test | eu-west-1 | cluster-name > ") || strings.Contains(stderr, "RESET_BY_USER_HOOK>") {
					t.Fatal("the actual prompt was not replaced after the user's hook")
				}
				data, _ := os.ReadFile(filepath.Join(home, file))
				if string(data) != setup {
					t.Fatal("user startup file changed")
				}
			})
		}
	}
}

func TestBashPromptCommandArray(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is unavailable")
	}
	version := exec.Command(bash, "--noprofile", "--norc", "-c", `((BASH_VERSINFO[0] > 5 || BASH_VERSINFO[0] == 5 && BASH_VERSINFO[1] >= 1))`)
	if err := version.Run(); err != nil {
		t.Skip("PROMPT_COMMAND arrays require Bash 5.1")
	}
	home := t.TempDir()
	writeShellFile(t, home, ".profile", `PROMPT_COMMAND=('PS1=first' 'PS1=second')`)
	output, stderr, err := runPromptShell(t, bash, promptEnvironment(home), "printf '%s\\n' \"$PS1\"\nexit\n")
	if err != nil || output != "example-test | eu-west-1 | cluster-name > \n" || strings.Contains(stderr, "secondprintf") {
		t.Fatalf("output=%q stderr=%q error=%v", output, stderr, err)
	}
}

func TestZshPromptLoadsAndRestoresDotDirectory(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is unavailable")
	}
	for _, mode := range []string{"home", "custom", "redirected"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			environment := promptEnvironment(home)
			dotdir := home
			if mode != "home" {
				dotdir = filepath.Join(home, "custom config")
				if mode == "custom" {
					environment = append(environment, "ZDOTDIR="+dotdir)
				} else {
					writeShellFile(t, home, ".zshenv", `export ZDOTDIR="$HOME/custom config"`)
				}
			}
			if mode != "redirected" {
				writeShellFile(t, dotdir, ".zshenv", "typeset USER_GLOBAL=loaded\n")
			} else {
				// The redirected .zshenv is not re-sourced by Zsh.
				writeShellFile(t, dotdir, ".zshenv", "return 90\n")
			}
			writeShellFile(t, dotdir, ".zprofile", "typeset STARTUP_ORDER=profile\n")
			writeShellFile(t, dotdir, ".zshrc", "STARTUP_ORDER+=,rc\nalias k='printf \"ALIAS_OK\\n\"'\nprecmd() { PS1=NORMAL; }\n")
			writeShellFile(t, dotdir, ".zlogin", "STARTUP_ORDER+=,login\nPS1=NORMAL\n")
			writeShellFile(t, dotdir, ".zlogout", "printf 'LOGOUT_OK\\n'\n")
			input := "printf 'ORDER=%s\\nPROMPT=%s\\nDOT=%s\\nGLOBAL=%s\\n' \"$STARTUP_ORDER\" \"$PS1\" \"${ZDOTDIR-unset}\" \"${USER_GLOBAL-unset}\"\nk\nexit\n"
			output, stderr, err := runPromptShell(t, zsh, environment, input)
			wantDot, global := dotdir, "loaded"
			if mode == "home" {
				wantDot = "unset"
			}
			if mode == "redirected" {
				global = "unset"
			}
			want := fmt.Sprintf("ORDER=profile,rc,login\nPROMPT=example-test | eu-west-1 | cluster-name > \nDOT=%s\nGLOBAL=%s\nALIAS_OK\nLOGOUT_OK\n", wantDot, global)
			if err != nil || output != want || strings.Contains(stderr, "read-only") {
				t.Fatalf("output=%q stderr=%q error=%v", output, stderr, err)
			}
		})
	}
}

func TestPOSIXShellPromptAndOriginalENV(t *testing.T) {
	home := t.TempDir()
	original := filepath.Join(home, "original-env")
	writeShellFile(t, home, ".profile", "PS1=NORMAL\nexport LOGIN_LOADED=yes\n")
	writeShellFile(t, home, "original-env", "alias k='printf \"ALIAS_OK\\n\"'\nPS1=USER_ENV\n")
	environment := append(promptEnvironment(home), "ENV="+original)
	output, stderr, err := runPromptShell(t, "/bin/sh", environment, "printf 'LOGIN=%s\\nENV=%s\\nPROMPT=%s\\n' \"$LOGIN_LOADED\" \"$ENV\" \"$PS1\"\nk\nexit\n")
	want := "LOGIN=yes\nENV=" + original + "\nPROMPT=example-test | eu-west-1 | cluster-name > \nALIAS_OK\n"
	if err != nil || output != want {
		t.Fatalf("output=%q stderr=%q error=%v", output, stderr, err)
	}
}

func TestPOSIXLoginProfileCanSelectOrDisableENV(t *testing.T) {
	for _, name := range []string{"/bin/sh", "dash", "ksh"} {
		t.Run(name, func(t *testing.T) {
			executable, err := exec.LookPath(name)
			if err != nil {
				t.Skip("shell unavailable")
			}
			for _, action := range []string{"replace", "unset"} {
				t.Run(action, func(t *testing.T) {
					home := t.TempDir()
					profile := "export AWS_PROFILE=login-profile KUBECONFIG=login-kubeconfig AWS_ACCESS_KEY_ID=synthetic-key\n"
					want := "example-test|synthetic-config|unset|unset|example-test | eu-west-1 | cluster-name > \n"
					if action == "replace" {
						profile += "export ENV=\"$HOME/login-rc\"\n"
						want = "example-test|synthetic-config|unset|login-rc|example-test | eu-west-1 | cluster-name > \nALIAS_OK\n"
					} else {
						profile += "unset ENV\n"
					}
					writeShellFile(t, home, ".profile", profile)
					writeShellFile(t, home, "original-rc", "printf 'UNEXPECTED_RC\\n'\n")
					writeShellFile(t, home, "login-rc", "export AWS_PROFILE=rc-profile AWS_ACCESS_KEY_ID=synthetic-key\nalias k='printf \"ALIAS_OK\\n\"'\n")
					environment := append(promptEnvironment(home), "ENV="+filepath.Join(home, "original-rc"))
					input := `key_status=${AWS_ACCESS_KEY_ID+set}
env_name=${ENV##*/}
printf '%s|%s|%s|%s|%s\n' "$AWS_PROFILE" "$KUBECONFIG" "${key_status:-unset}" "${env_name:-unset}" "$PS1"
`
					if action == "replace" {
						input += "k\n"
					}
					output, stderr, err := runPromptShell(t, executable, environment, input+"exit\n")
					if err != nil || output != want {
						t.Fatalf("output=%q stderr=%q error=%v", output, stderr, err)
					}
				})
			}
		})
	}
}

func TestPromptNamesCannotExecuteOrControlTerminal(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is unavailable")
	}
	home := t.TempDir()
	marker := filepath.Join(home, "executed")
	value := "$(touch " + marker + ")`touch " + marker + "`\\u%F{red}\x1b]0;title\a\n"
	environment := process.WithEnvironment(promptEnvironment(home), "ASM_PROFILE", value)
	output, stderr, err := runPromptShell(t, bash, environment, "printf '%s' \"$PS1\"\nexit\n")
	if err != nil || strings.ContainsAny(output, "$`\\%\x1b\a\r\n") {
		t.Fatalf("unsafe display: output=%q stderr=%q error=%v", output, stderr, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("profile name was executed as shell code")
	}
}

func TestPromptColorAndPlainRendering(t *testing.T) {
	environment := promptEnvironment(t.TempDir())
	plain := "example-test | eu-west-1 | cluster-name > "
	for _, shell := range []string{"bash", "zsh", "sh"} {
		if got := formatPrompt(shell, environment, false); got != plain {
			t.Fatalf("unexpected plain prompt %q", got)
		}
	}
	for _, test := range []struct{ shell, profile string }{
		{"bash", "\\[\x1b[1;36m\\]example-test\\[\x1b[0m\\]"},
		{"zsh", "%{\x1b[1;36m%}example-test%{\x1b[0m%}"},
	} {
		want := test.profile + " | eu-west-1 | cluster-name > "
		if got := formatPrompt(test.shell, environment, true); got != want {
			t.Fatalf("incorrect nonprinting color markers for %s: %q", test.shell, got)
		}
	}
	if got := prompt("bash", environment, io.Discard); got != plain {
		t.Fatal("redirected prompt unexpectedly uses colors")
	}
}

func TestShellStartupCleanup(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is unavailable")
	}
	for _, mode := range []string{"exit", "status", "startup failure", "cancel", "unsupported"} {
		t.Run(mode, func(t *testing.T) {
			temporary := t.TempDir()
			t.Setenv("TMPDIR", temporary)
			shell, input := bash, "mkdir \"$ASM_SHELL_DIRECTORY/eks.synthetic\"\nprintf synthetic > \"$ASM_SHELL_DIRECTORY/eks.synthetic/kubeconfig\"\nexit\n"
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "status":
				input = "exit 7\n"
			case "startup failure":
				shell = filepath.Join(t.TempDir(), "bash")
			case "cancel":
				cancel()
			case "unsupported":
				shell = "/bin/unsupported"
			}
			t.Setenv("SHELL", shell)
			err := Run(ctx, promptEnvironment(t.TempDir()), strings.NewReader(input), io.Discard, io.Discard)
			if (err != nil) != (mode != "exit") {
				t.Fatalf("error=%v", err)
			}
			if mode == "status" {
				status, ok := err.(*ExitError)
				if !ok || status.Code != 7 {
					t.Fatal("shell exit status lost during startup cleanup")
				}
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost during cleanup")
			}
			files, err := os.ReadDir(temporary)
			if err != nil || len(files) != 0 {
				t.Fatal("temporary shell setup retained after exit/failure")
			}
		})
	}
}

func TestTemporaryStartupFilesArePrivateAndIndependent(t *testing.T) {
	home := t.TempDir()
	for _, shell := range []string{"bash", "zsh", "sh"} {
		t.Run(shell, func(t *testing.T) {
			first, second := t.TempDir(), t.TempDir()
			environment := promptEnvironment(home)
			original := strings.Join(environment, "\n")
			_, firstEnv, err := prepareShell(shell, environment, first, io.Discard, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			other := process.WithEnvironment(environment, "ASM_PROFILE", "example-prod")
			_, secondEnv, err := prepareShell(shell, other, second, io.Discard, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			firstPrompt, _ := environmentValue(firstEnv, "ASM_PROMPT")
			secondPrompt, _ := environmentValue(secondEnv, "ASM_PROMPT")
			if !strings.Contains(firstPrompt, "example-test") || !strings.Contains(secondPrompt, "example-prod") || strings.Join(environment, "\n") != original {
				t.Fatal("one shell's prompt changed another shell or its parent environment")
			}
			for _, directory := range []string{first, second} {
				files, err := os.ReadDir(directory)
				if err != nil || len(files) == 0 {
					t.Fatal("missing private startup files")
				}
				for _, file := range files {
					info, err := file.Info()
					if err != nil || info.Mode().Perm() != 0600 {
						t.Fatal("startup file is not owner-only")
					}
				}
			}
		})
	}
}

func TestGeneralProfilePromptOmitsCluster(t *testing.T) {
	environment := process.WithEnvironment(promptEnvironment(t.TempDir()), "ASM_CLUSTER", "")
	if got := formatPrompt("bash", environment, false); got != "example-test | eu-west-1 > " {
		t.Fatalf("prompt=%q", got)
	}
	if got := formatPrompt("bash", environment, true); got != "\\[\x1b[1;36m\\]example-test\\[\x1b[0m\\] | eu-west-1 > " {
		t.Fatalf("colored prompt=%q", got)
	}
}
