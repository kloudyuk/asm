package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func TestIdentitySelectorNavigationAndFiltering(t *testing.T) {
	for _, mode := range []string{"arrows", "filter", "new", "single"} {
		t.Run(mode, func(t *testing.T) {
			identities := []string{"admin@example.com", "standard@example.com"}
			if mode == "single" {
				identities = identities[:1]
			}
			selected := -1
			form := identitySelectorForm(identities, &selected).WithWidth(110)
			form.Init()
			if form.State != huh.StateNormal || !strings.Contains(form.View(), "admin@example.com") || !strings.Contains(form.View(), "Add a new identity") {
				t.Fatal("identity choices missing or selected automatically")
			}
			want := 1
			switch mode {
			case "filter":
				selectorUpdate(form, selectorKey('/'))
				for _, r := range "standard" {
					selectorUpdate(form, selectorKey(r))
				}
			case "new":
				selectorUpdate(form, selectorCode(tea.KeyDown))
				selectorUpdate(form, selectorCode(tea.KeyDown))
				want = len(identities)
			default:
				selectorUpdate(form, selectorCode(tea.KeyDown))
			}
			if form.State != huh.StateNormal {
				t.Fatal("highlighting committed an identity")
			}
			selectorUpdate(form, selectorCode(tea.KeyEnter))
			if selected != want || form.State != huh.StateCompleted {
				t.Fatalf("selected=%d state=%v", selected, form.State)
			}
		})
	}
	selected := -1
	form := identitySelectorForm([]string{"admin@example.com"}, &selected)
	form.Init()
	selectorUpdate(form, selectorKey('/'))
	selectorUpdate(form, selectorCode(tea.KeyEscape))
	if form.State != huh.StateAborted {
		t.Fatal("Escape did not cancel identity selection")
	}
	if _, err := selectIdentity(context.Background(), nil, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("empty known-identity list accepted")
	}
}

func TestConfigureSelectsKnownIdentityWithoutTextPrompt(t *testing.T) {
	for _, multiple := range []bool{false, true} {
		t.Run(fmt.Sprint(multiple), func(t *testing.T) {
			options, deps, _ := wizardFixture(t)
			options.ExpectedIdentity = ""
			prefs := testutil.LoadPreferences(t)
			prefs.Sessions["duplicate"] = cfg.Session{ExpectedIdentity: "ADMIN@EXAMPLE.COM"}
			want := []string{"admin@example.com"}
			index := 0
			if multiple {
				prefs.Sessions["another"] = cfg.Session{ExpectedIdentity: "a-user@example.com"}
				want = []string{"a-user@example.com", "admin@example.com"}
				index = 1
			}
			if err := testutil.WritePreferences(prefs); err != nil {
				t.Fatal(err)
			}
			calls := 0
			deps.selectIdentity = func(_ context.Context, known []string, _ io.Reader, _ io.Writer) (int, error) {
				calls++
				if !reflect.DeepEqual(known, want) {
					t.Fatalf("identities=%v", known)
				}
				return index, nil
			}
			var output bytes.Buffer
			if err := configure(context.Background(), options, strings.NewReader(wizardInput("selected-identity\ny\n")), &output, deps); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || strings.Contains(output.String(), "Identity to sign in as") || strings.Contains(output.String(), "Known identities:") {
				t.Fatal("known selection did not replace the text prompt")
			}
			if testutil.LoadPreferences(t).Sessions["admin@example.com"].ExpectedIdentity != "admin@example.com" {
				t.Fatal("selected identity not saved")
			}
		})
	}
}

func TestConfigureNewIdentityAndFirstRun(t *testing.T) {
	for _, mode := range []string{"new", "new cancelled", "first run"} {
		t.Run(mode, func(t *testing.T) {
			options, deps, _ := wizardFixture(t)
			options.ExpectedIdentity = ""
			identity := "new@example.com"
			beforeAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			beforePrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if mode == "first run" {
				os.Remove(os.Getenv("AWS_CONFIG_FILE"))
				os.Remove(os.Getenv("ASM_CONFIG_FILE"))
				deps.selectIdentity = func(context.Context, []string, io.Reader, io.Writer) (int, error) {
					t.Fatal("first run showed a one-option selector")
					return -1, nil
				}
			} else {
				deps.selectIdentity = func(_ context.Context, known []string, _ io.Reader, _ io.Writer) (int, error) { return len(known), nil }
			}
			check := deps.auth.Check
			deps.auth.Check = func(ctx context.Context, profile string, p cfg.Profile) (authentication.Identity, error) {
				if mode != "first run" {
					if _, ok := testutil.LoadPreferences(t).Sessions[identity]; ok {
						t.Fatal("new identity saved before confirmation")
					}
				}
				actual, err := check(ctx, profile, p)
				actual.Arn = strings.Replace(actual.Arn, "admin@example.com", identity, 1)
				return actual, err
			}
			answer := "y"
			if mode == "new cancelled" {
				answer = "n"
			}
			afterProfile := ""
			if mode == "first run" {
				afterProfile = "us-east-2\n"
			}
			input := "invalid/name\n" + identity + "\n" + afterProfile + wizardInput("new-identity\n"+answer+"\n")
			var output bytes.Buffer
			if err := configure(context.Background(), options, strings.NewReader(input), &output, deps); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), "Identity to sign in as:") || !strings.Contains(output.String(), "Enter a username without spaces, slashes or control characters") {
				t.Fatal("new-identity input did not validate")
			}
			if mode == "new cancelled" {
				afterAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
				afterPrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
				if !bytes.Equal(beforeAWS, afterAWS) || !bytes.Equal(beforePrefs, afterPrefs) {
					t.Fatal("cancel saved identity/configuration")
				}
			} else if testutil.LoadPreferences(t).Sessions[identity].ExpectedIdentity != identity {
				t.Fatal("new identity not saved with final confirmation")
			}
		})
	}
}

func TestConfigureIdentityFlagSkipsSelectorAndText(t *testing.T) {
	options, deps, _ := wizardFixture(t)
	deps.selectIdentity = func(context.Context, []string, io.Reader, io.Writer) (int, error) {
		t.Fatal("identity flag opened selector")
		return -1, nil
	}
	var output bytes.Buffer
	if err := configure(context.Background(), options, strings.NewReader(wizardInput("flag-identity\nn\n")), &output, deps); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "Identity to sign in as") || strings.Contains(output.String(), "Choose an identity") {
		t.Fatal("identity flag did not bypass identity input")
	}
}

func TestIdentityCancellationAndFailuresDoNotAuthenticateOrSave(t *testing.T) {
	for _, mode := range []string{"cancel", "selector error", "invalid index", "add EOF", "invalid flag"} {
		t.Run(mode, func(t *testing.T) {
			options, deps, _ := wizardFixture(t)
			options.ExpectedIdentity = ""
			if mode == "invalid flag" {
				options.ExpectedIdentity = "invalid/name"
			}
			deps.selectIdentity = func(_ context.Context, known []string, _ io.Reader, _ io.Writer) (int, error) {
				switch mode {
				case "cancel":
					return -1, errSelectionCancelled
				case "selector error":
					return -1, errors.New("synthetic selection failure")
				case "invalid index":
					return len(known) + 1, nil
				case "add EOF":
					return len(known), nil
				}
				t.Fatal("invalid flag opened selector")
				return -1, nil
			}
			deps.auth.Login = func(context.Context, string, string, []string) error {
				t.Fatal("identity input failure authenticated")
				return nil
			}
			deps.auth.DiscoverRoles = func(context.Context, cfg.Profile) ([]authentication.Role, error) {
				t.Fatal("identity input failure discovered roles")
				return nil, nil
			}
			deps.auth.Check = func(context.Context, string, cfg.Profile) (authentication.Identity, error) {
				t.Fatal("identity input failure checked credentials")
				return authentication.Identity{}, nil
			}
			deps.save = func(cfg.FileSnapshot, cfg.FileSnapshot, []byte, []byte) ([]string, error) {
				t.Fatal("identity input failure saved config")
				return nil, nil
			}
			awsBefore, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			prefsBefore, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			err := configure(context.Background(), options, strings.NewReader(""), io.Discard, deps)
			if (err != nil) != (mode != "cancel") {
				t.Fatalf("error=%v", err)
			}
			awsAfter, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			prefsAfter, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if !bytes.Equal(awsBefore, awsAfter) || !bytes.Equal(prefsBefore, prefsAfter) {
				t.Fatal("identity failure changed configuration")
			}
		})
	}
}

// Explicit terminal helper with temporary config and fake authentication only.
func TestIdentitySelectionPTYHelper(t *testing.T) {
	if os.Getenv("ASM_IDENTITY_PTY_TEST") != "1" {
		t.Skip("explicit synthetic terminal helper")
	}
	mode := os.Getenv("ASM_IDENTITY_PTY_MODE")
	options, deps, _ := wizardFixture(t)
	options.ExpectedIdentity = ""
	prefs := testutil.LoadPreferences(t)
	prefs.Sessions["standard"] = cfg.Session{ExpectedIdentity: "standard@example.com"}
	identity := "standard@example.com"
	if mode == "single" {
		delete(prefs.Sessions, "standard")
		identity = "admin@example.com"
	}
	if mode == "fresh" {
		prefs.Sessions = map[string]cfg.Session{}
	}
	if mode == "new" {
		identity = "new@example.com"
	}
	if mode == "flag" {
		options.ExpectedIdentity = identity
	}
	if err := testutil.WritePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	deps.selectIdentity = selectIdentity
	deps.fields = defaultPromptFields()
	check := deps.auth.Check
	discover := deps.auth.DiscoverRoles
	authCalls := 0
	deps.auth.Check = func(ctx context.Context, profile string, p cfg.Profile) (authentication.Identity, error) {
		authCalls++
		actual, err := check(ctx, profile, p)
		actual.Arn = strings.Replace(actual.Arn, "admin@example.com", identity, 1)
		return actual, err
	}
	deps.auth.DiscoverRoles = func(ctx context.Context, p cfg.Profile) ([]authentication.Role, error) {
		authCalls++
		return discover(ctx, p)
	}
	deps.auth.Login = func(context.Context, string, string, []string) error {
		t.Fatal("synthetic configure unexpectedly tried browser login")
		return nil
	}
	beforeAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	beforePrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	if err := configure(context.Background(), options, os.Stdin, os.Stdout, deps); err != nil {
		t.Fatal(err)
	}
	afterAWS, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	afterPrefs, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	if !bytes.Equal(beforeAWS, afterAWS) || !bytes.Equal(beforePrefs, afterPrefs) {
		t.Fatal("terminal helper wrote configuration")
	}
	fmt.Printf("PTY_AUTH_CALLS=%d\nPTY_IDENTITY_DONE=true\n", authCalls)
}
