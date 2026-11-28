package ssm

import (
	"context"
	"errors"
	"os/exec"
	"syscall"

	"asm/internal/config"
	"asm/internal/process"
)

// Connect replaces asm with the interactive AWS CLI. Session Manager owns its
// plugin, terminal and exit status; there is no asm child wrapper to orphan it.
// On success this does not return. Authentication has released its session lock
// and its disposable browser before the workflow reaches this handoff.
func Connect(ctx context.Context, profile, region, target string, environment []string) error {
	return connect(ctx, profile, region, target, environment, syscall.Exec)
}
func connect(ctx context.Context, profile, region, target string, environment []string, replace func(string, []string, []string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if profile == "" || !config.ValidRegion(region) || !instanceIDPattern.MatchString(target) {
		return errors.New("invalid profile, region or EC2 instance selection")
	}
	aws, err := exec.LookPath("aws")
	if err != nil {
		return errors.New("AWS CLI not found; ensure aws is on PATH")
	}
	if _, err := exec.LookPath("session-manager-plugin"); err != nil {
		return errors.New("Session Manager plugin not found; install session-manager-plugin and ensure it is on PATH")
	}
	environment = process.WithEnvironment(process.WithEnvironment(environment, "AWS_PAGER", ""), "AWS_CLI_AUTO_PROMPT", "off")
	environment = process.WithEnvironment(environment, "AWS_MAX_ATTEMPTS", "2")
	args := []string{aws, "--profile", profile, "--region", region, "--no-cli-pager", "--no-cli-auto-prompt", "--cli-connect-timeout", "10", "--cli-read-timeout", "20", "ssm", "start-session", "--target", target}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := replace(aws, args, environment); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not start AWS Session Manager")
	}
	return nil
}
