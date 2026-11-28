package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedCredentialSourceProfilesDoNotBlockMetadataOrConfigure(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(map[bool]string{false: "default path", true: "override path"}[custom], func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, "config"))
			credentials := filepath.Join(home, ".aws", "credentials")
			t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "")
			if custom {
				credentials = filepath.Join(home, "custom-credentials")
				t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentials)
			}
			if err := os.MkdirAll(filepath.Dir(credentials), 0700); err != nil {
				t.Fatal(err)
			}
			creds := []byte("[base]\naws_access_key_id = synthetic-key\naws_secret_access_key = synthetic-secret\n")
			if err := os.WriteFile(credentials, creds, 0600); err != nil {
				t.Fatal(err)
			}
			data := []byte(`[profile existing-role]
role_arn = arn:aws:iam::123456789012:role/Existing
source_profile = base
region = eu-west-1
[profile process-profile]
credential_process = /must-not-execute-during-metadata-read
region = eu-west-1
[sso-session user]
sso_start_url = https://example.awsapps.com/start
sso_region = eu-west-1
[profile new-sso]
sso_session = user
sso_account_id = 123456789012
sso_role_name = ReadOnly
region = eu-west-1
`)
			if err := os.WriteFile(os.Getenv("AWS_CONFIG_FILE"), data, 0600); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"existing-role", "process-profile", "new-sso"} {
				if _, err := ReadProfile(name); err != nil {
					t.Fatalf("metadata %s: %v", name, err)
				}
			}
			if err := ValidateCandidate(filepath.Join(home, "staged"), data, []string{"existing-role", "process-profile", "new-sso"}); err != nil {
				t.Fatal(err)
			}
			if err := SharedCredentialsConflict("base"); err == nil {
				t.Fatal("credentials conflict was allowed")
			}
			after, err := os.ReadFile(credentials)
			if err != nil || !bytes.Equal(after, creds) {
				t.Fatal("shared credentials were modified")
			}
		})
	}
}
