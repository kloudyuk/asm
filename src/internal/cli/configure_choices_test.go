package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
	"asm/internal/testutil"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/spf13/cobra"
)

func portalDocument(t *testing.T) *cfg.AWSDocument {
	t.Helper()
	doc, err := cfg.ParseAWSConfig([]byte(`[sso-session one]
sso_start_url = https://one.awsapps.com/start
sso_region = eu-west-1
[sso-session two]
sso_start_url = https://two.awsapps.com/start
sso_region = us-east-1
`))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestPortalSelectionAndPartialFlags(t *testing.T) {
	for _, mode := range []string{"choose second", "explicit URL", "explicit region", "new URL", "both flags", "add portal"} {
		t.Run(mode, func(t *testing.T) {
			options := configureOptions{}
			if mode == "explicit URL" {
				options.StartURL = "https://two.awsapps.com/start"
			}
			if mode == "explicit region" {
				options.SSORegion = "us-east-1"
			}
			if mode == "new URL" {
				options.StartURL = "https://new.awsapps.com/start"
			}
			if mode == "both flags" {
				options.StartURL = "https://two.awsapps.com/start"
				options.SSORegion = "us-east-1"
			}
			choices, texts := 0, 0
			prompt := prompter{ctx: context.Background(), in: strings.NewReader(""), out: io.Discard, fields: promptFields{
				one: func(_ context.Context, title string, labels []string, _ int, _ io.Reader, _ io.Writer) (int, error) {
					choices++
					switch mode {
					case "choose second":
						if len(labels) != 3 {
							t.Fatal("missing portal choices")
						}
						return 1, nil
					case "explicit URL":
						if title != "Choose an Identity Center region" || labels[0] != "us-east-1" || len(labels) != 2 {
							t.Fatal("SSO region choices were not scoped to explicit URL")
						}
						return 0, nil
					case "explicit region":
						if len(labels) != 2 || !strings.Contains(labels[0], "two.awsapps.com") {
							t.Fatal("portal choices ignored explicit SSO region")
						}
						return 0, nil
					case "add portal":
						return len(labels) - 1, nil
					default:
						t.Fatal("explicit or new portal unexpectedly prompted for known choices")
						return -1, nil
					}
				},
				text: func(_ context.Context, label, initial string, validate func(string) error, _ io.Reader, _ io.Writer) (string, error) {
					texts++
					if initial != "" {
						t.Fatal("new portal inherited defaults from another portal")
					}
					if label == "AWS start URL" {
						return "https://new.awsapps.com/start", nil
					}
					return "ap-south-1", nil
				},
			}}
			if err := configurePortal(&options, portalDocument(t), cfg.Preferences{}, prompt); err != nil {
				t.Fatal(err)
			}
			if mode == "new URL" || mode == "add portal" {
				if options.StartURL != "https://new.awsapps.com/start" || options.SSORegion != "ap-south-1" {
					t.Fatal("new portal retained another portal's region")
				}
			} else if options.StartURL != "https://two.awsapps.com/start" || options.SSORegion != "us-east-1" {
				t.Fatal("selected portal pair was not kept together")
			}
			if mode == "both flags" && (choices != 0 || texts != 0) {
				t.Fatal("explicit flags did not skip fields")
			}
		})
	}
}

func TestAccountRegionEditorAddsAndPreservesSelection(t *testing.T) {
	doc, _ := cfg.ParseAWSConfig([]byte("[profile known]\nregion = eu-west-1\n"))
	prefs := cfg.Preferences{Accounts: map[string]cfg.AccountPreferences{"123456789012": {Regions: []string{" eu-west-1 ", "eu-west-1"}}}}
	calls := 0
	prompt := prompter{ctx: context.Background(), in: strings.NewReader(""), out: io.Discard, fields: promptFields{
		many: func(_ context.Context, _ string, options, selected []string, _ io.Reader, _ io.Writer) (regionSelection, error) {
			calls++
			if calls == 1 {
				if !reflect.DeepEqual(selected, []string{"eu-west-1"}) {
					t.Fatal("saved region selections were not normalised")
				}
				return regionSelection{Regions: []string{"eu-west-1"}, AddMore: true}, nil
			}
			if !reflect.DeepEqual(selected, []string{"eu-west-1", "us-west-2"}) || !strings.Contains(strings.Join(options, ","), "us-west-2") {
				t.Fatal("added region did not return selected in editor")
			}
			return regionSelection{Regions: selected}, nil
		},
		text: func(context.Context, string, string, func(string) error, io.Reader, io.Writer) (string, error) {
			return "us-west-2, us-west-2", nil
		},
	}}
	got, err := configureRegions(&prefs, doc, "123456789012", prompt)
	if err != nil || calls != 2 || !reflect.DeepEqual(got, []string{"eu-west-1", "us-west-2"}) {
		t.Fatal("region editor did not save the confirmed set")
	}
	if prefs.Regions != nil {
		t.Fatal("region editor seeded global defaults")
	}
}

func TestNewWizardFieldCancellationPreservesConfiguration(t *testing.T) {
	for _, phase := range []string{"portal", "regions", "profile region", "profile name", "confirmation"} {
		t.Run(phase, func(t *testing.T) {
			options, deps, _ := wizardFixture(t)
			beforeAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			beforePrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if phase == "portal" {
				options.StartURL = ""
				options.SSORegion = ""
			}
			if phase == "profile region" {
				options.Region = ""
			}
			oldOne := deps.fields.one
			oldText := deps.fields.text
			deps.fields.one = func(ctx context.Context, title string, labels []string, initial int, input io.Reader, output io.Writer) (int, error) {
				if (phase == "portal" && title == "Choose an AWS portal") || (phase == "profile region" && title == "Choose the default AWS region for this profile") || (phase == "profile name" && title == "Choose a profile to configure") {
					return -1, errSelectionCancelled
				}
				return oldOne(ctx, title, labels, initial, input, output)
			}
			if phase == "regions" {
				deps.fields.many = func(context.Context, string, []string, []string, io.Reader, io.Writer) (regionSelection, error) {
					return regionSelection{}, errSelectionCancelled
				}
			}
			deps.fields.text = func(ctx context.Context, title, initial string, validate func(string) error, input io.Reader, output io.Writer) (string, error) {
				if phase == "confirmation" && strings.HasPrefix(title, "Save AWS") {
					return "", errSelectionCancelled
				}
				return oldText(ctx, title, initial, validate, input, output)
			}
			var output bytes.Buffer
			if err := configure(context.Background(), options, strings.NewReader("new-profile\ny\n"), &output, deps); err != nil {
				t.Fatal(err)
			}
			afterAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			afterPrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if !bytes.Equal(beforeAWS, afterAWS) || !bytes.Equal(beforePrefs, afterPrefs) || !strings.Contains(output.String(), "No configuration changes saved.") {
				t.Fatal("cancelled wizard changed configuration or reported an error")
			}
		})
	}
}

func TestSharedFormsCancelAndValidate(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{selectorCode(tea.KeyEscape), tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl})} {
		value := ""
		selected := []string{}
		addMore := false
		for _, form := range []*huh.Form{textForm("AWS start URL", "", &value, validateStartURL), regionEditorForm("Regions", []string{"eu-west-1"}, &selected, &addMore)} {
			form.Init()
			selectorUpdate(form, key)
			if form.State != huh.StateAborted {
				t.Fatal("shared input did not cancel")
			}
		}
	}
	for _, test := range []struct {
		validate func(string) error
		value    string
	}{{validateStartURL, "http://example.com"}, {validateRegion, "invalid"}, {validateIdentity, "bad/name"}, {validateProfileName, "default"}} {
		if test.validate(test.value) == nil {
			t.Fatal("invalid input accepted")
		}
	}
}

func TestInvalidConfigureFlagsDoNotOpenWizard(t *testing.T) {
	for _, args := range [][]string{{"configure", "--start-url="}, {"configure", "--sso-region="}, {"configure", "--region="}, {"configure", "--start-url=http://example.com"}, {"configure", "--sso-region=bad"}} {
		root := newRoot(strings.NewReader(""), io.Discard, io.Discard, defaultConfigureDependencies().auth, configureDependencies{}, defaultShellDependencies(), versionInfo{})
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatal("invalid explicit flag reached wizard")
		}
	}
	root := newRoot(strings.NewReader(""), io.Discard, io.Discard, defaultConfigureDependencies().auth, configureDependencies{}, defaultShellDependencies(), versionInfo{})
	var output bytes.Buffer
	root.SetErr(&output)
	root.RunE = func(_ *cobra.Command, _ []string) error { return context.Canceled }
	if code := execute(root, false); code != 130 || strings.Contains(output.String(), "ERROR:") || !strings.Contains(output.String(), "Cancelled.") {
		t.Fatal("signal cancellation was reported as an error")
	}
}

// Explicit synthetic terminal helper: fake authentication and temporary configs only.
func TestConfigureUXPTYHelper(t *testing.T) {
	if os.Getenv("ASM_CONFIGURE_UX_PTY") != "1" {
		t.Skip("explicit synthetic terminal helper")
	}
	options, deps, role := wizardFixture(t)
	options.ExpectedIdentity, options.StartURL, options.SSORegion, options.Region = "", "", "", ""
	path := os.Getenv("AWS_CONFIG_FILE")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("\n[sso-session other]\nsso_start_url = https://other.awsapps.com/start\nsso_region = us-east-1\n")...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{os.Getenv("AWS_CONFIG_FILE"), os.Getenv("ASM_CONFIG_FILE")} {
		for _, suffix := range []string{"1", "2"} {
			if err := os.WriteFile(path+".asm-backup-"+suffix, []byte("synthetic earlier version"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	beforeAWS, _ := os.ReadFile(path)
	beforePrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	deps.fields = defaultPromptFields()
	deps.selectIdentity = selectIdentity
	deps.selectRole = selectRole
	check := deps.auth.Check
	checks := 0
	deps.auth.Check = func(ctx context.Context, name string, p cfg.Profile) (authentication.Identity, error) {
		checks++
		if p.StartURL != "https://other.awsapps.com/start" || p.SSORegion != "us-east-1" {
			t.Fatal("terminal selected a mixed portal/region pair")
		}
		return check(ctx, name, p)
	}
	if err := configure(context.Background(), options, os.Stdin, os.Stdout, deps); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ASM_CONFIGURE_UX_PTY_SAVE") == "1" {
		name := "third-profile"
		if os.Getenv("ASM_CONFIGURE_UX_PTY_OVERWRITE") == "1" {
			name = "example-prod"
		}
		configured, err := cfg.ReadProfile(name)
		if err != nil || configured.StartURL != "https://other.awsapps.com/start" || configured.SSORegion != "us-east-1" || configured.Region != "us-east-2" || configured.AccountID != role.AccountID || configured.Role != role.Role {
			t.Fatal("terminal saved the wrong profile binding")
		}
		regions := testutil.LoadPreferences(t).Accounts[role.AccountID].Regions
		if !reflect.DeepEqual(regions, []string{"eu-west-1", "us-east-2"}) {
			t.Fatal("terminal lost region selections")
		}
		for _, path := range []string{os.Getenv("AWS_CONFIG_FILE"), os.Getenv("ASM_CONFIG_FILE")} {
			backups, err := filepath.Glob(path + ".asm-backup*")
			if err != nil || len(backups) != 1 || backups[0] != path+".asm-backup" {
				t.Fatal("terminal save retained extra backups")
			}
		}
		fmt.Println("PTY_CONFIGURED=true\nPTY_SINGLE_BACKUP=true")
	} else {
		afterAWS, _ := os.ReadFile(path)
		afterPrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
		if !bytes.Equal(beforeAWS, afterAWS) || !bytes.Equal(beforePrefs, afterPrefs) {
			t.Fatal("cancelled terminal flow wrote configuration")
		}
		fmt.Println("PTY_UNCHANGED=true")
	}
	fmt.Printf("PTY_AUTH_CHECKS=%d\n", checks)
}

func TestCancellationPreservesCleanupFailures(t *testing.T) {
	for _, cleanupFailed := range []bool{false, true} {
		failure := error(context.Canceled)
		if cleanupFailed {
			failure = errors.Join(failure, errors.New("synthetic cleanup failure"))
		}
		var output bytes.Buffer
		root := &cobra.Command{Use: "asm", SilenceErrors: true, SilenceUsage: true, RunE: func(*cobra.Command, []string) error { return failure }}
		root.SetArgs([]string{})
		root.SetErr(&output)
		code := execute(root, false)
		if cleanupFailed {
			if code != 1 || !strings.Contains(output.String(), "ERROR:") || !strings.Contains(output.String(), "synthetic cleanup failure") {
				t.Fatal("cancellation hid a cleanup failure")
			}
		} else if code != 130 || strings.Contains(output.String(), "ERROR:") {
			t.Fatal("clean cancellation was reported as an error")
		}
	}
}

func TestUnchangedWizardStillDetectsConcurrentEdits(t *testing.T) {
	options, deps, _ := wizardFixture(t)
	if err := configure(context.Background(), options, strings.NewReader("same-profile\ny\n"), io.Discard, deps); err != nil {
		t.Fatal(err)
	}
	originalText := deps.fields.text
	deps.fields.text = func(ctx context.Context, label, initial string, validate func(string) error, input io.Reader, output io.Writer) (string, error) {
		if strings.HasPrefix(label, "Save AWS configuration") {
			file, err := os.OpenFile(os.Getenv("AWS_CONFIG_FILE"), os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString("\n# concurrent edit\n"); err != nil {
				file.Close()
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
		}
		return originalText(ctx, label, initial, validate, input, output)
	}
	var output bytes.Buffer
	err := configure(context.Background(), options, strings.NewReader("same-profile\ny\n"), &output, deps)
	if err == nil || !strings.Contains(err.Error(), "changed during configure") || strings.Contains(output.String(), "already up to date") {
		t.Fatal("no-op wizard missed an external edit")
	}
	data, err := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	if err != nil || !bytes.HasSuffix(data, []byte("# concurrent edit\n")) {
		t.Fatal("external edit was lost")
	}
}
