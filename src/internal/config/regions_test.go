package config

import (
	"errors"
	"reflect"
	"testing"
)

func TestRegionPrecedence(t *testing.T) {
	prefs := Preferences{Regions: []string{"ap-southeast-1", "eu-west-1"}, Accounts: map[string]AccountPreferences{"123456789012": {Regions: []string{" us-east-1 ", "us-east-1"}}}}
	for _, test := range []struct {
		name, account, profile string
		prefs                  Preferences
		want                   []string
		missing                bool
	}{
		{"account", "123456789012", "eu-west-2", prefs, []string{"us-east-1"}, false},
		{"global", "999999999999", "eu-west-2", prefs, []string{"ap-southeast-1", "eu-west-1"}, false},
		{"profile", "123456789012", "eu-west-2", Preferences{}, []string{"eu-west-2"}, false},
		{"no workload region", "", "", Preferences{}, nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.prefs.RegionsFor(test.account, test.profile)
			if errors.Is(err, ErrNoRegions) != test.missing || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("regions=%v error=%v", got, err)
			}
		})
	}
}

func TestRegionPreferenceValidation(t *testing.T) {
	for _, data := range []string{
		"regions: []\n", "regions: [eu-west-1, '']\n", "regions: [not-a-region]\n",
		"accounts:\n  bad-account:\n    regions: [eu-west-1]\n",
		"accounts:\n  '123456789012':\n    regions: []\n", "region: [eu-west-1]\n",
		"eks:\n  regions: [eu-west-1]\n",
	} {
		if _, err := LoadPreferences([]byte(data)); err == nil {
			t.Fatal("invalid or retired region configuration accepted")
		}
	}
	if _, err := LoadPreferences([]byte("regions: [ap-southeast-1, eu-west-1]\naccounts:\n  '123456789012':\n    regions: [us-east-1]\n")); err != nil {
		t.Fatal(err)
	}
}
