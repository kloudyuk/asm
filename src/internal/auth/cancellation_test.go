package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func TestCancellationNeverStartsOrRepeatsAuthentication(t *testing.T) {
	for _, configure := range []bool{false, true} {
		for _, phase := range []string{"before", "check", "login", "discovery"} {
			if phase == "discovery" && !configure {
				continue
			}
			t.Run(map[bool]string{false: "profile", true: "configure"}[configure]+"/"+phase, func(t *testing.T) {
				p, identity := testutil.AuthFixture(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				checks, logins, discoveries := 0, 0, 0
				service := Service{
					Check: func(received context.Context, _ string, _ cfg.Profile) (Identity, error) {
						if received != ctx {
							t.Fatal("check lost command context")
						}
						checks++
						if phase == "check" {
							cancel()
							return Identity{}, ErrLoginRequired
						}
						return identity, nil
					},
					Login: func(received context.Context, _ string, _ string, _ []string) error {
						if received != ctx {
							t.Fatal("login lost command context")
						}
						logins++
						cancel()
						return nil
					},
					DiscoverRoles: func(received context.Context, _ cfg.Profile) ([]Role, error) {
						if received != ctx {
							t.Fatal("discovery lost command context")
						}
						discoveries++
						if phase == "discovery" {
							cancel()
							return nil, ErrLoginRequired
						}
						return []Role{{AccountID: p.AccountID, Role: p.Role}}, nil
					},
				}
				if phase == "before" {
					cancel()
				}
				var err error
				if configure {
					unlock, lockErr := LockSSOSession(p.Session)
					if lockErr != nil {
						t.Fatal(lockErr)
					}
					defer unlock()
					_, _, err = service.VerifiedRoles(ctx, "asm-configure", p, "admin@example.com", nil, Options{ForceLogin: phase == "login"})
				} else {
					_, err = service.Authenticate(ctx, "example-prod", nil, Options{ForceLogin: phase == "login"})
				}
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost: %v", err)
				}
				wantLogin := 0
				if phase == "login" {
					wantLogin = 1
				}
				if logins != wantLogin {
					t.Fatalf("started %d logins after cancellation", logins-wantLogin)
				}
				if phase == "before" && (checks != 0 || discoveries != 0) {
					t.Fatal("canceled command still contacted AWS")
				}
				if phase == "login" && (checks != 0 || discoveries != 0) {
					t.Fatal("continued authentication after canceled login")
				}
				if phase == "discovery" && checks != 0 {
					t.Fatal("checked identity after canceled discovery")
				}
			})
		}
	}
}

func TestSDKRequestsUseCommandCancellation(t *testing.T) {
	for _, phase := range []string{"sso credentials", "sts identity", "discovery"} {
		t.Run(phase, func(t *testing.T) {
			p, _ := testutil.AuthFixture(t)
			seedDiscoveryToken(t, p.Session)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan struct{})
			client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if phase == "sts identity" && strings.Contains(request.URL.Host, "portal.sso.") {
					body := `{"roleCredentials":{"accessKeyId":"synthetic-key","secretAccessKey":"synthetic-secret","sessionToken":"synthetic-session","expiration":4102444800000}}`
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
				}
				close(started)
				<-request.Context().Done()
				return nil, request.Context().Err()
			})}
			done := make(chan error, 1)
			go func() {
				if phase == "discovery" {
					_, err := discoverRolesWithHTTP(ctx, p, client)
					done <- err
				} else {
					_, err := checkAWSIdentityWithHTTP(ctx, "example-prod", p, client)
					done <- err
				}
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				cancel()
				t.Fatal("synthetic request did not start")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("request cancellation lost: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("SDK ignored command cancellation")
			}
		})
	}
}
