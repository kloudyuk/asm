package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"asm/internal/auth"
	cfg "asm/internal/config"
	profileshell "asm/internal/shell"
	"asm/internal/testutil"
)

func TestShortcutArgumentsSelectProfileAndOverrideRegion(t *testing.T) {
	for _, mode := range []string{"eks", "ssm"} {
		t.Run(mode, func(t *testing.T) {
			_, identity := testutil.AuthFixture(t)
			path := os.Getenv("AWS_CONFIG_FILE")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data = []byte(strings.ReplaceAll(string(data), "[profile example-prod]", "[profile list]"))
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			checked := false
			service := auth.Service{Check: func(_ context.Context, profile string, p cfg.Profile) (auth.Identity, error) {
				checked = true
				if profile != "list" || p.Region != "eu-north-1" {
					t.Fatal("shortcut arguments lost profile or explicit region override")
				}
				return identity, nil
			}}
			// Cancel at discovery so this exercises real Cobra parsing/authentication
			// without opening an EKS/SSM session.
			deps := profileshell.Dependencies{AWS: func(context.Context, []string, []string) ([]byte, error) { return nil, context.Canceled }, ChooseRegion: func(context.Context, []string, io.Reader, io.Writer) (int, error) {
				t.Fatal("shortcut repeated region selection")
				return -1, nil
			}}
			var output bytes.Buffer
			root := newRoot(strings.NewReader(""), &output, &output, service, configureDependencies{}, deps, versionInfo{})
			args := []string{"--" + mode, "--region", "eu-west-1", "--region", "eu-north-1"}
			root.SetArgs(append(args, "--", "list"))
			err = root.Execute()
			if !checked || !errors.Is(err, context.Canceled) {
				t.Fatalf("checked=%v error=%v", checked, err)
			}
			region, _ := root.Flags().GetString("region")
			if region != "eu-north-1" {
				t.Fatal("explicit region did not override shortcut default")
			}
		})
	}
}
