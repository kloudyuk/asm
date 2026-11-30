package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"

	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func TestConsoleUsesTheVerifiedRoleCredentials(t *testing.T) {
	for _, wrongUser := range []bool{false, true} {
		t.Run(map[bool]string{false: "verified", true: "wrong user"}[wrongUser], func(t *testing.T) {
			p, caller := testutil.AuthFixture(t)
			testutil.WriteTokenCache(t, p.Session, `{"accessToken":"test-sso-token","expiresAt":"2099-01-01T00:00:00Z"}`)
			if wrongUser {
				caller.Arn = strings.Replace(caller.Arn, "admin@example.com", "other@example.com", 1)
			}
			const region = "eu-west-2"
			const key, secret, sessionToken, signInToken = "test-key", "test-secret", "test-session", "test-signin+/="
			var calls []string
			client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				calls = append(calls, request.URL.Host)
				contentType, body := "application/json", ""
				switch request.URL.Host {
				case "portal.sso.eu-west-1.amazonaws.com":
					body = `{"roleCredentials":{"accessKeyId":"` + key + `","secretAccessKey":"` + secret + `","sessionToken":"` + sessionToken + `","expiration":4102444800000}}`
				case "sts.eu-west-2.amazonaws.com":
					if !strings.Contains(request.Header.Get("Authorization"), key+"/") || request.Header.Get("X-Amz-Security-Token") != sessionToken {
						t.Fatal("STS did not use the SSO role credentials")
					}
					contentType = "text/xml"
					body = `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Account>` + caller.Account + `</Account><Arn>` + caller.Arn + `</Arn></GetCallerIdentityResult></GetCallerIdentityResponse>`
				case "signin.aws.amazon.com":
					if wrongUser {
						t.Fatal("identity mismatch reached federation")
					}
					if request.Method != http.MethodPost || request.URL.String() != federationEndpoint || request.ParseForm() != nil || request.Form.Get("Action") != "getSigninToken" || request.Form.Has("SessionDuration") {
						t.Fatal("unexpected federation request")
					}
					var session map[string]string
					if json.Unmarshal([]byte(request.Form.Get("Session")), &session) != nil || session["sessionId"] != key || session["sessionKey"] != secret || session["sessionToken"] != sessionToken {
						t.Fatal("federation did not receive the verified credentials")
					}
					body = `{"SigninToken":"` + signInToken + `"}`
				default:
					t.Fatal("unexpected endpoint")
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			service := Service{
				checkRole: func(ctx context.Context, name string, p cfg.Profile) (Identity, aws.Credentials, error) {
					return checkIdentityAndRole(ctx, name, p, client)
				},
				federate: func(ctx context.Context, identity Identity, region string, role aws.Credentials) (string, error) {
					return consoleURL(ctx, identity, region, role, client)
				},
				Login: func(context.Context, string, string, []string) error {
					t.Fatal("cached session unexpectedly requested interactive login")
					return nil
				},
			}
			signInURL, err := service.ConsoleURL(context.Background(), "example-prod", region, nil)
			if wrongUser {
				var mismatch *IdentityMismatchError
				if signInURL != "" || !errors.As(err, &mismatch) || len(calls) != 2 {
					t.Fatal("expected the identity check to stop federation")
				}
				return
			}
			if err != nil || len(calls) != 3 {
				t.Fatalf("expected one SSO, STS and federation request: %v", err)
			}
			login, err := url.Parse(signInURL)
			if err != nil || login.Scheme != "https" || login.Host != "signin.aws.amazon.com" || login.Path != "/federation" || login.Query().Get("Action") != "login" || login.Query().Get("SigninToken") != signInToken || login.Query().Get("Destination") != "https://console.aws.amazon.com/console/home?region="+region || login.Query().Has("Session") {
				t.Fatal("invalid browser sign-in URL")
			}
		})
	}
}

func TestConsoleFederationRedactsFailures(t *testing.T) {
	const marker = "test-private-marker"
	for _, status := range []int{0, http.StatusTemporaryRedirect, http.StatusForbidden, http.StatusOK} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			if status == 0 {
				return nil, errors.New(marker)
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(marker))}, nil
		})}
		role := aws.Credentials{AccessKeyID: "test-key", SecretAccessKey: "test-secret", SessionToken: "test-session"}
		caller := Identity{Arn: "arn:aws:sts::123456789012:assumed-role/Test/user"}
		got, err := consoleURL(context.Background(), caller, "eu-west-1", role, client)
		if got != "" || err == nil || strings.Contains(err.Error(), marker) {
			t.Errorf("unsafe federation failure for status %d", status)
		}
	}
}
