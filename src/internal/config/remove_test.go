package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveProfilePreservesOtherBlocksExactly(t *testing.T) {
	preamble := "# keep preamble\r\n"
	before := "[sso-session shared]\r\nsso_region = eu-west-1\r\n\r\n"
	target := "[profile remove-me] # remove header comment\r\ncredential_process = /must-not-run\r\n# remove this comment too\r\nregion = eu-west-1\r\n\r\n"
	after := "[default]\r\nregion = eu-west-1\r\n\r\n[profile keep]\r\nregion = us-west-2\r\n"
	for _, original := range []string{preamble + before + target + after, preamble + target + before + after, preamble + before + after + target} {
		doc, err := ParseAWSConfig([]byte(original))
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.RemoveProfile("remove-me"); err != nil {
			t.Fatal(err)
		}
		if string(doc.Bytes()) != preamble+before+after {
			t.Fatal("removal changed an unrelated byte")
		}
	}
}

func TestRemoveProfileRefusesDependenciesAndReservedNames(t *testing.T) {
	for _, test := range []struct{ name, extra, missing string }{
		{"default", "", "default"},
		{"missing", "", "does not exist"},
		{"target", "[profile dependent]\nSOURCE_PROFILE : \"target\" # comment\n", "dependent"},
		{"target", "[default]\nsource_profile = target\n", "default"},
	} {
		original := []byte("[profile target]\nregion = eu-west-1\n" + test.extra)
		doc, err := ParseAWSConfig(original)
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.RemoveProfile(test.name); err == nil || !strings.Contains(err.Error(), test.missing) {
			t.Fatalf("unexpected error: %v", err)
		}
		if !bytes.Equal(doc.Bytes(), original) {
			t.Fatal("refused removal mutated the staged document")
		}
	}
	doc, _ := ParseAWSConfig([]byte("[profile target]\nregion = eu-west-1\n[profile unrelated]\ns3 =\n  source_profile = target\n"))
	if err := doc.RemoveProfile("target"); err != nil {
		t.Fatal("nested service property was treated as a profile dependency")
	}
}

func TestCheckSharedCredentialsRemovalChecksCollisionsAndDependencies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", path)
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
	for _, test := range []struct {
		data    string
		blocked bool
	}{
		{"[target]\naws_secret_access_key = synthetic-private-value\n", true},
		{"[dependent]\nsource_profile = target\n", true},
		{"[unrelated]\nsource_profile = other\n", false},
	} {
		if err := os.WriteFile(path, []byte(test.data), 0600); err != nil {
			t.Fatal(err)
		}
		err := CheckSharedCredentialsRemoval("target")
		if (err != nil) != test.blocked || (err != nil && strings.Contains(err.Error(), "synthetic-private-value")) {
			t.Fatalf("unexpected credentials check: %v", err)
		}
		after, _ := os.ReadFile(path)
		if string(after) != test.data {
			t.Fatal("credentials were modified")
		}
	}
}

func TestProfileEditsRefuseAConfigThatAliasesCredentials(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config")
	if err := os.WriteFile(configPath, []byte("[profile target]\nregion = eu-west-1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", configPath)
	alias := filepath.Join(home, "credentials")
	if err := os.Link(configPath, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{configPath, alias} {
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", path)
		if err := CheckSharedCredentialsRemoval("target"); err == nil {
			t.Fatal("removal accepted an alias of the shared credentials file")
		}
		if err := SharedCredentialsConflict("target"); err == nil {
			t.Fatal("configure accepted an alias of the shared credentials file")
		}
	}
}
