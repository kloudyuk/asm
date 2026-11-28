package browser

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"time"

	"asm/internal/process"
)

// OpenConsole hands the federated sign-in URL to the default browser.
func OpenConsole(ctx context.Context, signInURL string) error {
	launcher := "xdg-open"
	if runtime.GOOS == "darwin" {
		launcher = "/usr/bin/open"
	}
	return openConsole(ctx, launcher, signInURL)
}

func openConsole(ctx context.Context, launcher, signInURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, launcher, signInURL)
	command.Env = process.SessionEnvironment("")
	command.WaitDelay = time.Second
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("could not open the AWS Console with %s; check the default browser settings", launcher)
	}
	return nil
}
