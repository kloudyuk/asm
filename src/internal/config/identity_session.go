package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// KnownIdentities returns unique, lowercase identities in sorted order.
func KnownIdentities(prefs Preferences) []string {
	seen := map[string]bool{}
	for _, value := range prefs.Sessions {
		if ValidIdentity(value.ExpectedIdentity) {
			seen[strings.ToLower(value.ExpectedIdentity)] = true
		}
	}
	result := []string{}
	for name := range seen {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

// NormalizePortal canonicalizes portal spelling for session matching.
func NormalizePortal(value string) string {
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	parsed.RawFragment = ""
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return parsed.String()
}

// SameSessionPortal compares the named session with a portal and SSO region.
func SameSessionPortal(doc *AWSDocument, session, startURL, region string) (bool, error) {
	actualURL, err := doc.Value("sso-session "+session, "sso_start_url")
	if err != nil {
		return false, err
	}
	actualRegion, err := doc.Value("sso-session "+session, "sso_region")
	if err != nil {
		return false, err
	}
	return actualURL != "" && NormalizePortal(actualURL) == NormalizePortal(startURL) && actualRegion == region, nil
}

// Portal binds an Identity Center start URL to its hosting region.
type Portal struct{ StartURL, SSORegion string }

// KnownPortals returns valid, unique portal/region pairs from both configurations.
func KnownPortals(doc *AWSDocument, prefs Preferences) ([]Portal, error) {
	seen := map[Portal]bool{}
	add := func(start, region string) {
		if ValidStartURL(start) && ValidRegion(region) {
			seen[Portal{NormalizePortal(start), region}] = true
		}
	}
	for _, section := range doc.sections {
		if !strings.HasPrefix(section.name, "sso-session ") {
			continue
		}
		start, err := doc.Value(section.name, "sso_start_url")
		if err != nil {
			return nil, err
		}
		region, err := doc.Value(section.name, "sso_region")
		if err != nil {
			return nil, err
		}
		add(start, region)
	}
	for _, session := range prefs.Sessions {
		add(session.StartURL, session.SSORegion)
	}
	result := []Portal{}
	for portal := range seen {
		result = append(result, portal)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].StartURL == result[j].StartURL {
			return result[i].SSORegion < result[j].SSORegion
		}
		return result[i].StartURL < result[j].StartURL
	})
	return result, nil
}

// KnownWorkloadRegions inventories configured workload regions, excluding SSO regions.
func KnownWorkloadRegions(doc *AWSDocument, prefs Preferences) ([]string, error) {
	seen := map[string]bool{}
	add := func(regions []string) {
		for _, region := range regions {
			region = strings.TrimSpace(region)
			if ValidRegion(region) {
				seen[region] = true
			}
		}
	}
	add(prefs.Regions)
	for _, account := range prefs.Accounts {
		add(account.Regions)
	}
	for _, name := range doc.ProfileNames() {
		section := "profile " + name
		if name == "default" {
			section = "default"
		}
		region, err := doc.Value(section, "region")
		if err != nil {
			return nil, err
		}
		add([]string{region})
	}
	result := []string{}
	for region := range seen {
		result = append(result, region)
	}
	sort.Strings(result)
	return result, nil
}

// IdentitySession reuses an identity session or derives a stable name scoped to its portal.
func IdentitySession(doc *AWSDocument, prefs Preferences, identity, startURL, region string) (string, []string, error) {
	available := func(name string) (bool, error) {
		pin := prefs.Sessions[name].ExpectedIdentity
		if pin != "" && !strings.EqualFold(pin, identity) {
			return false, nil
		}
		if doc.section("sso-session "+name) == nil {
			saved := prefs.Sessions[name]
			if saved.StartURL != "" {
				return NormalizePortal(saved.StartURL) == NormalizePortal(startURL) && saved.SSORegion == region, nil
			}
			return true, nil
		}
		return SameSessionPortal(doc, name, startURL, region)
	}
	// Normalize new names, but retain existing spelling so references, cached
	// tokens continue to use the same session.
	identity = strings.ToLower(identity)
	candidates := map[string]bool{}
	for session := range prefs.Sessions {
		candidates[session] = true
	}
	for _, section := range doc.sections {
		if session, ok := strings.CutPrefix(section.name, "sso-session "); ok {
			candidates[session] = true
		}
	}
	existing := []string{}
	for session := range candidates {
		if strings.EqualFold(session, identity) ||
			(strings.EqualFold(prefs.Sessions[session].ExpectedIdentity, identity) &&
				strings.HasPrefix(strings.ToLower(session), identity+"-")) {
			existing = append(existing, session)
		}
	}
	sort.Strings(existing)
	// Prefer the canonical name if multiple mappings already exist.
	sort.SliceStable(existing, func(i, j int) bool {
		return existing[i] == identity && existing[j] != identity
	})
	name := identity
	for _, session := range existing {
		ok, err := available(session)
		if err != nil {
			return "", nil, err
		}
		if ok {
			name = session
			break
		}
	}
	ok, err := available(name)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		hash := sha256.Sum256([]byte(NormalizePortal(startURL) + "\x00" + region + "\x00" + identity))
		name = identity + "-" + hex.EncodeToString(hash[:])[:12]
		ok, err = available(name)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return "", nil, fmt.Errorf("derived identity session %q is occupied by a different mapping", name)
		}
	}
	aliases := []string{}
	for session, pin := range prefs.Sessions {
		if session == name || !strings.EqualFold(pin.ExpectedIdentity, identity) {
			continue
		}
		matches, err := SameSessionPortal(doc, session, startURL, region)
		if err != nil {
			return "", nil, err
		}
		if matches {
			aliases = append(aliases, session)
		}
	}
	sort.Strings(aliases)
	return name, aliases, nil
}
