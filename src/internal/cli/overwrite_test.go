package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
)

func overwriteFixture(t *testing.T) (configureOptions, configureDependencies, authentication.Role) {
	t.Helper()
	options, deps, role := wizardFixture(t)
	path := os.Getenv("AWS_CONFIG_FILE")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte(`
# preserve this profile's output and storage settings
[sso-session previous-user]
sso_start_url = https://old.awsapps.com/start
sso_region = eu-west-2
[profile example-dev]
sso_session = previous-user
sso_account_id = 111111111111
sso_role_name = Legacy
region = ap-southeast-1
output = yaml
credential_process = private-auth-command
sso_start_url = https://old.awsapps.com/start
sso_region = eu-west-2
s3 =
  addressing_style = path
`)...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return options, deps, role
}

func TestOverwriteReplacesEntireBlockWithOneFinalConfirmation(t *testing.T) {
	options, deps, role := overwriteFixture(t)
	var output bytes.Buffer
	if err := configure(context.Background(), options, strings.NewReader(wizardInput("example-dev\nyes\n")), &output, deps); err != nil {
		t.Fatal(err)
	}
	doc, _ := cfg.LoadAWSDocument()
	section := doc.SectionBytes("profile example-dev")
	want, err := cfg.GeneratedProfile("example-dev", "admin@example.com", role.Binding(), "eu-west-1", doc.Newline())
	if err != nil {
		t.Fatal(err)
	}
	got := string(section)
	if strings.TrimRight(got, "\r\n") != strings.TrimRight(string(want), "\r\n") {
		t.Fatalf("replacement does not match generated block: %q", got)
	}
	for _, old := range []string{"private-auth-command", "output = yaml", "addressing_style", "ap-southeast-1"} {
		if strings.Contains(got, old) {
			t.Fatal("old profile settings retained")
		}
	}
	if !strings.Contains(output.String(), "Overwrite ENTIRE profile") || strings.Contains(output.String(), "Overwrite this profile?") || strings.Count(output.String(), "Save AWS configuration") != 1 {
		t.Fatal("expected one explicit final confirmation")
	}
	if strings.Contains(output.String(), "private-auth-command") {
		t.Fatal("existing authentication data printed")
	}
}

func TestOverwriteCancelPreservesCompleteOriginal(t *testing.T) {
	options, deps, _ := overwriteFixture(t)
	awsBefore, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	prefsBefore, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	if err := configure(context.Background(), options, strings.NewReader(wizardInput("example-dev\nno\n")), &bytes.Buffer{}, deps); err != nil {
		t.Fatal(err)
	}
	awsAfter, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	prefsAfter, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	if !bytes.Equal(awsBefore, awsAfter) || !bytes.Equal(prefsBefore, prefsAfter) {
		t.Fatal("cancel saved replacement")
	}
}

func TestOverwriteRefusesSharedCredentialProfile(t *testing.T) {
	options, deps, _ := overwriteFixture(t)
	path := os.Getenv("AWS_SHARED_CREDENTIALS_FILE")
	before := []byte("[example-dev]\naws_access_key_id = synthetic-key\naws_secret_access_key = synthetic-secret\n")
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	err := configure(context.Background(), options, strings.NewReader(wizardInput("example-dev\n")), &bytes.Buffer{}, deps)
	if err == nil || !strings.Contains(err.Error(), "shared credentials file") {
		t.Fatalf("err=%v", err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("credential file changed")
	}
}
