package process

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAWSCLIDiagnosticPrivacy(t *testing.T) {

	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "aws"), []byte("#!/bin/sh\nprintf 'An error occurred (AccessDeniedException) when calling the ListClusters operation: private-message' >&2\nprintf 'private-stdout'\nexit 254\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	_, err := RunAWS(context.Background(), []string{"eks", "list-clusters"}, os.Environ())
	if err == nil || !strings.Contains(err.Error(), "AccessDeniedException") || strings.Contains(err.Error(), "private-") {
		t.Fatalf("unsafe or missing CLI diagnostic: %v", err)
	}
}
