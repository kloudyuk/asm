package config

import (
	"reflect"
	"testing"
)

func TestKnownPortalsPreservePairsAndDeduplicateSources(t *testing.T) {
	doc, err := ParseAWSConfig([]byte(`[sso-session first]
sso_start_url = https://ONE.awsapps.com/start/#/
sso_region = eu-west-1
[sso-session second]
sso_start_url = https://two.awsapps.com/start
sso_region = us-east-1
[sso-session same-url-other-region]
sso_start_url = https://one.awsapps.com/start
sso_region = ap-south-1
[profile workload]
region = ca-central-1
`))
	if err != nil {
		t.Fatal(err)
	}
	prefs := Preferences{Sessions: map[string]Session{
		"duplicate":     {StartURL: "https://one.awsapps.com/start", SSORegion: "eu-west-1"},
		"metadata-only": {StartURL: "https://three.awsapps.com/start", SSORegion: "us-west-2"},
	}, Regions: []string{"ca-central-1"}, Accounts: map[string]AccountPreferences{"123456789012": {Regions: []string{"eu-north-1"}}}}
	got, err := KnownPortals(doc, prefs)
	if err != nil {
		t.Fatal(err)
	}
	want := []Portal{{"https://one.awsapps.com/start", "ap-south-1"}, {"https://one.awsapps.com/start", "eu-west-1"}, {"https://three.awsapps.com/start", "us-west-2"}, {"https://two.awsapps.com/start", "us-east-1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("portal pairs were lost, merged or duplicated")
	}
	regions, err := KnownWorkloadRegions(doc, prefs)
	if err != nil || !reflect.DeepEqual(regions, []string{"ca-central-1", "eu-north-1"}) {
		t.Fatal("SSO region leaked into workload choices")
	}
}
