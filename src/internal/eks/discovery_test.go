package eks

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func arg(args []string, key string) string {
	for index, value := range args {
		if value == key && index+1 < len(args) {
			return args[index+1]
		}
	}
	return ""
}

func TestSingleRegionClusterDiscovery(t *testing.T) {
	for _, mode := range []string{"success", "denied", "empty", "invalid JSON", "invalid name", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			calls := 0
			run := func(ctx context.Context, args, env []string) ([]byte, error) {
				calls++
				if args[0] != "eks" || args[1] != "list-clusters" || arg(args, "--region") != "eu-west-1" || arg(args, "--profile") != "example" || strings.Contains(strings.Join(args, " "), "--no-paginate") {
					t.Fatal("discovery did not stay within the selected region or disabled pagination")
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				switch mode {
				case "denied":
					return nil, errors.New("AccessDeniedException")
				case "empty":
					return []byte(`{"clusters":[]}`), nil
				case "invalid JSON":
					return []byte("bad"), nil
				case "invalid name":
					return []byte(`{"clusters":["unsafe\nname"]}`), nil
				}
				return []byte(`{"clusters":["zeta","alpha","alpha"]}`), nil
			}
			clusters, err := ListClusters(ctx, "example", "eu-west-1", nil, run)
			if calls != 1 || (err != nil) != (mode != "success") {
				t.Fatalf("calls=%d error=%v", calls, err)
			}
			if mode == "success" && !reflect.DeepEqual(clusters, []Cluster{{Name: "alpha", Region: "eu-west-1"}, {Name: "zeta", Region: "eu-west-1"}}) {
				t.Fatalf("clusters=%v", clusters)
			}
		})
	}
}

func TestKubeconfigValidationAndCleanup(t *testing.T) {
	for _, mode := range []string{"valid", "empty", "symlink", "failure", "callback error"} {
		t.Run(mode, func(t *testing.T) {
			temporary := t.TempDir()
			t.Setenv("TMPDIR", temporary)
			called := false
			run := func(_ context.Context, args, _ []string) ([]byte, error) {
				path := arg(args, "--kubeconfig")
				if arg(args, "--alias") != "example/eu-west-1/test" || arg(args, "--region") != "eu-west-1" {
					t.Fatal("incorrect kubeconfig request")
				}
				if mode == "failure" {
					return nil, errors.New("synthetic AWS failure")
				}
				if mode == "empty" {
					return nil, nil
				}
				if mode == "symlink" {
					os.Remove(path)
					return nil, os.Symlink("/does-not-exist", path)
				}
				return nil, os.WriteFile(path, []byte("synthetic kubeconfig"), 0600)
			}
			err := WithKubeconfig(context.Background(), "example", Cluster{Name: "test", Region: "eu-west-1"}, nil, run, func([]string) error {
				called = true
				if mode == "callback error" {
					return errors.New("synthetic callback failure")
				}
				return nil
			})
			if (err != nil) != (mode != "valid") || called != (mode == "valid" || mode == "callback error") {
				t.Fatalf("called=%v error=%v", called, err)
			}
			files, err := os.ReadDir(temporary)
			if err != nil || len(files) != 0 {
				t.Fatal("temporary kubeconfig retained")
			}
		})
	}
}

func TestInvalidSelectionDoesNotCallAWS(t *testing.T) {
	run := func(context.Context, []string, []string) ([]byte, error) {
		t.Fatal("AWS called for invalid selection")
		return nil, nil
	}
	if _, err := ListClusters(context.Background(), "example", "bad region", nil, run); err == nil {
		t.Fatal("invalid region accepted")
	}
	if err := WithKubeconfig(context.Background(), "example", Cluster{Name: "--unsafe", Region: "eu-west-1"}, nil, run, func([]string) error { return nil }); err == nil {
		t.Fatal("invalid cluster accepted")
	}
}
