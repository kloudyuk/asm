package auth

import (
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"

	"asm/internal/testutil"
)

func TestCachedSSOTokenStates(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct{ name, data, state, remaining string }{
		{"valid", `{"accessToken":"do-not-print-token","expiresAt":"2026-11-26T13:30:00Z"}`, "valid", "1h30m0s"},
		{"offset", `{"accessToken":"do-not-print-token","expiresAt":"2026-11-26T14:30:00+01:00"}`, "valid", "1h30m0s"},
		{"less than a second", `{"accessToken":"do-not-print-token","expiresAt":"2026-11-26T12:00:00.5Z"}`, "valid", "<1s"},
		{"expired", `{"accessToken":"do-not-print-token","expiresAt":"2026-11-26T11:59:59Z"}`, "expired", "-"},
		{"expiry boundary", `{"accessToken":"do-not-print-token","expiresAt":"2026-11-26T12:00:00Z"}`, "expired", "-"},
		{"missing", "", "missing", "-"},
		{"malformed JSON", `{"accessToken":"do-not-print-token",`, "unknown", "-"},
		{"malformed expiry", `{"accessToken":"do-not-print-token","expiresAt":"do-not-print-expiry"}`, "unknown", "-"},
		{"missing token", `{"expiresAt":"2026-11-26T13:30:00Z"}`, "unknown", "-"},
		{"blank token", `{"accessToken":" ","expiresAt":"2026-11-26T13:30:00Z"}`, "unknown", "-"},
		{"missing expiry", `{"accessToken":"do-not-print-token"}`, "unknown", "-"},
		{"wrong field type", `{"accessToken":123,"expiresAt":"2026-11-26T13:30:00Z"}`, "unknown", "-"},
		{"unreadable cache", "", "unknown", "-"},
	} {
		t.Run(test.name, func(t *testing.T) {
			testutil.AuthFixture(t)
			if test.data != "" {
				testutil.WriteTokenCache(t, "admin", test.data)
			}
			if test.name == "unreadable cache" {
				path, _ := ssocreds.StandardCachedTokenFilepath("admin")
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			got := CachedSSOToken("admin", now)
			if got.State != test.state || got.Remaining(now) != test.remaining {
				t.Fatalf("state=%s remaining=%s", got.State, got.Remaining(now))
			}
		})
	}
}
