package auth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	signin "asm/internal/browser"
	proc "asm/internal/process"
)

// Login authorizes through an owned disposable browser and handles interruption.
func Login(ctx context.Context, profile, identity string, environment []string) error {
	return runAWSLogin(ctx, profile, identity, environment, signin.OpenSignIn)
}

func runAWSLogin(ctx context.Context, profile, identity string, environment []string, openBrowser func(context.Context, string, string) (*signin.Browser, error)) (result error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	command := exec.CommandContext(ctx, "aws", "sso", "login", "--profile", profile, "--no-browser")
	command.Env = proc.WithEnvironment(proc.WithEnvironment(environment, "AWS_PAGER", ""), "AWS_CLI_AUTO_PROMPT", "off")
	command.WaitDelay = time.Second
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return proc.SignalProcessGroup(command, syscall.SIGKILL) }
	stdout, err := command.StdoutPipe()
	if err != nil {
		return fmt.Errorf("capture AWS login URL: %w", err)
	}
	var stderr proc.AWSDiagnostics
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return stderr.Failure(err)
	}
	lines, done := make(chan string), make(chan struct{})
	var scanErr, waitErr error
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
	scan:
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				break scan
			}
		}
		scanErr = scanner.Err()
		if scanErr != nil {
			cancel()
		}
		waitErr = command.Wait()
		close(lines)
		close(done)
	}()
	var browser *signin.Browser
	var browserDone <-chan struct{}
	defer func() {
		cancel()
		<-done
		if browser != nil {
			result = errors.Join(result, browser.Close())
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("AWS login interrupted: %w", ctx.Err())
		case <-browserDone:
			return fmt.Errorf("sign-in browser closed before AWS login completed; retry the command")
		case raw, ok := <-lines:
			if !ok {
				if scanErr != nil {
					return fmt.Errorf("read AWS login URL: %w", scanErr)
				}
				if ctx.Err() != nil {
					return fmt.Errorf("AWS login interrupted: %w", ctx.Err())
				}
				if waitErr != nil {
					return stderr.Failure(waitErr)
				}
				if browser == nil {
					return fmt.Errorf("AWS SSO login did not provide a recognized authorization URL; refusing to use an unisolated browser")
				}
				return nil
			}
			line := strings.TrimSpace(raw)
			if strings.HasPrefix(line, "https://") {
				if !isAWSAuthorizationURL(line) {
					return fmt.Errorf("AWS SSO login provided an unrecognized authorization URL; refusing to open it")
				}
				if browser != nil {
					continue
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				browser, err = openBrowser(ctx, line, identity)
				if err != nil {
					return fmt.Errorf("open disposable AWS sign-in browser: %w", err)
				}
				browserDone = browser.Done()
				fmt.Fprintf(os.Stdout, "Opened a disposable Incognito sign-in window for %s; it will close automatically.\n", identity)
				continue
			}
		}
	}
}

func isAWSAuthorizationURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" {
		return false
	}
	host := parsed.Hostname()
	return strings.HasPrefix(host, "oidc.") && (strings.HasSuffix(host, ".amazonaws.com") || strings.HasSuffix(host, ".api.aws")) && parsed.Path == "/authorize"
}
