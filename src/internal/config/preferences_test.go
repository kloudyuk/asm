package config

import (
	"os"
	"testing"
)

func TestIdentityConfigRejectsUnknownKeysAndMultipleDocuments(t *testing.T) {
	t.Setenv("ASM_CONFIG_FILE", t.TempDir()+"/prefs.yaml")
	for _, content := range []string{
		"sessions:\n  admin:\n    expected_identity: admin@example.com\n    skipped: []\n",
		"sessions:\n  admin:\n    expected_identitty: admin@example.com\n",
		"sessions:\n  admin:\n    expected_identity: admin@example.com\n---\nsessions: {}\n",
	} {
		if err := os.WriteFile(os.Getenv("ASM_CONFIG_FILE"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ExpectedIdentity("admin"); err == nil {
			t.Fatal("ambiguous configuration accepted")
		}
	}
}
