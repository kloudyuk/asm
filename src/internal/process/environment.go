package process

import (
	"os"
	"slices"
	"strings"
)

// SessionEnvironment selects a profile and removes ambient credential overrides.
func SessionEnvironment(profile string) []string {
	var environment []string
	overrides := AWSOverrideVariables()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if slices.Contains(overrides, key) {
			continue
		}
		environment = append(environment, entry)
	}
	if profile != "" {
		environment = append(environment, "AWS_PROFILE="+profile)
	}
	return environment
}

// WithEnvironment returns a copy with exactly one value for the given key.
func WithEnvironment(environment []string, key, value string) []string {
	result := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		if !strings.HasPrefix(entry, key+"=") {
			result = append(result, entry)
		}
	}
	return append(result, key+"="+value)
}

// AWSOverrideVariables lists ambient settings that can override a selected profile.
// Return a fresh slice so callers cannot change the isolation policy.
func AWSOverrideVariables() []string {
	return []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"}
}
