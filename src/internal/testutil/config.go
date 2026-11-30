package testutil

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	cfg "asm/internal/config"
)

func AuthFixture(t *testing.T) (cfg.Profile, struct{ Account, Arn string }) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	awsPath := filepath.Join(home, "aws-config")
	content := `[sso-session admin]
sso_start_url = https://example.awsapps.com/start
sso_region = eu-west-1
[profile example-prod]
sso_session = admin
sso_account_id = 123456789012
sso_role_name = AdministratorAccess
region = eu-west-1
`
	if err := os.WriteFile(awsPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", awsPath)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(home, "credentials"))
	pins := filepath.Join(home, "pins.yaml")
	if err := os.WriteFile(pins, []byte("sessions:\n  admin:\n    expected_identity: admin@example.com\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASM_CONFIG_FILE", pins)
	p, err := cfg.ReadProfile("example-prod")
	if err != nil {
		t.Fatal(err)
	}
	identity := struct{ Account, Arn string }{Account: p.AccountID, Arn: "arn:aws:sts::123456789012:assumed-role/AWSReservedSSO_AdministratorAccess_0123456789abcdef/admin@example.com"}
	return p, identity
}

func WritePreferences(prefs cfg.Preferences) error {
	data, err := yaml.Marshal(prefs)
	if err != nil {
		return err
	}
	return os.WriteFile(os.Getenv("ASM_CONFIG_FILE"), data, 0600)
}

func LoadPreferences(t *testing.T) cfg.Preferences {
	t.Helper()
	data, err := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := cfg.LoadPreferences(data)
	if err != nil {
		t.Fatal(err)
	}
	return prefs
}
