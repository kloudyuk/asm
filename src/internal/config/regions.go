package config

import (
	"errors"
	"fmt"
	"strings"
)

// AccountPreferences applies across identities and profiles for one account.
type AccountPreferences struct {
	Regions []string `yaml:"regions,omitempty"`
}

// NormalizeRegions validates, trims and deduplicates a nonempty region list.
func NormalizeRegions(regions []string) ([]string, error) {
	if len(regions) == 0 {
		return nil, errors.New("at least one region is required")
	}
	var result []string
	seen := map[string]bool{}
	for _, region := range regions {
		region = strings.TrimSpace(region)
		if !ValidRegion(region) {
			return nil, errors.New("regions must be AWS region names, for example eu-west-1")
		}
		if !seen[region] {
			result = append(result, region)
			seen[region] = true
		}
	}
	return result, nil
}

func validateRegions(prefs Preferences) error {
	if prefs.Regions != nil {
		if _, err := NormalizeRegions(prefs.Regions); err != nil {
			return fmt.Errorf("regions: %w", err)
		}
	}
	for account, preferences := range prefs.Accounts {
		if len(account) != 12 || strings.IndexFunc(account, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return errors.New("account settings must be keyed by a 12-digit AWS account ID")
		}
		if preferences.Regions != nil {
			if _, err := NormalizeRegions(preferences.Regions); err != nil {
				return fmt.Errorf("account %s regions: %w", account, err)
			}
		}
	}
	return nil
}

// ErrNoRegions marks profiles with no configured workload region.
var ErrNoRegions = errors.New("no regions configured; run asm configure or pass --region")

// RegionsFor resolves account, global and AWS-profile workload regions in order.
func (prefs Preferences) RegionsFor(account, profileRegion string) ([]string, error) {
	if regions := prefs.Accounts[account].Regions; regions != nil {
		return NormalizeRegions(regions)
	}
	if prefs.Regions != nil {
		return NormalizeRegions(prefs.Regions)
	}
	if profileRegion != "" {
		return NormalizeRegions([]string{profileRegion})
	}
	return nil, ErrNoRegions
}
