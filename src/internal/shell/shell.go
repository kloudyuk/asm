package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"asm/internal/process"
)

// ExitError preserves the interactive shell exit status after successful cleanup.
type ExitError struct{ Code int }

func (err *ExitError) Error() string {
	return fmt.Sprintf("shell exited with status %d", err.Code)
}

// Run loads the usual shell setup and applies the selected profile prompt.
func Run(ctx context.Context, environment []string, input io.Reader, output, stderr io.Writer) (result error) {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate asm executable: %w", err)
	}
	environment = process.WithEnvironment(environment, "ASM_EXECUTABLE", executable)
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	directory, err := os.MkdirTemp("", "asm-shell-")
	if err != nil {
		return fmt.Errorf("create temporary shell startup directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(directory); err != nil {
			result = errors.Join(result, fmt.Errorf("remove temporary shell startup directory: %w", err))
		}
	}()
	environment = process.WithEnvironment(environment, "ASM_SHELL_DIRECTORY", directory)
	args, environment, err := prepareShell(shell, environment, directory, output, stderr)
	if err != nil {
		return err
	}
	command := exec.CommandContext(ctx, shell, args...)
	command.Env, command.Stdin, command.Stdout, command.Stderr = environment, input, output, stderr
	command.WaitDelay = time.Second
	err = command.Run()
	if ctx.Err() != nil {
		return fmt.Errorf("shell interrupted: %w", ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code := exit.ExitCode()
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			code = 128 + int(status.Signal())
		}
		return &ExitError{Code: code}
	}
	if err != nil {
		return fmt.Errorf("start interactive shell %q: %w", shell, err)
	}
	return nil
}
