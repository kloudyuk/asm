package config

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// RoleBinding identifies an account and permission-set role.
type RoleBinding struct {
	AccountID string
	Role      string
}

// Session pins the expected identity and portal for a named SSO session.
type Session struct {
	ExpectedIdentity string `yaml:"expected_identity"`
	StartURL         string `yaml:"start_url,omitempty"`
	SSORegion        string `yaml:"sso_region,omitempty"`
}

// Preferences holds asm settings stored separately from AWS configuration.
type Preferences struct {
	Sessions map[string]Session            `yaml:"sessions"`
	Regions  []string                      `yaml:"regions,omitempty"`
	Accounts map[string]AccountPreferences `yaml:"accounts,omitempty"`
}

// Directory returns the platform-specific directory used for asm locks.
func Directory() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "asm"), nil
}

// PreferencesPath resolves ASM_CONFIG_FILE or ~/.asm.yaml.
func PreferencesPath() (string, error) {
	if path := os.Getenv("ASM_CONFIG_FILE"); path != "" {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".asm.yaml"), nil
}

// LoadPreferences strictly decodes one YAML document and validates saved settings.
func LoadPreferences(data []byte) (Preferences, error) {
	config := Preferences{Sessions: make(map[string]Session)}
	if len(bytes.TrimSpace(data)) == 0 {
		return config, nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil {
		return config, fmt.Errorf("parse asm configuration: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return config, fmt.Errorf("asm configuration must contain exactly one YAML document")
	}
	if config.Sessions == nil {
		config.Sessions = make(map[string]Session)
	}
	if err := validateRegions(config); err != nil {
		return config, err
	}
	return config, nil
}

// ValidIdentity rejects empty identities and unsafe role-session delimiters.
func ValidIdentity(expected string) bool {
	return expected != "" && strings.TrimSpace(expected) == expected && !strings.ContainsAny(expected, "/\\\n\r")
}

// ExpectedIdentity loads the required identity pin for a named SSO session.
func ExpectedIdentity(session string) (string, error) {
	path, err := PreferencesPath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read identity configuration %s: %w", path, err)
	}
	config, err := LoadPreferences(data)
	if err != nil {
		return "", err
	}
	expected := config.Sessions[session].ExpectedIdentity
	if !ValidIdentity(expected) {
		return "", fmt.Errorf("configure sessions.%s.expected_identity in %s", session, path)
	}
	return expected, nil
}

// ReadPreferences reads asm settings without changing any files.
func ReadPreferences() (Preferences, error) {
	path, err := PreferencesPath()
	if err != nil {
		return Preferences{}, err
	}
	file, err := Snapshot(path)
	if err != nil {
		return Preferences{}, err
	}
	return LoadPreferences(file.Data)
}
