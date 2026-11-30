package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"asm/internal/auth"
	"asm/internal/config"
	"asm/internal/eks"
	"asm/internal/testutil"
)

func arg(args []string, key string) string {
	for index, value := range args {
		if value == key && index+1 < len(args) {
			return args[index+1]
		}
	}
	return ""
}
func env(environment []string, key string) string {
	value, _ := environmentValue(environment, key)
	return value
}

func TestSharedShellWorkflowIsolationAndCleanup(t *testing.T) {
	for _, withEKS := range []bool{false, true} {
		for _, mode := range []string{"success", "shell status", "shell failure", "cancel region", "cancel cluster", "wrong identity", "expired", "kubeconfig failure", "interrupt", "invalid region selection", "invalid cluster selection"} {
			if !withEKS && (mode == "cancel cluster" || mode == "kubeconfig failure" || mode == "invalid cluster selection") {
				continue
			}
			t.Run(fmt.Sprintf("eks=%v/%s", withEKS, mode), func(t *testing.T) {
				_, identity := testutil.AuthFixture(t)
				doc, err := config.LoadAWSDocument()
				if err != nil {
					t.Fatal(err)
				}
				if err := doc.Set("profile example-prod", "region", "us-west-2"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(os.Getenv("AWS_CONFIG_FILE"), doc.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
				prefs := testutil.LoadPreferences(t)
				prefs.Regions = []string{"ap-southeast-1", "eu-west-1"}
				if err := testutil.WritePreferences(prefs); err != nil {
					t.Fatal(err)
				}
				temporary := t.TempDir()
				t.Setenv("TMPDIR", temporary)
				parentConfig := filepath.Join(t.TempDir(), "parent-config")
				os.WriteFile(parentConfig, []byte("parent kubeconfig"), 0600)
				t.Setenv("KUBECONFIG", parentConfig)
				t.Setenv("AWS_PROFILE", "parent-profile")
				t.Setenv("AWS_REGION", "us-west-2")
				t.Setenv("AWS_DEFAULT_REGION", "us-west-2")
				t.Setenv("AWS_ACCESS_KEY_ID", "synthetic-key")
				t.Setenv("AWS_SECRET_ACCESS_KEY", "synthetic-parent-secret")
				t.Setenv("ASM_CLUSTER", "stale-parent-cluster")
				awsBefore, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
				prefsBefore, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				selected, checked, launched := false, false, false
				checks, logins, awsCalls := 0, 0, 0
				service := auth.Service{Check: func(_ context.Context, _ string, p config.Profile) (auth.Identity, error) {
					if p.Region != "eu-west-1" || p.SSORegion != "eu-west-1" {
						t.Fatal("authentication ignored the selected workload region or changed the SSO region")
					}
					if !selected {
						t.Fatal("authentication ran before region selection")
					}
					checked = true
					checks++
					if mode == "expired" && checks == 1 {
						return auth.Identity{}, auth.ErrLoginRequired
					}
					if mode == "wrong identity" {
						identity.Arn = strings.Replace(identity.Arn, "admin@example.com", "wrong@example.com", 1)
					}
					return identity, nil
				}, Login: func(ctx context.Context, profile, identity string, environment []string) error {
					logins++
					if profile != "example-prod" || identity != "admin@example.com" || env(environment, "AWS_REGION") != "eu-west-1" {
						t.Fatal("incorrect login context")
					}
					return nil
				}}
				deps := Dependencies{
					ChooseRegion: func(_ context.Context, regions []string, _ io.Reader, _ io.Writer) (int, error) {
						if !reflect.DeepEqual(regions, []string{"ap-southeast-1", "eu-west-1"}) {
							t.Fatalf("regions=%v", regions)
						}
						selected = true
						if mode == "cancel region" {
							return -1, ErrSelectionCancelled
						}
						if mode == "invalid region selection" {
							return 3, nil
						}
						return 1, nil
					},
					AWS: func(_ context.Context, args, environment []string) ([]byte, error) {
						awsCalls++
						if !withEKS || !checked {
							t.Fatal("AWS cluster operation outside verified EKS flow")
						}
						if arg(args, "--region") != "eu-west-1" || arg(args, "--profile") != "example-prod" || args[0] != "eks" {
							t.Fatal("EKS left the selected region/profile")
						}
						if env(environment, "AWS_ACCESS_KEY_ID") != "" || env(environment, "AWS_SECRET_ACCESS_KEY") != "" {
							t.Fatal("ambient credentials reached EKS")
						}
						switch args[1] {
						case "list-clusters":
							return []byte(`{"clusters":["synthetic"]}`), nil
						case "update-kubeconfig":
							if mode == "kubeconfig failure" {
								return nil, errors.New("synthetic failure")
							}
							if arg(args, "--alias") != "example-prod/eu-west-1/synthetic" {
								t.Fatal("incorrect context alias")
							}
							return nil, os.WriteFile(arg(args, "--kubeconfig"), []byte("synthetic kubeconfig"), 0600)
						}
						return nil, errors.New("unexpected AWS call")
					},
					ChooseCluster: func(_ context.Context, clusters []eks.Cluster, _ io.Reader, _ io.Writer) (int, error) {
						if !reflect.DeepEqual(clusters, []eks.Cluster{{Name: "synthetic", Region: "eu-west-1"}}) {
							t.Fatal("wrong clusters")
						}
						if mode == "cancel cluster" {
							return -1, ErrSelectionCancelled
						}
						if mode == "invalid cluster selection" {
							return -1, nil
						}
						return 0, nil
					},
					Shell: func(ctx context.Context, environment []string, _ io.Reader, _, _ io.Writer) error {
						launched = true
						if env(environment, "AWS_PROFILE") != "example-prod" || env(environment, "AWS_REGION") != "eu-west-1" || env(environment, "AWS_DEFAULT_REGION") != "eu-west-1" || env(environment, "ASM_PROFILE") != "example-prod" || env(environment, "ASM_REGION") != "eu-west-1" {
							t.Fatal("wrong shell environment")
						}
						if withEKS {
							if env(environment, "ASM_CLUSTER") != "synthetic" || env(environment, "KUBECONFIG") == parentConfig {
								t.Fatal("missing EKS shell context")
							}
							file, err := os.Stat(env(environment, "KUBECONFIG"))
							dir, dirErr := os.Stat(filepath.Dir(env(environment, "KUBECONFIG")))
							if err != nil || dirErr != nil || file.Mode().Perm() != 0600 || dir.Mode().Perm() != 0700 {
								t.Fatal("kubeconfig is not private")
							}
						} else if env(environment, "ASM_CLUSTER") != "" || env(environment, "KUBECONFIG") != parentConfig {
							t.Fatal("general shell changed Kubernetes context or retained stale prompt metadata")
						}
						switch mode {
						case "shell status":
							return &ExitError{Code: 7}
						case "shell failure":
							return errors.New("synthetic shell failure")
						case "interrupt":
							cancel()
							return ctx.Err()
						}
						return nil
					},
				}
				var output, stderr bytes.Buffer
				err = Open(ctx, "example-prod", Options{EKS: withEKS}, strings.NewReader(""), &output, &stderr, service, deps)
				wantError := mode != "success" && mode != "expired" && mode != "cancel region" && mode != "cancel cluster"
				if (err != nil) != wantError {
					t.Fatalf("error=%v", err)
				}
				wantShell := mode == "success" || mode == "expired" || mode == "shell status" || mode == "shell failure" || mode == "interrupt"
				if launched != wantShell {
					t.Fatalf("launched=%v", launched)
				}
				if mode == "shell status" {
					if status, ok := err.(*ExitError); !ok || status.Code != 7 {
						t.Fatal("shell status lost")
					}
				}
				if (mode == "cancel region" || mode == "invalid region selection") && checks != 0 {
					t.Fatal("authentication after invalid/cancelled selection")
				}
				if (mode == "wrong identity" || mode == "cancel region") && awsCalls != 0 {
					t.Fatal("AWS discovery after rejected identity/cancellation")
				}
				if mode == "expired" && (checks != 2 || logins != 1) {
					t.Fatal("shared authentication retry was not reused")
				}
				if mode != "expired" && logins != 0 {
					t.Fatal("usable login not reused")
				}
				files, err := os.ReadDir(temporary)
				if err != nil || len(files) != 0 {
					t.Fatal("temporary files retained")
				}
				awsAfter, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
				prefsAfter, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
				parentAfter, _ := os.ReadFile(parentConfig)
				if !bytes.Equal(awsBefore, awsAfter) || !bytes.Equal(prefsBefore, prefsAfter) || string(parentAfter) != "parent kubeconfig" || os.Getenv("AWS_PROFILE") != "parent-profile" || os.Getenv("ASM_CLUSTER") != "stale-parent-cluster" {
					t.Fatal("parent configuration/environment changed")
				}
				if strings.Contains(output.String()+stderr.String(), "synthetic-parent-secret") {
					t.Fatal("credentials printed")
				}
			})
		}
	}
}

func TestRegionOverrideSkipsSelector(t *testing.T) {
	for _, withEKS := range []bool{false, true} {
		t.Run(fmt.Sprint(withEKS), func(t *testing.T) {
			_, identity := testutil.AuthFixture(t)
			service := auth.Service{Check: func(_ context.Context, _ string, p config.Profile) (auth.Identity, error) {
				if p.Region != "us-east-1" || p.SSORegion != "eu-west-1" {
					t.Fatal("authentication ignored region override or changed SSO region")
				}
				return identity, nil
			}}
			launched := false
			deps := Dependencies{ChooseRegion: func(context.Context, []string, io.Reader, io.Writer) (int, error) {
				t.Fatal("override showed region selector")
				return -1, nil
			},
				AWS: func(_ context.Context, args, _ []string) ([]byte, error) {
					if arg(args, "--region") != "us-east-1" {
						t.Fatal("region override ignored")
					}
					if args[1] == "list-clusters" {
						return []byte(`{"clusters":["synthetic"]}`), nil
					}
					return nil, os.WriteFile(arg(args, "--kubeconfig"), []byte("synthetic"), 0600)
				},
				ChooseCluster: func(context.Context, []eks.Cluster, io.Reader, io.Writer) (int, error) { return 0, nil },
				Shell: func(_ context.Context, environment []string, _ io.Reader, _, _ io.Writer) error {
					launched = true
					if env(environment, "AWS_REGION") != "us-east-1" {
						t.Fatal("wrong region")
					}
					return nil
				}}
			if err := Open(context.Background(), "example-prod", Options{EKS: withEKS, Region: "us-east-1"}, strings.NewReader(""), io.Discard, io.Discard, service, deps); err != nil || !launched {
				t.Fatalf("launched=%v error=%v", launched, err)
			}
		})
	}
	if err := Open(context.Background(), "missing", Options{Region: "bad,region"}, nil, io.Discard, io.Discard, auth.Service{}, Dependencies{}); err == nil {
		t.Fatal("invalid override accepted")
	}
}

// Explicit synthetic terminal helper; never reads real user startup files.
func TestShellPTYHelper(t *testing.T) {
	if os.Getenv("ASM_SHELL_PTY_TEST") != "1" {
		t.Skip("explicit synthetic PTY helper")
	}
	_, identity := testutil.AuthFixture(t)
	shell := "/bin/bash"
	if os.Getenv("ASM_SHELL_PTY_SHELL") == "zsh" {
		shell = "/bin/zsh"
	}
	if _, err := os.Stat(shell); err != nil {
		t.Skip("shell unavailable")
	}
	for _, name := range []string{".bash_profile", ".zshrc"} {
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), name), []byte("PS1='NORMAL> '\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SHELL", shell)
	t.Setenv("ZDOTDIR", os.Getenv("HOME"))
	t.Setenv("PROMPT_COMMAND", "")
	t.Setenv("TMPDIR", t.TempDir())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	configPath := ""
	withEKS := os.Getenv("ASM_SHELL_PTY_EKS") == "1"
	err := Open(ctx, "example-prod", Options{EKS: withEKS}, os.Stdin, os.Stdout, os.Stderr,
		auth.Service{Check: func(context.Context, string, config.Profile) (auth.Identity, error) { return identity, nil }}, Dependencies{
			ChooseRegion: func(context.Context, []string, io.Reader, io.Writer) (int, error) { return 0, nil },
			AWS: func(_ context.Context, args, _ []string) ([]byte, error) {
				if args[1] == "list-clusters" {
					return []byte(`{"clusters":["synthetic"]}`), nil
				}
				configPath = arg(args, "--kubeconfig")
				return nil, os.WriteFile(configPath, []byte("synthetic kubeconfig"), 0600)
			},
			ChooseCluster: func(context.Context, []eks.Cluster, io.Reader, io.Writer) (int, error) { return 0, nil }, Shell: Run})
	if status, ok := err.(*ExitError); ok {
		fmt.Printf("PTY_RESULT_CODE=%d\n", status.Code)
	} else if errors.Is(err, context.Canceled) {
		fmt.Println("PTY_RESULT_INTERRUPTED=true")
	} else if err != nil {
		t.Fatal(err)
	}
	if withEKS {
		if _, err := os.Stat(configPath); !os.IsNotExist(err) {
			t.Fatal("temporary kubeconfig retained")
		}
	}
	fmt.Println("PTY_CONFIG_REMOVED=true")
	files, err := os.ReadDir(os.Getenv("TMPDIR"))
	if err != nil || len(files) != 0 {
		t.Fatal("temporary startup files retained")
	}
	fmt.Println("PTY_STARTUP_REMOVED=true")
}
