package cli

import (
	"strings"
	"testing"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
)

func TestIdentitySessionUsesUsernameAndScopesPortalCollisions(t *testing.T) {
	doc, err := cfg.ParseAWSConfig([]byte("[sso-session admin@example.com]\nsso_start_url = https://first.awsapps.com/start\nsso_region = eu-west-1\n"))
	if err != nil {
		t.Fatal(err)
	}
	prefs := cfg.Preferences{Sessions: map[string]cfg.Session{"admin@example.com": {ExpectedIdentity: "admin@example.com"}}}
	first, _, err := cfg.IdentitySession(doc, prefs, "admin@example.com", "https://FIRST.awsapps.com/start/#/", "eu-west-1")
	if err != nil || first != "admin@example.com" {
		t.Fatalf("name=%q err=%v", first, err)
	}
	second, _, err := cfg.IdentitySession(doc, prefs, "admin@example.com", "https://second.awsapps.com/start", "eu-west-1")
	if err != nil || second == first || !strings.HasPrefix(second, first+"-") {
		t.Fatalf("name=%q err=%v", second, err)
	}
	again, _, err := cfg.IdentitySession(doc, prefs, "admin@example.com", "https://second.awsapps.com/start/", "eu-west-1")
	if err != nil || again != second {
		t.Fatal("unstable derived session name")
	}
	if err := doc.Set("sso-session "+second, "sso_start_url", "https://second.awsapps.com/start"); err != nil {
		t.Fatal(err)
	}
	if err := doc.Set("sso-session "+second, "sso_region", "eu-west-1"); err != nil {
		t.Fatal(err)
	}
	reused, _, err := cfg.IdentitySession(doc, prefs, "admin@example.com", "https://second.awsapps.com/start", "eu-west-1")
	if err != nil || reused != second {
		t.Fatal("existing portal-specific session not reused")
	}
	old, _ := doc.Value("sso-session "+first, "sso_start_url")
	if old != "https://first.awsapps.com/start" {
		t.Fatal("existing portal changed")
	}
}

func TestPreseededIdentityAndPortalScopedOrphanPreferences(t *testing.T) {
	doc, _ := cfg.ParseAWSConfig(nil)
	prefs := cfg.Preferences{Sessions: map[string]cfg.Session{"admin@example.com": {ExpectedIdentity: "admin@example.com"}}}
	name, _, err := cfg.IdentitySession(doc, prefs, "admin@example.com", "https://one.awsapps.com/start", "eu-west-1")
	if err != nil || name != "admin@example.com" {
		t.Fatalf("preseeded name=%q err=%v", name, err)
	}
	prefs.Sessions[name] = cfg.Session{ExpectedIdentity: name, StartURL: "https://one.awsapps.com/start", SSORegion: "eu-west-1"}
	same, _, err := cfg.IdentitySession(doc, prefs, name, "https://one.awsapps.com/start", "eu-west-1")
	if err != nil || same != name {
		t.Fatal("lost portal-scoped orphan identity")
	}
	other, _, err := cfg.IdentitySession(doc, prefs, name, "https://two.awsapps.com/start", "eu-west-1")
	if err != nil || other == name {
		t.Fatal("orphan identity mapping leaked across portals")
	}
}

func TestIdentitySessionIgnoresUsernameCase(t *testing.T) {
	const portal = "https://one.awsapps.com/start"
	for _, existing := range []string{"", "Admin@Example.com", "Admin@Example.com-0123456789ab"} {
		t.Run(existing, func(t *testing.T) {
			doc, _ := cfg.ParseAWSConfig(nil)
			prefs := cfg.Preferences{Sessions: map[string]cfg.Session{}}
			if existing != "" {
				if err := doc.Set("sso-session "+existing, "sso_start_url", portal); err != nil {
					t.Fatal(err)
				}
				if err := doc.Set("sso-session "+existing, "sso_region", "eu-west-1"); err != nil {
					t.Fatal(err)
				}
				prefs.Sessions[existing] = cfg.Session{ExpectedIdentity: "ADMIN@example.com"}
			}
			for _, identity := range []string{"admin@example.com", "ADMIN@EXAMPLE.COM"} {
				name, _, err := cfg.IdentitySession(doc, prefs, identity, portal, "eu-west-1")
				want := existing
				if want == "" {
					want = "admin@example.com"
				}
				if err != nil || name != want {
					t.Fatalf("name=%q want=%q err=%v", name, want, err)
				}
			}
			first, _, err := cfg.IdentitySession(doc, prefs, "Admin@Example.com", "https://two.awsapps.com/start", "eu-west-1")
			if err != nil {
				t.Fatal(err)
			}
			second, _, err := cfg.IdentitySession(doc, prefs, "ADMIN@example.com", "https://two.awsapps.com/start", "eu-west-1")
			if err != nil || first != second || (existing != "" && first == existing) {
				t.Fatalf("portal/case scoping: first=%q second=%q err=%v", first, second, err)
			}
		})
	}
}

func TestIdentityCasePreservesPortalChoicesAndAliases(t *testing.T) {
	doc, _ := cfg.ParseAWSConfig([]byte("[sso-session admin]\nsso_start_url = https://one.awsapps.com/start\nsso_region = eu-west-1\n[sso-session other]\nsso_start_url = https://two.awsapps.com/start\nsso_region = eu-west-1\n[profile friendly]\nsso_session = admin\nsso_account_id = 123456789012\nsso_role_name = AdministratorAccess\n"))
	prefs := cfg.Preferences{Sessions: map[string]cfg.Session{
		"admin":     {ExpectedIdentity: "Admin@Example.com"},
		"duplicate": {ExpectedIdentity: "ADMIN@example.com"},
		"other":     {ExpectedIdentity: "other@example.com"},
	}}
	if got := cfg.KnownIdentities(prefs); strings.Join(got, ",") != "admin@example.com,other@example.com" {
		t.Fatalf("identities=%v", got)
	}
	portals, err := cfg.KnownPortals(doc, prefs)
	if err != nil || len(portals) != 2 {
		t.Fatal("known portal choices were lost")
	}
	portal, region := portals[0].StartURL, portals[0].SSORegion
	if err != nil || portal != "https://one.awsapps.com/start" || region != "eu-west-1" {
		t.Fatalf("defaults=%q %q err=%v", portal, region, err)
	}
	name, aliases, err := cfg.IdentitySession(doc, prefs, "admin@example.com", portal, region)
	if err != nil || name != "admin@example.com" || strings.Join(aliases, ",") != "admin" {
		t.Fatalf("name=%q aliases=%v err=%v", name, aliases, err)
	}
	profile, err := defaultProfileName(doc, prefs, cfg.Profile{Session: name, StartURL: portal, SSORegion: region}, "admin@example.com", authentication.Role{AccountID: "123456789012", Role: "AdministratorAccess"})
	if err != nil || profile != "friendly" {
		t.Fatalf("profile=%q err=%v", profile, err)
	}
}

func TestIdentitySessionRejectsDifferentPinDespiteNameCase(t *testing.T) {
	doc, _ := cfg.ParseAWSConfig([]byte("[sso-session Admin@Example.com]\nsso_start_url = https://one.awsapps.com/start\nsso_region = eu-west-1\n"))
	prefs := cfg.Preferences{Sessions: map[string]cfg.Session{"Admin@Example.com": {ExpectedIdentity: "other@example.com"}}}
	name, _, err := cfg.IdentitySession(doc, prefs, "admin@example.com", "https://one.awsapps.com/start", "eu-west-1")
	if err != nil || name == "Admin@Example.com" {
		t.Fatalf("reused another identity: name=%q err=%v", name, err)
	}
}
