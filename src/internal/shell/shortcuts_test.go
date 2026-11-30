package shell

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm/internal/process"
)

func TestAccessShortcutsInSupportedShells(t *testing.T) {
	for _, shell := range []string{"/bin/bash", "zsh", "/bin/sh"} {
		t.Run(shell, func(t *testing.T) {
			executable, err := exec.LookPath(shell)
			if err != nil {
				t.Skip("shell unavailable")
			}
			home := t.TempDir()
			// A quoted executable path, independent of PATH or an asm alias/function.
			fake := filepath.Join(home, "asm executable's copy")
			script := `#!/bin/sh
ASM_TEST_MODE=${1#--}
printf 'FLOW'
while [ "$#" -gt 0 ]; do
 if [ "$1" = --shell-update ]; then shift 2; else printf '<%s>' "$1"; shift; fi
done
printf '\n'
export AWS_PROFILE=child-only AWS_REGION=child-only KUBECONFIG=child-only
case "$ASM_TEST_MODE" in ssm) exit 7;; esac
`
			if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			setup := `alias eks='printf WRONG_ALIAS'
ssm() { printf WRONG_FUNCTION; }
alias web='printf WRONG_ALIAS'
asm() { printf WRONG_ASM_FUNCTION; }
export ASM_EXECUTABLE=/must-not-run
`
			for _, name := range []string{".bash_profile", ".zshrc", ".profile"} {
				writeShellFile(t, home, name, setup)
			}
			// Hooks cannot change which executable the shortcut calls either.
			writeShellFile(t, home, ".bash_profile", setup+"PROMPT_COMMAND='export ASM_EXECUTABLE=/must-not-run'\n")
			writeShellFile(t, home, ".zshrc", setup+"precmd() { export ASM_EXECUTABLE=/must-not-run; }\n")
			environment := process.WithEnvironment(promptEnvironment(home), "ASM_EXECUTABLE", fake)
			environment = process.WithEnvironment(environment, "AWS_PROFILE", "list")
			directory := t.TempDir()
			environment = process.WithEnvironment(environment, "ASM_SHELL_DIRECTORY", directory)
			args, environment, err := prepareShell(executable, environment, directory, io.Discard, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, executable, args...)
			command.Env = environment
			command.Stdin = strings.NewReader(`eks
printf 'AFTER_EKS=%s|%s|%s\n' "$AWS_PROFILE" "$AWS_REGION" "$KUBECONFIG"
ssm
printf 'SSM_STATUS=%s\n' "$?"
web --region eu-north-1
printf 'AFTER_WEB=%s|%s|%s\n' "$AWS_PROFILE" "$AWS_REGION" "$KUBECONFIG"
export AWS_PROFILE='manual profile $literal' AWS_REGION=us-west-2
eks --help
exit 0
`)
			var output, stderr bytes.Buffer
			command.Stdout, command.Stderr = &output, &stderr
			if err := command.Run(); err != nil {
				t.Fatalf("shortcut shell failed: %v; %s", err, stderr.String())
			}
			want := `FLOW<--eks><--region><eu-west-1><--><list>
AFTER_EKS=list|eu-west-1|synthetic-config
FLOW<--ssm><--region><eu-west-1><--><list>
SSM_STATUS=7
FLOW<--web><--region><eu-west-1><--region><eu-north-1><--><list>
AFTER_WEB=list|eu-west-1|synthetic-config
FLOW<--eks><--region><us-west-2><--help><--><manual profile $literal>
`
			if output.String() != want {
				t.Fatalf("shortcuts lost arguments, context or return status: output=%q stderr=%q", output.String(), stderr.String())
			}
			if strings.Contains(stderr.String(), "must-not-run") || strings.Contains(stderr.String(), "WRONG_") {
				t.Fatal("shortcut definitions or executable path were overwritten")
			}
			data, err := os.ReadFile(filepath.Join(home, ".profile"))
			if err != nil || string(data) != setup {
				t.Fatal("shortcut setup changed a user startup file")
			}
		})
	}
}
