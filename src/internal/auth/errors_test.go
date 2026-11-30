package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"

	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func TestAuthenticationRedactsParsingFailuresAcrossFlows(t *testing.T) {
	for _, phase := range []string{"profile", "login", "discovery", "selected role"} {
		for _, parseErr := range []error{
			&time.ParseError{Layout: "RFC3339", Value: "synthetic-private-value"},
			&json.UnmarshalTypeError{Value: "synthetic-private-value"},
			&json.SyntaxError{},
		} {
			t.Run(fmt.Sprintf("%s/%T", phase, parseErr), func(t *testing.T) {
				p, _ := testutil.AuthFixture(t)
				fail := fmt.Errorf("SDK wrapper: %w", parseErr)
				service := Service{
					Check:         func(context.Context, string, cfg.Profile) (Identity, error) { return Identity{}, fail },
					Login:         func(context.Context, string, string, []string) error { return fail },
					DiscoverRoles: func(context.Context, cfg.Profile) ([]Role, error) { return nil, fail },
				}
				var err error
				switch phase {
				case "profile", "login":
					_, err = service.Authenticate(context.Background(), "example-prod", nil, Options{ForceLogin: phase == "login"})
				case "discovery":
					_, _, err = service.VerifiedRoles(context.Background(), "asm-configure", p, "admin@example.com", nil, Options{})
				case "selected role":
					_, err = service.Verify(context.Background(), "asm-configure", p, "admin@example.com")
				}
				if err == nil || strings.Contains(err.Error(), "synthetic-private-value") || !strings.Contains(err.Error(), "AWS authentication data could not be parsed") {
					t.Fatalf("parsing error was not redacted: %v", err)
				}
			})
		}
	}
	for _, err := range []error{nil, context.Canceled, context.DeadlineExceeded, ErrLoginRequired, errors.New("network unavailable")} {
		if safeAuthenticationError(err) != err {
			t.Fatal("redaction changed an unrelated failure or cancellation")
		}
	}
}

func TestMalformedSSOCacheIsRedactedWithoutLoginOrNetwork(t *testing.T) {
	for _, configure := range []bool{false, true} {
		t.Run(fmt.Sprint(configure), func(t *testing.T) {
			p, _ := testutil.AuthFixture(t)
			path, err := ssocreds.StandardCachedTokenFilepath(p.Session)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(`{"accessToken":"synthetic-token","expiresAt":"synthetic-private-value"}`), 0600); err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("malformed cache contacted AWS")
				return nil, errors.New("blocked")
			})}
			service := Service{
				Check: func(ctx context.Context, name string, p cfg.Profile) (Identity, error) {
					return checkAWSIdentityWithHTTP(ctx, name, p, client)
				},
				DiscoverRoles: func(ctx context.Context, p cfg.Profile) ([]Role, error) { return discoverRolesWithHTTP(ctx, p, client) },
				Login: func(context.Context, string, string, []string) error {
					t.Fatal("parse failure opened browser")
					return nil
				},
			}
			if configure {
				_, _, err = service.VerifiedRoles(context.Background(), "asm-configure", p, "admin@example.com", nil, Options{})
			} else {
				_, err = service.Authenticate(context.Background(), "example-prod", nil, Options{})
			}
			if err == nil || strings.Contains(err.Error(), "synthetic-private-value") || !strings.Contains(err.Error(), "could not be parsed") {
				t.Fatalf("unsafe cache error: %v", err)
			}
		})
	}
}
