package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"asm/internal/auth"
	"asm/internal/config"
	"asm/internal/eks"
	profileshell "asm/internal/shell"
	"asm/internal/ssm"
	"asm/internal/testutil"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

func TestSSMFlagUsesSharedRegionAuthAndIsolation(t *testing.T) {
	for _, mode := range []string{"selected", "override", "cancel region", "cancel instance", "wrong identity", "discovery failure", "empty", "invalid selection", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			_, identity := testutil.AuthFixture(t)
			t.Setenv("AWS_PROFILE", "parent")
			t.Setenv("AWS_REGION", "us-west-2")
			t.Setenv("AWS_ACCESS_KEY_ID", "synthetic-parent-key")
			t.Setenv("KUBECONFIG", "parent-kubeconfig")
			chosen, authenticated, connected := false, false, false
			awsCalls := 0
			region := "eu-west-1"
			if mode == "override" {
				region = "us-east-1"
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			service := auth.Service{Check: func(_ context.Context, _ string, p config.Profile) (auth.Identity, error) {
				if p.Region != region || p.SSORegion != "eu-west-1" {
					t.Fatal("SSM authentication lost selected region or changed SSO region")
				}
				if !chosen && mode != "override" {
					t.Fatal("authentication preceded region selection")
				}
				authenticated = true
				if mode == "wrong identity" {
					identity.Arn = strings.Replace(identity.Arn, "admin@example.com", "wrong@example.com", 1)
				}
				return identity, nil
			}}
			deps := profileshell.Dependencies{
				ChooseRegion: func(context.Context, []string, io.Reader, io.Writer) (int, error) {
					chosen = true
					if mode == "cancel region" {
						return -1, profileshell.ErrSelectionCancelled
					}
					return 0, nil
				},
				ChooseCluster: func(context.Context, []eks.Cluster, io.Reader, io.Writer) (int, error) {
					t.Fatal("SSM chose a cluster")
					return -1, nil
				},
				Shell: func(context.Context, []string, io.Reader, io.Writer, io.Writer) error {
					t.Fatal("SSM launched a local shell")
					return nil
				},
				AWS: func(_ context.Context, args, environment []string) ([]byte, error) {
					awsCalls++
					if !authenticated || args[0] != "ec2" || args[1] != "describe-instances" || shellArg(args, "--profile") != "example-prod" || shellArg(args, "--region") != region {
						t.Fatal("SSM discovery left verified context")
					}
					if shellEnv(environment, "AWS_ACCESS_KEY_ID") != "" {
						t.Fatal("ambient credentials reached discovery")
					}
					if mode == "discovery failure" {
						return nil, errors.New("synthetic discovery failure")
					}
					if mode == "empty" {
						return []byte(`{"Reservations":[]}`), nil
					}
					return []byte(`{"Reservations":[{"Instances":[{"InstanceId":"i-01234567","State":{"Name":"running"},"PrivateIpAddress":"10.0.0.1","Tags":[{"Key":"Name","Value":"web"}]}]}]}`), nil
				},
				ChooseInstance: func(_ context.Context, instances []ssm.Instance, _ io.Reader, _ io.Writer) (int, error) {
					if len(instances) != 1 || instances[0].ID != "i-01234567" {
						t.Fatal("incorrect instances")
					}
					if mode == "cancel instance" {
						return -1, profileshell.ErrSelectionCancelled
					}
					if mode == "invalid selection" {
						return 3, nil
					}
					if mode == "cancelled" {
						cancel()
					}
					return 0, nil
				},
				SSM: func(_ context.Context, profile, selectedRegion, target string, environment []string) error {
					connected = true
					if profile != "example-prod" || selectedRegion != region || target != "i-01234567" || shellEnv(environment, "AWS_PROFILE") != profile || shellEnv(environment, "AWS_REGION") != region || shellEnv(environment, "AWS_DEFAULT_REGION") != region || shellEnv(environment, "AWS_ACCESS_KEY_ID") != "" || shellEnv(environment, "KUBECONFIG") != "parent-kubeconfig" {
						t.Fatal("SSM handoff lost selected context or changed Kubernetes config")
					}
					return nil
				},
			}
			var output bytes.Buffer
			root := newRoot(strings.NewReader(""), &output, &output, service, configureDependencies{}, deps, versionInfo{})
			args := []string{"example-prod", "--ssm"}
			if mode == "override" {
				args = append(args, "--region", region)
			}
			root.SetArgs(args)
			root.SetContext(ctx)
			err := root.Execute()
			wantError := mode == "wrong identity" || mode == "discovery failure" || mode == "empty" || mode == "invalid selection" || mode == "cancelled"
			if (err != nil) != wantError || connected != (mode == "selected" || mode == "override") {
				t.Fatalf("mode=%s connected=%v error=%v", mode, connected, err)
			}
			if (mode == "cancel region" || mode == "wrong identity") && awsCalls != 0 {
				t.Fatal("unverified/cancelled workflow queried EC2")
			}
			if os.Getenv("AWS_PROFILE") != "parent" || os.Getenv("KUBECONFIG") != "parent-kubeconfig" {
				t.Fatal("parent environment changed")
			}
		})
	}
}
func TestSSMAndEKSAreMutuallyExclusiveBeforeAuthentication(t *testing.T) {
	for _, args := range [][]string{{"example-prod", "--eks", "--ssm"}, {"--ssm"}} {
		root := newRoot(strings.NewReader(""), io.Discard, io.Discard, auth.Service{}, configureDependencies{}, profileshell.Dependencies{}, versionInfo{})
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatal("invalid SSM flags were accepted")
		}
	}
	if err := profileshell.Open(context.Background(), "missing", profileshell.Options{EKS: true, SSM: true}, nil, io.Discard, io.Discard, auth.Service{}, profileshell.Dependencies{}); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatal("workflow bypassed mutual exclusion")
	}
}
func TestInstanceSelectorFiltersAndCancels(t *testing.T) {
	instances := []ssm.Instance{{ID: "i-01234567", Name: "same-name", PrivateIP: "10.0.0.1"}, {ID: "i-89abcdef", Name: "same-name", PrivateIP: "10.0.0.2"}}
	selected := -1
	form := instanceSelectorForm(instances, &selected).WithWidth(120)
	form.Init()
	if form.State != huh.StateNormal || !strings.Contains(form.View(), "i-01234567") || !strings.Contains(form.View(), "i-89abcdef") {
		t.Fatal("instances are ambiguous or selector auto-completed")
	}
	selectorUpdate(form, selectorKey('/'))
	for _, r := range "10.0.0.2" {
		selectorUpdate(form, selectorKey(r))
	}
	selectorUpdate(form, selectorCode(tea.KeyEnter))
	if selected != 1 || form.State != huh.StateCompleted {
		t.Fatal("instance filtering did not select target")
	}
	for _, key := range []tea.KeyPressMsg{selectorCode(tea.KeyEscape), tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl})} {
		form = instanceSelectorForm(instances, &selected)
		form.Init()
		selectorUpdate(form, key)
		if form.State != huh.StateAborted {
			t.Fatal("instance selector did not cancel")
		}
	}
	form = instanceSelectorForm([]ssm.Instance{{ID: "i-01234567", Name: "name\x1b]0;private-title\a\nnext\u202e"}}, &selected)
	form.Init()
	if strings.Contains(form.View(), "\x1b]0;private-title") || strings.Contains(form.View(), "\u202e") || strings.Contains(form.View(), "\anext") {
		t.Fatal("instance tag can control the terminal")
	}
}

// Explicit terminal-only helper using fake EC2 responses and an exec'd fake plugin.
func TestSSMPTYHelper(t *testing.T) {
	if os.Getenv("ASM_SSM_PTY") != "1" {
		t.Skip("explicit synthetic terminal helper")
	}
	_, identity := testutil.AuthFixture(t)
	bin := t.TempDir()
	aws := `#!/bin/sh
if [ "$1" = ec2 ] && [ "$2" = describe-instances ]; then
 printf '%s\n' '{"Reservations":[{"Instances":[{"InstanceId":"i-01234567","State":{"Name":"running"},"PrivateIpAddress":"10.0.0.1","Tags":[{"Key":"Name","Value":"web"}]}]}]}'
 exit 0
fi
exec session-manager-plugin "$@"
`
	plugin := `#!/bin/sh
[ -t 0 ] && [ -t 1 ] || exit 92
[ -z "${AWS_ACCESS_KEY_ID+x}" ] || exit 93
[ "$AWS_PROFILE" = example-prod ] || exit 94
printf 'SSM_REGION=%s\n' "$AWS_REGION"
printf 'SSM_ARG=%s\n' "$@"
trap 'exit 130' INT
printf 'SSM_READY\n'
while IFS= read -r answer; do
 case "$answer" in
  exit7) exit 7;;
  *) printf 'SSM_INPUT=%s\n' "$answer";;
 esac
done
`
	for name, script := range map[string]string{"aws": aws, "session-manager-plugin": plugin} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("AWS_ACCESS_KEY_ID", "synthetic-parent")
	deps := defaultShellDependencies()
	service := auth.Service{Check: func(context.Context, string, config.Profile) (auth.Identity, error) { return identity, nil }}
	root := newRoot(os.Stdin, os.Stdout, os.Stderr, service, configureDependencies{}, deps, versionInfo{})
	args := []string{"example-prod", "--ssm"}
	if os.Getenv("ASM_SSM_PTY_OVERRIDE") == "1" {
		args = append(args, "--region", "us-east-1")
	}
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ASM_SSM_PTY_CANCEL") == "1" {
		fmt.Println("SSM_CANCELLED=true")
		return
	}
	t.Fatal("SSM process handoff unexpectedly returned")
}
