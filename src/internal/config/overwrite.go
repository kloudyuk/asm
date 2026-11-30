package config

import (
	"fmt"
	"os"
	"strings"
)

// sharedCredentialsDocument reads metadata without resolving providers.
func sharedCredentialsDocument() (*AWSDocument, error) {
	path, err := sharedCredentialsPath()
	if err != nil {
		return nil, err
	}
	awsPath, err := AWSConfigPath()
	if err != nil {
		return nil, err
	}
	awsInfo, awsErr := os.Stat(awsPath)
	credentialsInfo, credentialsErr := os.Stat(path)
	if awsErr == nil && credentialsErr == nil && os.SameFile(awsInfo, credentialsInfo) {
		return nil, fmt.Errorf("AWS config and shared credentials must use different files before editing profiles")
	}
	state, err := Snapshot(path)
	if err != nil {
		return nil, err
	}
	doc, err := ParseAWSConfig(state.Data)
	if err != nil {
		return nil, fmt.Errorf("inspect shared credential profile names: %w", err)
	}
	return doc, nil
}

// SharedCredentialsConflict refuses profiles also present in the credentials file.
func SharedCredentialsConflict(name string) error {
	doc, err := sharedCredentialsDocument()
	if err != nil {
		return err
	}
	return sharedCredentialsConflict(doc, name)
}

func sharedCredentialsConflict(doc *AWSDocument, name string) error {
	if doc.section(name) != nil {
		return fmt.Errorf("profile %q also exists in the shared credentials file; resolve that entry first (asm does not modify credentials files)", name)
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
