package browser

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"asm/internal/process"
)

// ConsoleWorkerCommand is internal; the CLI registers it as a hidden command.
const ConsoleWorkerCommand = "__console-browser"

// OpenConsole starts a detached owner so the window outlives the calling CLI.
// The sensitive URL travels only through pipes, never argv or temporary files.
func OpenConsole(ctx context.Context, signInURL string) error {
	executable, err := os.Executable()
	if err != nil {
		return errors.New("could not locate asm for Console startup")
	}
	return openConsole(ctx, executable, signInURL)
}

func openConsole(ctx context.Context, executable, signInURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validConsoleURL(signInURL) {
		return errors.New("invalid AWS Console sign-in URL")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return errors.New("could not create Console startup pipe")
	}
	defer reader.Close()
	defer writer.Close()
	command := exec.Command(executable, ConsoleWorkerCommand)
	command.Env = process.SessionEnvironment("")
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	command.Stdin = strings.NewReader(signInURL)
	command.ExtraFiles = []*os.File{writer}
	// No inherited terminal handles or browser diagnostics in the detached owner.
	if err := command.Start(); err != nil {
		return errors.New("could not start isolated Console browser")
	}
	writer.Close()
	done := make(chan struct{})
	go func() { _ = command.Wait(); close(done) }()
	ready := make(chan bool, 1)
	go func() {
		var state [1]byte
		_, err := io.ReadFull(reader, state[:])
		ready <- err == nil && state[0] == '1'
	}()
	select {
	case ok := <-ready:
		if ok && ctx.Err() == nil {
			return nil
		}
	case <-ctx.Done():
	}
	// Give the helper time to close only its browser and remove its directory.
	_ = command.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		<-done
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("could not open an isolated AWS Console window; check that Chrome or Chromium is installed")
}
