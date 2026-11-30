package shell

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"asm/internal/process"
)

func TestStartupCannotReplaceSelectedConnection(t *testing.T) {
	for _, shell := range []string{"/bin/bash", "zsh", "/bin/sh"} {
		for _, kube := range []string{"selected", "unset", "empty"} {
			t.Run(shell+"/"+kube, func(t *testing.T) {
				executable, err := exec.LookPath(shell)
				if err != nil {
					t.Skip("shell unavailable")
				}
				home := t.TempDir()
				poison := `export AWS_PROFILE=wrong-profile
export AWS_DEFAULT_PROFILE=wrong-default
export AWS_REGION=us-east-1
export AWS_DEFAULT_REGION=us-east-1
export AWS_CONFIG_FILE=wrong-config
export AWS_SHARED_CREDENTIALS_FILE=wrong-credentials
export AWS_ACCESS_KEY_ID=synthetic-startup-key
export AWS_SECRET_ACCESS_KEY=synthetic-startup-secret
export AWS_SESSION_TOKEN=synthetic-startup-token
export AWS_WEB_IDENTITY_TOKEN_FILE=wrong-web-token
export AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE=wrong-container-token
export KUBECONFIG=wrong-kubeconfig
export ASM_PROFILE=wrong-label
export ASM_REGION=wrong-region
export ASM_CLUSTER=wrong-cluster
export ASM_PROMPT=wrong-prompt
alias k='printf "ALIAS_OK\n"'
`
				for _, name := range []string{".bash_profile", ".profile", ".zshenv", ".zprofile", ".zshrc", ".zlogin", "user-env"} {
					writeShellFile(t, home, name, poison)
				}
				environment := promptEnvironment(home)
				if kube != "selected" {
					var filtered []string
					for _, entry := range environment {
						if !strings.HasPrefix(entry, "KUBECONFIG=") {
							filtered = append(filtered, entry)
						}
					}
					environment = filtered
					if kube == "empty" {
						environment = append(environment, "KUBECONFIG=")
					}
				}
				selectedConfig := filepath.Join(home, "config with spaces")
				environment = process.WithEnvironment(environment, "AWS_CONFIG_FILE", selectedConfig)
				environment = process.WithEnvironment(environment, "ENV", filepath.Join(home, "user-env"))
				input := `printf '%s\n' "$AWS_PROFILE" "$AWS_REGION" "$AWS_DEFAULT_REGION" "$AWS_CONFIG_FILE" "${AWS_SHARED_CREDENTIALS_FILE-unset}" "${KUBECONFIG-unset}" "${AWS_ACCESS_KEY_ID-unset}" "${AWS_SECRET_ACCESS_KEY-unset}" "${AWS_SESSION_TOKEN-unset}" "${AWS_DEFAULT_PROFILE-unset}" "${AWS_WEB_IDENTITY_TOKEN_FILE-unset}" "${AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE-unset}" "$PS1"
k
exit
`
				output, _, err := runPromptShell(t, executable, environment, input)
				wantKube := map[string]string{"selected": "synthetic-config", "unset": "unset", "empty": ""}[kube]
				want := fmt.Sprintf("example-test\neu-west-1\neu-west-1\n%s\nunset\n%s\nunset\nunset\nunset\nunset\nunset\nunset\nexample-test | eu-west-1 | cluster-name > \nALIAS_OK\n", selectedConfig, wantKube)
				if err != nil || output != want {
					t.Fatalf("selected connection was not preserved: output=%q error=%v", output, err)
				}
				if os.Getenv("AWS_CONFIG_FILE") == selectedConfig {
					t.Fatal("parent environment changed")
				}
			})
		}
	}
}

func TestZshDisablingStartupFilesStillRestoresConnection(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh unavailable")
	}
	for _, file := range []string{".zshenv", ".zprofile", ".zshrc"} {
		t.Run(file, func(t *testing.T) {
			home := t.TempDir()
			writeShellFile(t, home, file, "export AWS_PROFILE=wrong-profile\nunsetopt RCS\n")
			output, _, err := runPromptShell(t, zsh, promptEnvironment(home), "printf '%s\\n' \"$AWS_PROFILE\" \"$PS1\" \"${ZDOTDIR-unset}\"\nexit\n")
			if err != nil || output != "example-test\nexample-test | eu-west-1 | cluster-name > \nunset\n" {
				t.Fatalf("startup suppression lost connection or ZDOTDIR: %q error=%v", output, err)
			}
		})
	}
}

func TestReadonlyConnectionOverrideStopsShell(t *testing.T) {
	for _, shell := range []string{"/bin/bash", "zsh", "/bin/sh"} {
		t.Run(shell, func(t *testing.T) {
			executable, err := exec.LookPath(shell)
			if err != nil {
				t.Skip("shell unavailable")
			}
			home := t.TempDir()
			for _, name := range []string{".bash_profile", ".profile", ".zshenv"} {
				writeShellFile(t, home, name, "readonly AWS_PROFILE=wrong-profile\n")
			}
			output, stderr, err := runPromptShell(t, executable, promptEnvironment(home), "printf 'UNSAFE_SHELL_OPENED\\n'\nexit\n")
			if err == nil || strings.Contains(output, "UNSAFE_SHELL_OPENED") {
				t.Fatalf("shell opened without restoring the selected connection: output=%q stderr=%q err=%v", output, stderr, err)
			}
		})
	}
}

func TestPromptHooksCannotReplaceConnectionAndPreserveManualChanges(t *testing.T) {
	for _, mode := range []string{"bash string", "bash array", "zsh function", "zsh functions", "bash failed", "zsh failed"} {
		for _, kube := range []string{"selected", "unset", "empty"} {
			t.Run(mode+"/"+kube, func(t *testing.T) {
				shell := "/bin/bash"
				if strings.HasPrefix(mode, "zsh") {
					shell = "zsh"
				}
				executable, err := exec.LookPath(shell)
				if err != nil {
					t.Skip("shell unavailable")
				}
				if mode == "bash array" {
					if candidate, err := exec.LookPath("bash"); err == nil {
						executable = candidate
					}
					if err := exec.Command(executable, "--noprofile", "--norc", "-c", `((BASH_VERSINFO[0] > 5 || BASH_VERSINFO[0] == 5 && BASH_VERSINFO[1] >= 1))`).Run(); err != nil {
						t.Skip("PROMPT_COMMAND arrays require Bash 5.1")
					}
				}
				home := t.TempDir()
				setup := `poison_connection() {
 export AWS_PROFILE=wrong-profile AWS_REGION=us-east-1 AWS_DEFAULT_REGION=us-east-1
 export AWS_CONFIG_FILE=wrong-config AWS_SHARED_CREDENTIALS_FILE=wrong-credentials
 export AWS_ACCESS_KEY_ID=synthetic-hook-key AWS_SECRET_ACCESS_KEY=synthetic-hook-secret
 export AWS_DEFAULT_PROFILE=wrong-default AWS_WEB_IDENTITY_TOKEN_FILE=wrong-web-token
 export AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE=wrong-container-token
 export KUBECONFIG=wrong-kubeconfig ASM_PROFILE=wrong-label ASM_REGION=wrong-region
 export ASM_CLUSTER=wrong-cluster ASM_PROMPT=wrong-prompt
 HOOK_RAN=yes
 alias hook_alias='printf "HOOK_ALIAS_OK\n"'
`
				if strings.HasSuffix(mode, "failed") {
					setup += " return 7\n"
				}
				setup += "}\n"
				switch mode {
				case "bash string", "bash failed":
					setup += "PROMPT_COMMAND=poison_connection\n"
				case "bash array":
					setup += "PROMPT_COMMAND=(poison_connection 'PS1=USER_PROMPT')\n"
				case "zsh function", "zsh failed":
					setup += "precmd() { poison_connection; }\n"
				case "zsh functions":
					setup += "precmd_functions=(poison_connection)\n"
				}
				for _, name := range []string{".bash_profile", ".zshrc"} {
					writeShellFile(t, home, name, setup)
				}
				environment := promptEnvironment(home)
				if kube != "selected" {
					var filtered []string
					for _, entry := range environment {
						if !strings.HasPrefix(entry, "KUBECONFIG=") {
							filtered = append(filtered, entry)
						}
					}
					environment = filtered
					if kube == "empty" {
						environment = append(environment, "KUBECONFIG=")
					}
				}
				kubeValue := map[string]string{"selected": "synthetic-config", "unset": "unset", "empty": ""}[kube]
				input := fmt.Sprintf(`check_connection() { if [ "$AWS_PROFILE" = example-test ] && [ "$AWS_REGION" = eu-west-1 ] && [ "$AWS_DEFAULT_REGION" = eu-west-1 ] && [ "${AWS_ACCESS_KEY_ID-unset}" = unset ] && [ "${AWS_SECRET_ACCESS_KEY-unset}" = unset ] && [ "${AWS_DEFAULT_PROFILE-unset}" = unset ] && [ "${AWS_WEB_IDENTITY_TOKEN_FILE-unset}" = unset ] && [ "${AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE-unset}" = unset ] && [ "${AWS_CONFIG_FILE-unset}" = unset ] && [ "${AWS_SHARED_CREDENTIALS_FILE-unset}" = unset ] && [ "${KUBECONFIG-unset}" = '%s' ] && [ "$PS1" = 'example-test | eu-west-1 | cluster-name > ' ]; then printf 'CONTEXT_OK\n'; else printf 'CONTEXT_WRONG\n'; fi; }
check_connection
:
check_connection
hook_alias
export AWS_PROFILE=manual-profile AWS_ACCESS_KEY_ID=synthetic-manual-key; unset AWS_REGION KUBECONFIG
if [ "$AWS_PROFILE" = manual-profile ] && [ "${AWS_REGION-unset}" = unset ] && [ "$AWS_ACCESS_KEY_ID" = synthetic-manual-key ] && [ "${KUBECONFIG-unset}" = unset ] && [ "$HOOK_RAN" = yes ]; then printf 'MANUAL_CONTEXT_OK\n'; else printf 'MANUAL_CONTEXT_WRONG\n'; fi
exit
`, kubeValue)
				output, stderr, err := runPromptShell(t, executable, environment, input)
				if err != nil || strings.Count(output, "CONTEXT_OK\n") != 3 || !strings.Contains(output, "HOOK_ALIAS_OK\n") || !strings.Contains(output, "MANUAL_CONTEXT_OK\n") || strings.Contains(output, "CONTEXT_WRONG") || strings.Contains(stderr, "wrong-prompt") {
					t.Fatalf("hook context isolation failed: output=%q stderr=%q err=%v", output, stderr, err)
				}
			})
		}
	}
}
