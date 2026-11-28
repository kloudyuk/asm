package process

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// AWSRunner executes a CLI query without printing raw response data.
type AWSRunner func(context.Context, []string, []string) ([]byte, error)

// QueryAWS keeps automatic pagination and bounds discovery/API subprocess time.
func QueryAWS(ctx context.Context, run AWSRunner, environment []string, profile, region string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	args = append(args, "--color", "off", "--profile", profile, "--region", region, "--output", "json", "--no-cli-pager", "--no-cli-auto-prompt", "--cli-connect-timeout", "10", "--cli-read-timeout", "20")
	return run(ctx, args, environment)
}

// RunAWS captures query responses and exposes only safe service error codes.
func RunAWS(ctx context.Context, args, environment []string) ([]byte, error) {
	command := exec.CommandContext(ctx, "aws", args...)
	command.Env = WithEnvironment(WithEnvironment(environment, "AWS_PAGER", ""), "AWS_MAX_ATTEMPTS", "2")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return SignalProcessGroup(command, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	// Do not emit raw CLI stdout/stderr: kubeconfig data or credential-provider
	// diagnostics can contain sensitive information.
	var stderr AWSDiagnostics
	command.Stderr = &stderr
	data, err := command.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, stderr.Failure(err)
	}
	return data, nil
}
