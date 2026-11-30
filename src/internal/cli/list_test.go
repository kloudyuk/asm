package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func addListProfile(t *testing.T, name, role string) {
	t.Helper()
	path := os.Getenv("AWS_CONFIG_FILE")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := fmt.Fprintf(file, "\n[profile %s]\n  sso_session = admin\n  sso_account_id = 123456789012\n\tsso_role_name = %s\n  region = eu-west-1\n", name, role); err != nil {
		t.Fatal(err)
	}
}

func listRows(output string) map[string][]string {
	rows := map[string][]string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] != "PROFILE" {
			rows[fields[0]] = fields
		}
	}
	return rows
}

func TestListIsOfflineAndDoesNotRefreshOrExposeCache(t *testing.T) {
	testutil.AuthFixture(t)
	addListProfile(t, "example-test", "ReadOnly")
	data := `{"accessToken":"do-not-print-token","refreshToken":"do-not-print-refresh","expiresAt":"2000-01-01T00:00:00Z"}`
	path := testutil.WriteTokenCache(t, "admin", data)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	// Empty auth dependencies panic if plain list attempts live authentication.
	if err := listProfiles(context.Background(), &output, false, authentication.Service{}); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != data || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("offline list modified token cache")
	}
	for _, fields := range listRows(output.String()) {
		if len(fields) != 7 || fields[5] != "expired" || fields[6] != "-" {
			t.Fatalf("row=%v", fields)
		}
	}
	if strings.Contains(output.String(), "do-not-print") || strings.Contains(output.String(), "CHECK") {
		t.Fatal("offline output leaked cache values or included live check")
	}
	testutil.WriteTokenCache(t, "admin", `{"accessToken":"do-not-print-token","expiresAt":"do-not-print-expiry"}`)
	output.Reset()
	if err := listProfiles(context.Background(), &output, false, authentication.Service{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "do-not-print") || listRows(output.String())["example-prod"][5] != "unknown" {
		t.Fatal("invalid cache state leaked data or was not unknown")
	}
}

func TestListChecksEachRoleAndReportsAllFailuresWithoutLogin(t *testing.T) {
	_, valid := testutil.AuthFixture(t)
	for _, name := range []string{"example-test", "needs-login", "wrong-user", "unreachable", "bad-cache"} {
		addListProfile(t, name, "ReadOnly")
	}
	file, err := os.OpenFile(os.Getenv("AWS_CONFIG_FILE"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\n[profile static]\ncredential_process = must-not-run\n"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	testutil.WriteTokenCache(t, "admin", `{"accessToken":"do-not-print-token","expiresAt":"2000-01-01T00:00:00Z"}`)
	calls := map[string]int{}
	auth := authentication.Service{
		Login: func(context.Context, string, string, []string) error {
			t.Fatal("list --check opened a browser")
			return nil
		},
		Check: func(_ context.Context, name string, p cfg.Profile) (authentication.Identity, error) {
			calls[name]++
			if name == "static" {
				t.Fatal("checked unrelated credential provider")
			}
			switch name {
			case "needs-login":
				return authentication.Identity{}, authentication.ErrLoginRequired
			case "unreachable":
				return authentication.Identity{}, errors.New("network unavailable")
			case "bad-cache":
				return authentication.Identity{}, &time.ParseError{Layout: time.RFC3339, Value: "do-not-print-expiry"}
			case "wrong-user":
				return authentication.Identity{Account: p.AccountID, Arn: strings.Replace(strings.Replace(valid.Arn, "AdministratorAccess_", p.Role+"_", 1), "admin@example.com", "other@example.com", 1)}, nil
			}
			// Simulate SDK token refresh during a successful live check.
			testutil.WriteTokenCache(t, p.Session, `{"accessToken":"do-not-print-refreshed","expiresAt":"2099-01-01T00:00:00Z"}`)
			return authentication.Identity{Account: p.AccountID, Arn: strings.Replace(valid.Arn, "AdministratorAccess_", p.Role+"_", 1)}, nil
		},
	}
	var output, stderr bytes.Buffer
	root := newRoot(strings.NewReader(""), &output, &stderr, auth, configureDependencies{}, defaultShellDependencies(), versionInfo{})
	root.SetArgs([]string{"list", "--check"})
	if status := execute(root, false); status != 1 {
		t.Fatalf("status=%d", status)
	}
	rows := listRows(output.String())
	want := map[string]string{"example-prod": "verified", "example-test": "verified", "needs-login": "login required", "wrong-user": "wrong identity", "unreachable": "failed", "bad-cache": "failed", "static": "not checked"}
	remaining := ""
	for name, state := range want {
		fields := rows[name]
		if len(fields) < 8 || strings.Join(fields[7:], " ") != state {
			t.Fatalf("%s: row=%v", name, fields)
		}
		if name == "static" {
			if calls[name] != 0 || fields[5] != "-" || fields[6] != "-" {
				t.Fatal("non-SSO profile checked")
			}
			continue
		}
		if calls[name] != 1 || fields[5] != "valid" {
			t.Fatalf("%s: calls=%d token=%s", name, calls[name], fields[5])
		}
		if remaining == "" {
			remaining = fields[6]
		}
		if fields[6] != remaining {
			t.Fatal("shared session expiry differs between rows")
		}
	}
	if !strings.Contains(stderr.String(), "ERROR:") || !strings.Contains(stderr.String(), "network unavailable") || !strings.Contains(stderr.String(), "asm login 'wrong-user'") {
		t.Fatalf("missing failure details: %s", stderr.String())
	}
	if strings.Contains(output.String()+stderr.String(), "do-not-print") || strings.Contains(output.String()+stderr.String(), "must-not-run") {
		t.Fatal("authentication data exposed")
	}
}

func TestListCheckSuccess(t *testing.T) {
	_, valid := testutil.AuthFixture(t)
	testutil.WriteTokenCache(t, "admin", `{"accessToken":"synthetic","expiresAt":"2099-01-01T00:00:00Z"}`)
	var output bytes.Buffer
	auth := authentication.Service{Check: func(context.Context, string, cfg.Profile) (authentication.Identity, error) { return valid, nil }}
	if err := listProfiles(context.Background(), &output, true, auth); err != nil {
		t.Fatal(err)
	}
	if row := listRows(output.String())["example-prod"]; len(row) != 8 || row[7] != "verified" {
		t.Fatalf("row=%v", row)
	}
}

func TestListDoesNotExposeJSONCheckErrors(t *testing.T) {
	// JSON errors from an SDK response or cache must not be rendered verbatim.
	testutil.AuthFixture(t)
	var output bytes.Buffer
	auth := authentication.Service{Check: func(context.Context, string, cfg.Profile) (authentication.Identity, error) {
		return authentication.Identity{}, &json.UnmarshalTypeError{Value: "do-not-print-value"}
	}}
	err := listProfiles(context.Background(), &output, true, auth)
	if err == nil || strings.Contains(err.Error(), "do-not-print") || !strings.Contains(err.Error(), "could not be parsed") {
		t.Fatalf("unsafe error=%v", err)
	}
}

func TestListShowsEffectiveSharedRegionsOffline(t *testing.T) {
	testutil.AuthFixture(t)
	addListProfile(t, "example-test", "ReadOnly")
	doc, err := cfg.LoadAWSDocument()
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Set("profile example-test", "sso_account_id", "999999999999"); err != nil {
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
	prefs.Accounts = map[string]cfg.AccountPreferences{"123456789012": {Regions: []string{" us-east-1 ", "us-east-1"}}}
	if err := testutil.WritePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := listProfiles(context.Background(), &output, false, authentication.Service{}); err != nil {
		t.Fatal(err)
	}
	rows := listRows(output.String())
	if rows["example-prod"][4] != "us-east-1" || rows["example-test"][4] != "ap-southeast-1,eu-west-1" || !strings.Contains(output.String(), "REGIONS") {
		t.Fatalf("output=%s", output.String())
	}
	prefs.Regions = nil
	prefs.Accounts = nil
	if err := testutil.WritePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := listProfiles(context.Background(), &output, false, authentication.Service{}); err != nil {
		t.Fatal(err)
	}
	if listRows(output.String())["example-prod"][4] != "us-west-2" {
		t.Fatal("profile workload fallback was not displayed")
	}
	if err := doc.Set("profile example-prod", "region", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("AWS_CONFIG_FILE"), doc.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := listProfiles(context.Background(), &output, false, authentication.Service{}); err != nil {
		t.Fatal(err)
	}
	if listRows(output.String())["example-prod"][4] != "-" {
		t.Fatal("SSO region was used as a workload region")
	}
}
