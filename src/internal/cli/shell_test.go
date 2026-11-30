package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/spf13/cobra"

	"asm/internal/auth"
	"asm/internal/config"
	"asm/internal/eks"
	profileshell "asm/internal/shell"
	"asm/internal/testutil"
)

func shellArg(args []string, key string) string {
	for index, arg := range args {
		if arg == key && index+1 < len(args) {
			return args[index+1]
		}
	}
	return ""
}
func shellEnv(environment []string, key string) string {
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, key+"="); ok {
			return value
		}
	}
	return ""
}

func TestRootProfileShellFlagsUseSharedFlow(t *testing.T) {
	for _, withEKS := range []bool{false, true} {
		for _, override := range []bool{false, true} {
			t.Run(strings.Join([]string{map[bool]string{false: "normal", true: "eks"}[withEKS], map[bool]string{false: "selected", true: "override"}[override]}, "/"), func(t *testing.T) {
				_, identity := testutil.AuthFixture(t)
				prefs := testutil.LoadPreferences(t)
				prefs.Regions = []string{"ap-southeast-1", "eu-west-1"}
				if err := testutil.WritePreferences(prefs); err != nil {
					t.Fatal(err)
				}
				chosen, launched, awsCalls := false, false, 0
				wantRegion := "eu-west-1"
				if override {
					wantRegion = "us-east-1"
				}
				deps := profileshell.Dependencies{
					ChooseRegion: func(_ context.Context, regions []string, _ io.Reader, _ io.Writer) (int, error) {
						if override {
							t.Fatal("--region did not skip selection")
						}
						if !reflect.DeepEqual(regions, prefs.Regions) {
							t.Fatal("wrong region choices")
						}
						chosen = true
						return 1, nil
					},
					ChooseCluster: func(_ context.Context, clusters []eks.Cluster, _ io.Reader, _ io.Writer) (int, error) {
						if !withEKS {
							t.Fatal("cluster selector in ordinary shell")
						}
						if len(clusters) != 1 || clusters[0].Region != wantRegion {
							t.Fatal("wrong cluster choices")
						}
						return 0, nil
					},
					AWS: func(_ context.Context, args, _ []string) ([]byte, error) {
						awsCalls++
						if !withEKS || args[0] != "eks" || shellArg(args, "--region") != wantRegion {
							t.Fatal("incorrect EKS dispatch")
						}
						if args[1] == "list-clusters" {
							return []byte(`{"clusters":["test"]}`), nil
						}
						return nil, os.WriteFile(shellArg(args, "--kubeconfig"), []byte("synthetic"), 0600)
					},
					Shell: func(_ context.Context, environment []string, _ io.Reader, _, _ io.Writer) error {
						launched = true
						if shellEnv(environment, "AWS_PROFILE") != "example-prod" || shellEnv(environment, "AWS_REGION") != wantRegion {
							t.Fatal("wrong profile shell context")
						}
						return nil
					},
				}
				service := auth.Service{Check: func(context.Context, string, config.Profile) (auth.Identity, error) {
					if !override && !chosen {
						t.Fatal("authentication preceded region selection")
					}
					return identity, nil
				}}
				var output bytes.Buffer
				root := newRoot(strings.NewReader(""), &output, &output, service, configureDependencies{}, deps, versionInfo{})
				args := []string{"example-prod"}
				if withEKS {
					args = append(args, "--eks")
				}
				if override {
					args = append(args, "--region", wantRegion)
				}
				root.SetArgs(args)
				if err := root.Execute(); err != nil || !launched {
					t.Fatalf("launched=%v error=%v", launched, err)
				}
				if withEKS && awsCalls != 2 || !withEKS && awsCalls != 0 {
					t.Fatalf("AWS calls=%d", awsCalls)
				}
			})
		}
	}
}

func TestManagementCommandsAndEscapedProfileNames(t *testing.T) {
	_, identity := testutil.AuthFixture(t)
	awsFile := os.Getenv("AWS_CONFIG_FILE")
	data, err := os.ReadFile(awsFile)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("\n[profile list]\nsso_session = admin\nsso_account_id = 123456789012\nsso_role_name = AdministratorAccess\nregion = eu-west-1\n")...)
	if err := os.WriteFile(awsFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"list"}, {"--", "list"}} {
		launched := false
		deps := profileshell.Dependencies{ChooseRegion: func(context.Context, []string, io.Reader, io.Writer) (int, error) { return 0, nil }, Shell: func(context.Context, []string, io.Reader, io.Writer, io.Writer) error { launched = true; return nil }}
		var output bytes.Buffer
		root := newRoot(strings.NewReader(""), &output, &output, auth.Service{Check: func(context.Context, string, config.Profile) (auth.Identity, error) { return identity, nil }}, configureDependencies{}, deps, versionInfo{})
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("args=%v: %v", args, err)
		}
		if launched != (len(args) == 2) {
			t.Fatalf("args=%v launched=%v", args, launched)
		}
	}
}

func TestRegionSelectorFiltersAndCancels(t *testing.T) {
	selected := -1
	form := regionSelectorForm([]string{"ap-southeast-1", "eu-west-1"}, &selected).WithWidth(100)
	form.Init()
	if form.State != huh.StateNormal || !strings.Contains(form.View(), "eu-west-1") {
		t.Fatal("region selector completed automatically or hid choices")
	}
	selectorUpdate(form, selectorKey('/'))
	for _, r := range "eu-west" {
		selectorUpdate(form, selectorKey(r))
	}
	selectorUpdate(form, selectorCode(tea.KeyEnter))
	if selected != 1 || form.State != huh.StateCompleted {
		t.Fatal("filter did not select one region")
	}
	form = regionSelectorForm([]string{"eu-west-1"}, &selected)
	form.Init()
	selectorUpdate(form, selectorKey('/'))
	selectorUpdate(form, selectorCode(tea.KeyEscape))
	if form.State != huh.StateAborted {
		t.Fatal("Escape did not cancel region selection")
	}
	if _, err := selectRegion(context.Background(), nil, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("empty region list accepted")
	}
}

func TestWebFlagsAndRegionCancellation(t *testing.T) {
	testutil.AuthFixture(t)
	newCommand := func(output io.Writer) *cobra.Command {
		return newRoot(strings.NewReader(""), output, io.Discard, auth.Service{}, configureDependencies{}, profileshell.Dependencies{
			ChooseRegion: func(context.Context, []string, io.Reader, io.Writer) (int, error) {
				return -1, profileshell.ErrSelectionCancelled
			},
		}, versionInfo{})
	}
	for _, args := range [][]string{{"--web"}, {"example-prod", "--web", "--ssm"}, {"example-prod", "--web", "--eks"}} {
		root := newCommand(io.Discard)
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatalf("invalid arguments accepted: %v", args)
		}
	}
	var output bytes.Buffer
	root := newCommand(&output)
	root.SetArgs([]string{"example-prod", "--web"})
	if err := root.Execute(); err != nil || !strings.Contains(output.String(), "No AWS Console opened.") {
		t.Fatalf("console cancellation failed: %v", err)
	}
}

// Explicit interactive selector check; synthetic auth and shell only.
func TestProfileSelectorPTYHelper(t *testing.T) {
	if os.Getenv("ASM_PROFILE_SELECTOR_PTY_TEST") != "1" {
		t.Skip("explicit synthetic terminal helper")
	}
	_, identity := testutil.AuthFixture(t)
	prefs := testutil.LoadPreferences(t)
	prefs.Regions = []string{"ap-southeast-1", "eu-west-1"}
	if err := testutil.WritePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	withEKS := os.Getenv("ASM_PROFILE_SELECTOR_PTY_EKS") == "1"
	deps := defaultShellDependencies()
	deps.AWS = func(_ context.Context, args, _ []string) ([]byte, error) {
		if args[0] != "eks" {
			t.Fatal("unexpected AWS operation")
		}
		if args[1] == "list-clusters" {
			return []byte(`{"clusters":["synthetic-cluster"]}`), nil
		}
		return nil, os.WriteFile(shellArg(args, "--kubeconfig"), []byte("synthetic kubeconfig"), 0600)
	}
	deps.Shell = func(_ context.Context, environment []string, _ io.Reader, _, _ io.Writer) error {
		if shellEnv(environment, "AWS_REGION") != "eu-west-1" {
			t.Fatal("incorrect selected region")
		}
		if withEKS && shellEnv(environment, "ASM_CLUSTER") != "synthetic-cluster" {
			t.Fatal("incorrect selected cluster")
		}
		_, err := io.WriteString(os.Stdout, "PTY_REGION=eu-west-1\n")
		return err
	}
	realShell := os.Getenv("ASM_PROFILE_SELECTOR_PTY_REAL_SHELL") == "1"
	if realShell {
		if _, err := os.Stat("/bin/bash"); err != nil {
			t.Skip("bash unavailable")
		}
		t.Setenv("SHELL", "/bin/bash")
		t.Setenv("ZDOTDIR", os.Getenv("HOME"))
		t.Setenv("PROMPT_COMMAND", "")
		t.Setenv("TMPDIR", t.TempDir())
		startup := "alias k='printf \"ALIAS_OK\\n\"'\n"
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".bash_profile"), []byte(startup), 0600); err != nil {
			t.Fatal(err)
		}
		deps.Shell = profileshell.Run
	}
	checks := 0
	root := newRoot(os.Stdin, os.Stdout, os.Stderr, auth.Service{Check: func(context.Context, string, config.Profile) (auth.Identity, error) { checks++; return identity, nil }}, configureDependencies{}, deps, versionInfo{})
	args := []string{"example-prod"}
	if withEKS {
		args = append(args, "--eks")
	}
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(os.Stdout, "PTY_AUTH_CHECKS=%d\n", checks); err != nil {
		t.Fatal(err)
	}
	if realShell {
		files, err := os.ReadDir(os.Getenv("TMPDIR"))
		if err != nil || len(files) != 0 {
			t.Fatal("temporary files retained after selected shell")
		}
		fmt.Println("PTY_TEMP_REMOVED=true")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), "aws-config")); err != nil {
		t.Fatal(err)
	}
}
