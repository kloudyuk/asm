package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadAWSProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(home, "credentials"))
	path := filepath.Join(home, "config")
	content := `[sso-session standard]
sso_start_url = https://example.awsapps.com/start
[sso-session admin]
sso_start_url = https://example.awsapps.com/start
[profile example-prod]
sso_session = admin
sso_account_id = 123456789012
`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", path)
	profile, err := ReadProfile("example-prod")
	if err != nil {
		t.Fatal(err)
	}
	if profile.Session != "admin" || profile.AccountID != "123456789012" {
		t.Fatalf("profile = %+v", profile)
	}
	if _, err := ReadProfile("missing"); err == nil {
		t.Fatal("missing profile accepted")
	}
}

func TestProfileMetadataErrorsRedactConfigurationValues(t *testing.T) {
	for _, source := range []string{"config", "credentials"} {
		t.Run(source, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "config")
			credentialsPath := filepath.Join(dir, "credentials")
			t.Setenv("AWS_CONFIG_FILE", configPath)
			t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsPath)
			const marker = "synthetic-private-setting"
			const invalid = "max_attempts = " + marker + "\n"
			configData := []byte("[profile example]\nregion = eu-west-1\n")
			if source == "config" {
				configData = append(configData, invalid...)
			} else if err := os.WriteFile(credentialsPath, []byte("[example]\n"+invalid), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(configPath, configData, 0600); err != nil {
				t.Fatal(err)
			}
			_, readErr := ReadProfile("example")
			validateErr := ValidateCandidate(filepath.Join(dir, "staged"), configData, []string{"example"})
			for operation, err := range map[string]error{"read": readErr, "validate": validateErr} {
				if err == nil || strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), `profile "example"`) {
					t.Errorf("%s did not report a safe profile error", operation)
				}
			}
		})
	}
}
