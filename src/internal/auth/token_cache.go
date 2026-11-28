package auth

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
)

// TokenState exposes cached token status without returning the token itself.
type TokenState struct {
	State     string
	expiresAt time.Time
}

// Inspect only cached metadata: the SDK token provider could refresh tokens.
// Discard parse errors, which may contain sensitive cache values.
func CachedSSOToken(session string, now time.Time) TokenState {
	unknown := TokenState{State: "unknown"}
	path, err := ssocreds.StandardCachedTokenFilepath(session)
	if err != nil {
		return unknown
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return TokenState{State: "missing"}
	}
	if err != nil {
		return unknown
	}
	var token struct {
		AccessToken string `json:"accessToken"`
		ExpiresAt   string `json:"expiresAt"`
	}
	if err := json.Unmarshal(data, &token); err != nil || strings.TrimSpace(token.AccessToken) == "" {
		return unknown
	}
	expires, err := time.Parse(time.RFC3339, token.ExpiresAt)
	if err != nil || expires.IsZero() {
		return unknown
	}
	if !expires.After(now) {
		return TokenState{State: "expired", expiresAt: expires}
	}
	return TokenState{State: "valid", expiresAt: expires}
}

// Remaining formats the lifetime of a valid cached access token.
func (token TokenState) Remaining(now time.Time) string {
	if token.State != "valid" {
		return "-"
	}
	remaining := token.expiresAt.Sub(now).Truncate(time.Second)
	if remaining < time.Second {
		return "<1s"
	}
	return remaining.String()
}
