package config

import (
	"net/url"
	"regexp"
)

// ValidStartURL reports whether a portal URL is suitable for SSO configuration.
func ValidStartURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == ""
}

// ValidRegion checks the syntax of an AWS region name.
func ValidRegion(value string) bool {
	return regexp.MustCompile(`^[a-z]{2}(?:-[a-z0-9]+)+-[0-9]+$`).MatchString(value)
}
