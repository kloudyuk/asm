package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
)

func TestConfigureCancellationDuringDiscoveryPreservesFiles(t *testing.T) {
	options, deps, _ := wizardFixture(t)
	beforeAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	beforePrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps.auth.DiscoverRoles = func(received context.Context, _ cfg.Profile) ([]authentication.Role, error) {
		if received != ctx {
			t.Fatal("discovery lost command context")
		}
		cancel()
		return nil, authentication.ErrLoginRequired
	}
	deps.auth.Login = func(context.Context, string, string, []string) error {
		t.Fatal("login started after cancellation")
		return nil
	}
	err := configure(ctx, options, strings.NewReader(wizardInput("new-dev\ny\n")), io.Discard, deps)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	afterAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	afterPrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	if !bytes.Equal(beforeAWS, afterAWS) || !bytes.Equal(beforePrefs, afterPrefs) {
		t.Fatal("canceled configure changed configuration")
	}
}
