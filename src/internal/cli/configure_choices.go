package cli

import (
	"fmt"
	"slices"
	"strings"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
)

func validateConfigureOptions(options configureOptions) error {
	for _, field := range []struct {
		name, value string
		validate    func(string) error
	}{
		{"expected-identity", options.ExpectedIdentity, validateIdentity}, {"start-url", options.StartURL, validateStartURL},
		{"sso-region", options.SSORegion, validateRegion}, {"region", options.Region, validateRegion},
	} {
		if field.value != "" {
			if err := field.validate(field.value); err != nil {
				return fmt.Errorf("--%s: %w", field.name, err)
			}
		}
	}
	return nil
}

func configurePortal(options *configureOptions, doc *cfg.AWSDocument, prefs cfg.Preferences, prompt prompter) error {
	if options.StartURL != "" && options.SSORegion != "" {
		return nil
	}
	known, err := cfg.KnownPortals(doc, prefs)
	if err != nil {
		return err
	}
	if options.StartURL == "" {
		candidates := []cfg.Portal{}
		labels := []string{}
		for _, portal := range known {
			if options.SSORegion != "" && portal.SSORegion != options.SSORegion {
				continue
			}
			candidates = append(candidates, portal)
			labels = append(labels, portal.StartURL+" | "+portal.SSORegion)
		}
		if len(candidates) > 0 {
			index, err := prompt.one("Choose an AWS portal", append(labels, "+ Add a new portal…"), -1)
			if err != nil {
				return err
			}
			if index < len(candidates) {
				options.StartURL = candidates[index].StartURL
				if options.SSORegion == "" {
					options.SSORegion = candidates[index].SSORegion
				}
			}
		}
		if options.StartURL == "" {
			options.StartURL, err = prompt.text("AWS start URL", "", validateStartURL)
			if err != nil {
				return err
			}
		}
	}
	if options.SSORegion == "" {
		regions := []string{}
		for _, portal := range known {
			if cfg.NormalizePortal(options.StartURL) == portal.StartURL {
				regions = append(regions, portal.SSORegion)
			}
		}
		if len(regions) > 0 {
			index, err := prompt.one("Choose an Identity Center region", append(regions, "+ Enter another region…"), -1)
			if err != nil {
				return err
			}
			if index < len(regions) {
				options.SSORegion = regions[index]
			}
		}
		if options.SSORegion == "" {
			options.SSORegion, err = prompt.text("Identity Center region", "", validateRegion)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func configureProfileRegion(regions []string, prompt prompter) (string, error) {
	index, err := prompt.one("Choose the default AWS region for this profile", append(append([]string(nil), regions...), "+ Enter another default region…"), -1)
	if err != nil {
		return "", err
	}
	if index < len(regions) {
		return regions[index], nil
	}
	return prompt.text("Default AWS region for this profile", "", validateRegion)
}

func configureProfileName(doc *cfg.AWSDocument, prefs cfg.Preferences, session cfg.Profile, identity string, role authentication.Role, prompt prompter) (string, error) {
	suggested, err := defaultProfileName(doc, prefs, session, identity, role)
	if err != nil {
		return "", err
	}
	names := []string{}
	labels := []string{}
	preferred := -1
	for _, name := range doc.ProfileNames() {
		if name == "default" {
			continue
		}
		summary, err := cfg.ProfileSummary(doc, name)
		if err != nil {
			return "", err
		}
		if name == suggested {
			preferred = len(names)
		}
		names = append(names, name)
		labels = append(labels, name+" | "+summary)
	}
	if len(names) > 0 {
		// Put the matching profile first, without selecting it until Enter is pressed.
		if preferred > 0 {
			names = slices.Concat(names[preferred:preferred+1], names[:preferred], names[preferred+1:])
			labels = slices.Concat(labels[preferred:preferred+1], labels[:preferred], labels[preferred+1:])
		}
		initial := -1
		if preferred >= 0 {
			initial = 0
		}
		index, err := prompt.one("Choose a profile to configure", append(labels, "+ Create a new profile…"), initial)
		if err != nil {
			return "", err
		}
		if index < len(names) {
			return names[index], nil
		}
		suggested = suggestedProfile(role)
	}
	return prompt.text("Friendly profile name", suggested, validateProfileName)
}

func configureRegions(prefs *cfg.Preferences, doc *cfg.AWSDocument, account string, prompt prompter) ([]string, error) {
	known, err := cfg.KnownWorkloadRegions(doc, *prefs)
	if err != nil {
		return nil, err
	}
	selected := append([]string(nil), prefs.Accounts[account].Regions...)
	if prefs.Accounts[account].Regions == nil {
		selected = append([]string(nil), prefs.Regions...)
	}
	if selected != nil {
		selected, err = cfg.NormalizeRegions(selected)
		if err != nil {
			return nil, err
		}
	}
	for {
		if len(known) == 0 {
			value, err := prompt.text("AWS regions for this account (comma-separated)", "", func(value string) error { _, err := cfg.NormalizeRegions(strings.Split(value, ",")); return err })
			if err != nil {
				return nil, err
			}
			selected, err = cfg.NormalizeRegions(strings.Split(value, ","))
			if err != nil {
				return nil, err
			}
		} else {
			selection, err := prompt.many("Choose AWS regions for this account", known, selected)
			if err != nil {
				return nil, err
			}
			selected = selection.Regions
			for _, region := range selected {
				if !slices.Contains(known, region) {
					return nil, fmt.Errorf("region selector returned an unknown option")
				}
			}
			if selection.AddMore {
				value, err := prompt.text("Additional AWS regions (comma-separated)", "", func(value string) error { _, err := cfg.NormalizeRegions(strings.Split(value, ",")); return err })
				if err != nil {
					return nil, err
				}
				additional, err := cfg.NormalizeRegions(strings.Split(value, ","))
				if err != nil {
					return nil, err
				}
				selected = append(selected, additional...)
				selected, err = cfg.NormalizeRegions(selected)
				if err != nil {
					return nil, err
				}
				known = append(known, additional...)
				slices.Sort(known)
				known = slices.Compact(known)
				continue
			}
		}
		selected, err = cfg.NormalizeRegions(selected)
		if err != nil {
			return nil, err
		}
		if prefs.Accounts == nil {
			prefs.Accounts = map[string]cfg.AccountPreferences{}
		}
		prefs.Accounts[account] = cfg.AccountPreferences{Regions: selected}
		return selected, nil
	}
}
