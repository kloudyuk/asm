package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Keep original bytes for sections we do not own; edit only individual keys.
type configSection struct {
	name, header string
	lines        []string
}

// AWSDocument preserves AWS configuration bytes outside explicitly edited sections.
type AWSDocument struct {
	preamble string
	sections []configSection
	newline  string
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@+-]*$`)

// AWSConfigPath resolves AWS_CONFIG_FILE or ~/.aws/config.
func AWSConfigPath() (string, error) {
	if path := os.Getenv("AWS_CONFIG_FILE"); path != "" {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".aws", "config"), nil
}

// ParseAWSConfig preserves section content and rejects ambiguous section headers.
func ParseAWSConfig(data []byte) (*AWSDocument, error) {
	doc := &AWSDocument{newline: "\n"}
	if strings.Contains(string(data), "\r\n") {
		doc.newline = "\r\n"
	}
	seen := map[string]bool{}
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if line == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			match := regexp.MustCompile(`^\[([^\]\r\n]+)\]\s*(?:[#;].*)?$`).FindStringSubmatch(trimmed)
			if match == nil {
				return nil, fmt.Errorf("invalid AWS configuration section header")
			}
			name := strings.TrimSpace(match[1])
			if i := strings.IndexAny(name, " \t"); i >= 0 {
				name = name[:i] + " " + strings.TrimSpace(name[i:])
			}
			if seen[name] {
				return nil, fmt.Errorf("duplicate AWS config section %q; resolve before configuring", name)
			}
			seen[name] = true
			doc.sections = append(doc.sections, configSection{name: name, header: line})
			continue
		}
		if len(doc.sections) == 0 {
			doc.preamble += line
		} else {
			last := len(doc.sections) - 1
			doc.sections[last].lines = append(doc.sections[last].lines, line)
		}
	}
	return doc, nil
}

func (doc *AWSDocument) section(name string) *configSection {
	for i := range doc.sections {
		if doc.sections[i].name == name {
			return &doc.sections[i]
		}
	}
	return nil
}

func propertyCommentIndex(line string) int {
	index := len(line)
	for _, marker := range []string{" #", " ;", "\t#", "\t;"} {
		if i := strings.Index(line, marker); i >= 0 && i < index {
			index = i
		}
	}
	return index
}

func configPair(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return "", "", false
	}
	trimmed = trimmed[:propertyCommentIndex(trimmed)]
	separator := "="
	equals := strings.Index(trimmed, "=")
	colon := strings.Index(trimmed, ":")
	if equals < 0 || (colon >= 0 && colon < equals) {
		separator = ":"
	}
	key, value, ok := strings.Cut(trimmed, separator)
	value = strings.TrimSpace(value)
	if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
		value = value[1 : len(value)-1]
	}
	return strings.ToLower(strings.TrimSpace(key)), value, ok
}

func (s *configSection) property(key string) (index int, value string, err error) {
	index = -1
	nested := false
	for i, line := range s.lines {
		k, v, ok := configPair(line)
		if !ok {
			continue
		}
		// The SDK promotes indented properties to top-level keys unless an
		// empty parent property introduces a nested block (such as s3 =).
		if nested && (line[0] == ' ' || line[0] == '\t') {
			continue
		}
		nested = v == ""
		if k != key {
			continue
		}
		if index >= 0 {
			return -1, "", fmt.Errorf("duplicate %s in AWS config section %q", key, s.name)
		}
		index, value = i, v
	}
	return index, value, nil
}

// Value reads a property and rejects duplicate keys.
func (doc *AWSDocument) Value(section, key string) (string, error) {
	s := doc.section(section)
	if s == nil {
		return "", nil
	}
	_, value, err := s.property(key)
	return value, err
}

// Set updates one property while preserving unrelated lines and comments.
func (doc *AWSDocument) Set(section, key, value string) error {
	if strings.ContainsAny(section+key+value, "\n\r") {
		return fmt.Errorf("multiline AWS config values are not supported")
	}
	s := doc.section(section)
	if s == nil {
		doc.ensureFinalNewline()
		doc.sections = append(doc.sections, configSection{name: section, header: "[" + section + "]" + doc.newline})
		s = &doc.sections[len(doc.sections)-1]
	}
	i, old, err := s.property(key)
	if err != nil {
		return err
	}
	if i >= 0 {
		if old != value {
			raw := strings.TrimRight(s.lines[i], "\r\n")
			property := strings.TrimLeft(raw, " \t")
			indent := raw[:len(raw)-len(property)]
			suffix := property[propertyCommentIndex(property):]
			s.lines[i] = indent + key + " = " + value + suffix + doc.newline
		}
		return nil
	}
	if len(s.lines) > 0 && !strings.HasSuffix(s.lines[len(s.lines)-1], "\n") {
		s.lines[len(s.lines)-1] += doc.newline
	}
	if !strings.HasSuffix(s.header, "\n") {
		s.header += doc.newline
	}
	s.lines = append(s.lines, key+" = "+value+doc.newline)
	return nil
}

func (doc *AWSDocument) ensureFinalNewline() {
	if len(doc.sections) == 0 {
		if doc.preamble != "" && !strings.HasSuffix(doc.preamble, "\n") {
			doc.preamble += doc.newline
		}
		return
	}
	s := &doc.sections[len(doc.sections)-1]
	if len(s.lines) == 0 {
		if !strings.HasSuffix(s.header, "\n") {
			s.header += doc.newline
		}
	} else if !strings.HasSuffix(s.lines[len(s.lines)-1], "\n") {
		s.lines[len(s.lines)-1] += doc.newline
	}
}

// Add missing separators without changing existing content or blank lines.
func (doc *AWSDocument) SeparateSections() {
	for i := 0; i+1 < len(doc.sections); i++ {
		section := &doc.sections[i]
		last := &section.header
		if len(section.lines) > 0 {
			last = &section.lines[len(section.lines)-1]
		}
		if !strings.HasSuffix(*last, "\n") {
			*last += doc.newline
		}
		if strings.TrimSpace(*last) != "" {
			section.lines = append(section.lines, doc.newline)
		}
	}
}

// Bytes returns the current document without adding formatting.
func (doc *AWSDocument) Bytes() []byte {
	var out strings.Builder
	out.WriteString(doc.preamble)
	for _, s := range doc.sections {
		out.WriteString(s.header)
		for _, line := range s.lines {
			out.WriteString(line)
		}
	}
	return []byte(out.String())
}

func profileName(section string) (string, bool) {
	if section == "default" {
		return "default", true
	}
	name, ok := strings.CutPrefix(section, "profile ")
	return name, ok && name != ""
}

// ProfileNames returns sorted profile names, including default.
func (doc *AWSDocument) ProfileNames() []string {
	names := doc.Profiles()
	sort.Strings(names)
	return names
}

// Bindings finds profiles bound to a session and account/role pair.
func (doc *AWSDocument) Bindings(session string, key RoleBinding) ([]string, error) {
	var names []string
	for _, s := range doc.sections {
		name, ok := profileName(s.name)
		if !ok {
			continue
		}
		values := make([]string, 3)
		for i, k := range []string{"sso_session", "sso_account_id", "sso_role_name"} {
			v, err := doc.Value(s.name, k)
			if err != nil {
				return nil, err
			}
			values[i] = v
		}
		if values[0] == session && values[1] == key.AccountID && values[2] == key.Role {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// HasProfile reports whether the named profile exists.
func (doc *AWSDocument) HasProfile(name string) bool {
	section := "profile " + name
	if name == "default" {
		section = "default"
	}
	return doc.section(section) != nil
}

// Parse the staged file with AWS's SDK before offering to commit it. This does
// not fetch credentials or execute credential_process commands.
func ValidateCandidate(path string, data []byte, names []string) error {
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	for _, name := range names {
		_, err := loadSharedProfile(context.Background(), name, path)
		if err != nil {
			return fmt.Errorf("validate staged AWS profile %q: %w", name, err)
		}
	}
	return nil
}

// GeneratedProfile creates a complete named SSO profile block.
func GeneratedProfile(name, session string, role RoleBinding, region, newline string) ([]byte, error) {
	doc := &AWSDocument{newline: newline}
	for _, pair := range [][2]string{{"sso_session", session}, {"sso_account_id", role.AccountID}, {"sso_role_name", role.Role}, {"region", region}} {
		if err := doc.Set("profile "+name, pair[0], pair[1]); err != nil {
			return nil, err
		}
	}
	return doc.Bytes(), nil
}

// Replace exactly the selected section, including its header, comments and all
// old keys. Do not carry any old credential-provider or profile settings forward.
func (doc *AWSDocument) ReplaceProfile(name string, block []byte) error {
	replacement, err := ParseAWSConfig(block)
	if err != nil {
		return err
	}
	if len(replacement.sections) != 1 || replacement.sections[0].name != "profile "+name {
		return fmt.Errorf("invalid generated profile block")
	}
	for i := range doc.sections {
		if doc.sections[i].name == "profile "+name {
			doc.sections[i] = replacement.sections[0]
			return nil
		}
	}
	doc.ensureFinalNewline()
	doc.sections = append(doc.sections, replacement.sections[0])
	return nil
}

// NewAWSDocument creates an empty document using LF line endings.
func NewAWSDocument() *AWSDocument { return &AWSDocument{newline: "\n"} }

// Newline returns the document line-ending convention.
func (doc *AWSDocument) Newline() string { return doc.newline }

// SectionBytes returns a copy of a complete section, or nil if absent.
func (doc *AWSDocument) SectionBytes(name string) []byte {
	if s := doc.section(name); s != nil {
		return []byte(s.header + strings.Join(s.lines, ""))
	}
	return nil
}

// ValidName reports whether a name can safely identify a named AWS profile or session.
func ValidName(name string) bool { return safeName.MatchString(name) }

// Profiles returns profile names in configuration order, including default.
func (doc *AWSDocument) Profiles() []string {
	var names []string
	for _, section := range doc.sections {
		if name, ok := profileName(section.name); ok {
			names = append(names, name)
		}
	}
	return names
}

// LoadAWSDocument reads the configured AWS file; a missing file is an empty document.
func LoadAWSDocument() (*AWSDocument, error) {
	path, err := AWSConfigPath()
	if err != nil {
		return nil, err
	}
	state, err := Snapshot(path)
	if err != nil {
		return nil, err
	}
	return ParseAWSConfig(state.Data)
}
