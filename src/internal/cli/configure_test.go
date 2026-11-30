package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func wizardFixture(t *testing.T) (configureOptions, configureDependencies, authentication.Role) {
	p, _ := testutil.AuthFixture(t)
	role := authentication.Role{AccountID: "999999999999", AccountName: "New Development", Role: "ReadOnly"}
	prefs := testutil.LoadPreferences(t)
	prefs.Accounts = map[string]cfg.AccountPreferences{
		p.AccountID:    {Regions: []string{"eu-west-1"}},
		role.AccountID: {Regions: []string{"eu-west-1"}},
	}
	if err := testutil.WritePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	options := configureOptions{StartURL: p.StartURL, SSORegion: p.SSORegion, ExpectedIdentity: "admin@example.com", Region: "eu-west-1"}
	deps := configureDependencies{
		fields: scriptedFields(),
		auth: authentication.Service{
			Login: func(ctx context.Context, profile, identity string, environment []string) error {
				if profile != "asm-configure" || identity != "admin@example.com" {
					t.Fatal("wrong login target")
				}
				for _, entry := range environment {
					if entry == "AWS_CONFIG_FILE="+os.Getenv("AWS_CONFIG_FILE") {
						t.Fatal("login used real config")
					}
				}
				return nil
			},
			DiscoverRoles: func(context.Context, cfg.Profile) ([]authentication.Role, error) {
				return []authentication.Role{{AccountID: p.AccountID, AccountName: "Existing", Role: p.Role}, role}, nil
			},
			Check: func(_ context.Context, _ string, p cfg.Profile) (authentication.Identity, error) {
				return authentication.Identity{Account: p.AccountID, Arn: fmt.Sprintf("arn:aws:sts::%s:assumed-role/AWSReservedSSO_%s_0123456789abcdef/admin@example.com", p.AccountID, p.Role)}, nil
			},
		},
		selectRole: func(_ context.Context, choices []roleChoice, _ io.Reader, _ io.Writer) (int, error) { return 1, nil },
		save:       cfg.SaveConfiguration,
	}
	return options, deps, role
}

func wizardInput(answers string) string { return answers }

func TestConfigureChangesExactlyOneProfile(t *testing.T) {
	options, deps, role := wizardFixture(t)
	before, _ := cfg.LoadAWSDocument()
	original := string(before.SectionBytes("profile example-prod"))
	var output bytes.Buffer
	if err := configure(context.Background(), options, strings.NewReader(wizardInput("new-dev\nyes\n")), &output, deps); err != nil {
		t.Fatal(err)
	}
	doc, _ := cfg.LoadAWSDocument()
	if strings.TrimRight(string(doc.SectionBytes("profile example-prod")), "\r\n") != strings.TrimRight(original, "\r\n") {
		t.Fatal("unselected profile changed")
	}
	names, _ := doc.Bindings("admin@example.com", role.Binding())
	if len(names) != 1 || names[0] != "new-dev" {
		t.Fatal("selected profile missing")
	}
	if !strings.Contains(output.String(), "Complete new profile block") || strings.Count(output.String(), "Save AWS configuration") != 1 {
		t.Fatal("final preview/confirmation missing")
	}
	if strings.Contains(output.String(), "Action (add/skip)") {
		t.Fatal("old per-role prompts retained")
	}
}

func TestConfigureKeepsUnselectedRolesAvailable(t *testing.T) {
	options, deps, _ := wizardFixture(t)
	selections := 0
	deps.selectRole = func(_ context.Context, choices []roleChoice, _ io.Reader, _ io.Writer) (int, error) {
		selections++
		if len(choices) != 2 {
			t.Fatal("a role disappeared between configure runs")
		}
		return 1, nil
	}
	for i := 0; i < 2; i++ {
		if err := configure(context.Background(), options, strings.NewReader(wizardInput("new-dev\nyes\n")), &bytes.Buffer{}, deps); err != nil {
			t.Fatal(err)
		}
	}
	if selections != 2 {
		t.Fatal("list was not presented each run")
	}
}

func TestConfigureReusesValidAuthenticationAndRetriesOnlyAuthenticationErrors(t *testing.T) {
	for _, mode := range []string{"valid", "expired", "always expired", "network", "force login"} {
		t.Run(mode, func(t *testing.T) {
			options, deps, _ := wizardFixture(t)
			options.ForceLogin = mode == "force login"
			originalDiscover := deps.auth.DiscoverRoles
			logins, discoveries := 0, 0
			deps.auth.Login = func(context.Context, string, string, []string) error { logins++; return nil }
			deps.auth.DiscoverRoles = func(ctx context.Context, p cfg.Profile) ([]authentication.Role, error) {
				if mode == "force login" && logins != 1 {
					t.Fatal("force-login reused a cached session before interactive login")
				}
				discoveries++
				if mode == "network" {
					return nil, errors.New("network failure")
				}
				if mode == "always expired" || (mode == "expired" && logins == 0) {
					return nil, authentication.ErrLoginRequired
				}
				return originalDiscover(ctx, p)
			}
			err := configure(context.Background(), options, strings.NewReader(wizardInput("new-dev\nyes\n")), &bytes.Buffer{}, deps)
			if (err != nil) != (mode == "network" || mode == "always expired") {
				t.Fatalf("err=%v", err)
			}
			want := 0
			if mode == "expired" || mode == "always expired" || mode == "force login" {
				want = 1
			}
			if logins != want {
				t.Fatalf("logins=%d want=%d", logins, want)
			}
			if mode == "always expired" && discoveries != 2 {
				t.Fatal("authentication retry loop")
			}
		})
	}
}

func TestConfigureCancellationAndIdentityFailuresPreserveFiles(t *testing.T) {
	for _, mode := range []string{"selector cancel", "save cancel", "eof", "wrong user", "wrong selected user", "discovery failure"} {
		t.Run(mode, func(t *testing.T) {
			options, deps, _ := wizardFixture(t)
			awsBefore, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			prefsBefore, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			input := wizardInput("new-dev\nno\n")
			if mode == "selector cancel" {
				deps.selectRole = func(context.Context, []roleChoice, io.Reader, io.Writer) (int, error) {
					return -1, errSelectionCancelled
				}
			}
			if mode == "eof" {
				input = ""
			}
			check := deps.auth.Check
			if mode == "wrong user" || mode == "wrong selected user" {
				deps.auth.Check = func(ctx context.Context, profile string, p cfg.Profile) (authentication.Identity, error) {
					identity, err := check(ctx, profile, p)
					if mode == "wrong user" || p.Role == "ReadOnly" {
						identity.Arn = strings.Replace(identity.Arn, "admin@example.com", "wrong@example.com", 1)
					}
					return identity, err
				}
			}
			if mode == "discovery failure" {
				deps.auth.DiscoverRoles = func(context.Context, cfg.Profile) ([]authentication.Role, error) { return nil, errors.New("failure") }
			}
			err := configure(context.Background(), options, strings.NewReader(input), &bytes.Buffer{}, deps)
			if (err != nil) != (mode != "selector cancel" && mode != "save cancel") {
				t.Fatalf("err=%v", err)
			}
			awsAfter, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			prefsAfter, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if !bytes.Equal(awsBefore, awsAfter) || !bytes.Equal(prefsBefore, prefsAfter) {
				t.Fatal("failed/cancelled configure wrote files")
			}
			if mode == "wrong user" || mode == "wrong selected user" {
				if !strings.Contains(err.Error(), "retry with asm configure --force-login --expected-identity admin@example.com") || strings.Contains(err.Error(), "asm login") {
					t.Fatalf("wrong recovery advice: %v", err)
				}
			}
		})
	}
}

func TestConfigureDefaultsToMatchingExistingFriendlyName(t *testing.T) {
	options, deps, _ := wizardFixture(t)
	deps.selectRole = func(_ context.Context, choices []roleChoice, _ io.Reader, _ io.Writer) (int, error) {
		if len(choices[0].Profiles) != 1 || choices[0].Profiles[0] != "example-prod" {
			t.Fatal("existing profile not labelled")
		}
		return 0, nil
	}
	if err := configure(context.Background(), options, strings.NewReader(wizardInput("\nyes\n")), &bytes.Buffer{}, deps); err != nil {
		t.Fatal(err)
	}
	doc, _ := cfg.LoadAWSDocument()
	names := doc.ProfileNames()
	if len(names) != 1 || names[0] != "example-prod" {
		t.Fatal("friendly name lost")
	}
	session, _ := doc.Value("profile example-prod", "sso_session")
	if session != "admin@example.com" {
		t.Fatal("selected profile not updated")
	}
}

func TestConfigureBootstrapsWithoutConfigFiles(t *testing.T) {
	_, deps, role := wizardFixture(t)
	for _, name := range []string{"AWS_CONFIG_FILE", "ASM_CONFIG_FILE"} {
		if err := os.Remove(os.Getenv(name)); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	one := deps.fields.one
	deps.fields.one = func(ctx context.Context, title string, options []string, initial int, input io.Reader, output io.Writer) (int, error) {
		if title == "Choose the default AWS region for this profile" {
			if strings.Join(options[:2], ",") != "ca-central-1,us-west-2" {
				t.Fatal("region choices were not scoped to the selected account")
			}
			return 1, nil
		}
		return one(ctx, title, options, initial, input, output)
	}
	input := "admin@example.com\nhttps://new.awsapps.com/start\nap-south-1\nca-central-1, us-west-2\nfirst-profile\ny\n"
	if err := configure(context.Background(), configureOptions{}, strings.NewReader(input), &output, deps); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"AWS start URL", "Identity Center region", "AWS regions for this account (comma-separated)"} {
		if !strings.Contains(output.String(), label+": ") || strings.Contains(output.String(), label+" [") {
			t.Fatalf("fresh prompt %q supplied an implicit default", label)
		}
	}
	profile, err := cfg.ReadProfile("first-profile")
	if err != nil {
		t.Fatal(err)
	}
	if profile.StartURL != "https://new.awsapps.com/start" || profile.SSORegion != "ap-south-1" || profile.Region != "us-west-2" {
		t.Fatal("entered portal and regions were not saved")
	}
	prefs := testutil.LoadPreferences(t)
	if prefs.Regions != nil {
		t.Fatal("configure seeded global regions")
	}
	if strings.Join(prefs.Accounts[role.AccountID].Regions, ",") != "ca-central-1,us-west-2" {
		t.Fatal("entered account regions were not saved")
	}
}

func TestConfigureAcceptsMixedCaseAuthenticatedUsername(t *testing.T) {
	options, deps, _ := wizardFixture(t)
	check := deps.auth.Check
	deps.auth.Check = func(ctx context.Context, profile string, p cfg.Profile) (authentication.Identity, error) {
		actual, err := check(ctx, profile, p)
		actual.Arn = strings.Replace(actual.Arn, "admin@example.com", "Admin@Example.com", 1)
		return actual, err
	}
	deps.auth.Login = func(context.Context, string, string, []string) error {
		t.Fatal("valid username casing triggered login")
		return nil
	}
	if err := configure(context.Background(), options, strings.NewReader(wizardInput("new-dev\nyes\n")), &bytes.Buffer{}, deps); err != nil {
		t.Fatal(err)
	}
	doc, err := cfg.LoadAWSDocument()
	if err != nil || !doc.HasProfile("new-dev") {
		t.Fatalf("profile not saved: %v", err)
	}
}

func TestConfigureSaveConfirmation(t *testing.T) {
	for _, test := range []struct {
		answer string
		save   bool
		retry  bool
	}{
		{answer: "y", save: true},
		{answer: "Y", save: true},
		{answer: "yes", save: true},
		{answer: "YES", save: true},
		{answer: "yEs", save: true},
		{answer: " Y ", save: true},
		{answer: "n"},
		{answer: "N"},
		{answer: "no"},
		{answer: "NO"},
		{answer: "nO"},
		{answer: " N "},
		{answer: ""},
		{answer: "maybe\nY", save: true, retry: true},
	} {
		t.Run(test.answer, func(t *testing.T) {
			options, deps, _ := wizardFixture(t)
			saves := 0
			deps.save = func(cfg.FileSnapshot, cfg.FileSnapshot, []byte, []byte) ([]string, error) {
				saves++
				return nil, nil
			}
			var output bytes.Buffer
			if err := configure(context.Background(), options, strings.NewReader(wizardInput("new-dev\n"+test.answer+"\n")), &output, deps); err != nil {
				t.Fatal(err)
			}
			wantSaves, wantPrompts := 0, 1
			if test.save {
				wantSaves = 1
			}
			if test.retry {
				wantPrompts = 2
			}
			if saves != wantSaves {
				t.Fatalf("saves=%d want=%d", saves, wantSaves)
			}
			if got := strings.Count(output.String(), "Save AWS configuration and asm preferences? (y/n) [n]: "); got != wantPrompts {
				t.Fatalf("confirmation prompts=%d want=%d", got, wantPrompts)
			}
			if strings.Contains(output.String(), "Enter y/yes or n/no") != test.retry {
				t.Fatalf("unexpected validation result: %s", output.String())
			}
		})
	}
}
