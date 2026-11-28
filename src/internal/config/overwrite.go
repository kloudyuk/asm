package config

import (
	"fmt"
	"strings"
)

// SharedCredentialsConflict refuses profiles also present in the shared credentials file.
func SharedCredentialsConflict(name string) error {
	path, err := sharedCredentialsPath()
	if err != nil {
		return err
	}
	state, err := Snapshot(path)
	if err != nil {
		return err
	}
	doc, err := ParseAWSConfig(state.Data)
	if err != nil {
		return fmt.Errorf("inspect shared credential profile names: %w", err)
	}
	if doc.section(name) != nil {
		return fmt.Errorf("profile %q also exists in the shared credentials file; resolve that entry before overwriting its SSO configuration (asm does not modify credentials files)", name)
	}
	return nil
}

// ProfileSummary describes only the existing SSO binding and region.
func ProfileSummary(doc *AWSDocument, name string) (string, error) {
	parts := []string{}
	for _, field := range []struct{ key, label string }{{"sso_session", "session"}, {"sso_account_id", "account"}, {"sso_role_name", "role"}, {"region", "region"}} {
		value, err := doc.Value("profile "+name, field.key)
		if err != nil {
			return "", err
		}
		if value == "" {
			value = "not set"
		}
		parts = append(parts, fmt.Sprintf("%s %q", field.label, value))
	}
	return strings.Join(parts, ", "), nil
}
