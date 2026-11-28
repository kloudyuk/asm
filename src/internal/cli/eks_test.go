package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	profileshell "asm/internal/shell"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/spf13/cobra"

	authentication "asm/internal/auth"
	ekscore "asm/internal/eks"
	"asm/internal/process"
)

func TestEKSSelectorFiltersRegionsAndCancels(t *testing.T) {
	clusters := []ekscore.Cluster{{Name: "same-name", Region: "eu-west-1"}, {Name: "same-name", Region: "us-east-1"}}
	selected := -1
	form := eksSelectorForm(clusters, &selected).WithWidth(100)
	form.Init()
	if !strings.Contains(form.View(), "eu-west-1") || !strings.Contains(form.View(), "us-east-1") {
		t.Fatal("selector does not distinguish regions")
	}
	selectorUpdate(form, selectorKey('/'))
	for _, r := range "us-east" {
		selectorUpdate(form, selectorKey(r))
	}
	if form.State != huh.StateNormal {
		t.Fatal("filter selected automatically")
	}
	selectorUpdate(form, selectorCode(tea.KeyEnter))
	if selected != 1 || form.State != huh.StateCompleted {
		t.Fatal("region filtering did not select cluster")
	}
	form = eksSelectorForm(clusters, &selected)
	form.Init()
	selectorUpdate(form, selectorCode(tea.KeyEscape))
	if form.State != huh.StateAborted {
		t.Fatal("Escape did not cancel")
	}
}

func TestEKSCLIAndChildShell(t *testing.T) {
	directory := t.TempDir()
	aws := filepath.Join(directory, "aws")
	if err := os.WriteFile(aws, []byte("#!/bin/sh\nprintf 'synthetic-private-output'\nprintf 'synthetic-private-error' >&2\nexit 9\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := process.RunAWS(context.Background(), []string{"eks", "list-clusters"}, os.Environ()); err == nil || strings.Contains(err.Error(), "synthetic-private") {
		t.Fatal("CLI error exposed raw data or was ignored")
	}
	if err := os.WriteFile(aws, []byte("#!/bin/sh\nsleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := process.RunAWS(ctx, []string{"eks", "list-clusters"}, os.Environ()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CLI cancellation: %v", err)
	}
	shell := filepath.Join(directory, "bash")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\n[ \"$1\" = --rcfile ] || exit 90\nprintf '%s' \"$KUBECONFIG\"\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	var output bytes.Buffer
	err := profileshell.Run(context.Background(), []string{"KUBECONFIG=synthetic-isolated"}, strings.NewReader(""), &output, io.Discard)
	if status, ok := err.(*profileshell.ExitError); !ok || status.Code != 7 || output.String() != "synthetic-isolated" {
		t.Fatalf("shell result=%v output=%s", err, output.String())
	}
	var stderr bytes.Buffer
	root := newRoot(strings.NewReader(""), &output, &stderr, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
	cmd := root
	cmd.RunE = func(_ *cobra.Command, _ []string) error { return err }
	root.SetArgs([]string{"example"})
	if code := execute(root, false); code != 7 || stderr.Len() != 0 {
		t.Fatalf("exit code=%d stderr=%s", code, stderr.String())
	}
}
