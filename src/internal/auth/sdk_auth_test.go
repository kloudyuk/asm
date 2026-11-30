package auth

import (
	"context"
	"errors"
	"io"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return fn(request) }

func TestSDKExchangesCurrentSSOTokenBeforeCheckingCaller(t *testing.T) {
	p, want := testutil.AuthFixture(t)
	p.Region = "us-west-2"
	tokenPath, err := ssocreds.StandardCachedTokenFilepath(p.Session)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(tokenPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenPath, []byte(`{"accessToken":"synthetic-token","expiresAt":"2099-01-01T00:00:00Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "wrong-inherited-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "wrong-inherited-secret")
	var calls []string
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		calls = append(calls, request.URL.Host)
		body := ""
		contentType := "application/json"
		if strings.Contains(request.URL.Host, "portal.sso.") {
			if request.URL.Host != "portal.sso.eu-west-1.amazonaws.com" {
				t.Fatal("SSO hosting region changed")
			}
			if request.Header.Get("x-amz-sso_bearer_token") != "synthetic-token" {
				t.Error("wrong token")
			}
			if request.URL.Query().Get("account_id") != p.AccountID || request.URL.Query().Get("role_name") != p.Role {
				t.Error("wrong SSO account or role")
			}
			body = `{"roleCredentials":{"accessKeyId":"fresh-key","secretAccessKey":"synthetic-secret","sessionToken":"synthetic-session","expiration":4102444800000}}`
		} else if strings.HasPrefix(request.URL.Host, "sts.") {
			if request.URL.Host != "sts.us-west-2.amazonaws.com" {
				t.Fatal("STS used the wrong workload region")
			}
			if !strings.Contains(request.Header.Get("Authorization"), "fresh-key/") {
				t.Error("STS did not use fresh credentials")
			}
			contentType = "text/xml"
			body = `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Account>123456789012</Account><Arn>` + want.Arn + `</Arn><UserId>role:admin@example.com</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>`
		} else {
			t.Fatalf("unexpected endpoint %s", request.URL.Host)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	for i := 0; i < 2; i++ {
		got, err := checkAWSIdentityWithHTTP(context.Background(), "example-prod", p, client)
		if err != nil || got != want {
			t.Fatalf("identity=%+v err=%v", got, err)
		}
	}
	if len(calls) != 4 {
		t.Fatalf("expected fresh SSO and STS calls on both checks; calls=%v", calls)
	}
}

func TestMissingAndExpiredSSOTokensRequireLoginWithoutNetwork(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "expired"}[expired], func(t *testing.T) {
			p, _ := testutil.AuthFixture(t)
			if expired {
				path, _ := ssocreds.StandardCachedTokenFilepath(p.Session)
				os.MkdirAll(filepath.Dir(path), 0700)
				if err := os.WriteFile(path, []byte(`{"accessToken":"synthetic","expiresAt":"2000-01-01T00:00:00Z"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			client := &http.Client{Timeout: time.Second, Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("unexpected network call")
				return nil, errors.New("blocked")
			})}
			_, err := checkAWSIdentityWithHTTP(context.Background(), "example-prod", p, client)
			if !errors.Is(err, ErrLoginRequired) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestNonSSOCheckUsesExplicitWorkloadRegion(t *testing.T) {
	_, want := testutil.AuthFixture(t)
	path := os.Getenv("AWS_CONFIG_FILE")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\n[profile static]\nregion = eu-west-1\n")
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatal("write synthetic config")
	}
	if err := os.WriteFile(os.Getenv("AWS_SHARED_CREDENTIALS_FILE"), []byte("[static]\naws_access_key_id = synthetic-key\naws_secret_access_key = synthetic-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_REGION", "ap-southeast-1")
	p, err := cfg.ReadProfile("static")
	if err != nil {
		t.Fatal(err)
	}
	p.Region = "us-west-2"
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		if request.URL.Host != "sts.us-west-2.amazonaws.com" {
			t.Fatal("non-SSO STS check ignored explicit workload region")
		}
		body := `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Account>123456789012</Account><Arn>` + want.Arn + `</Arn><UserId>synthetic</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/xml"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	if _, err := checkAWSIdentityWithHTTP(context.Background(), "static", p, client); err != nil || calls != 1 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}

func TestNonSSOCheckRedactsSDKSettingsErrors(t *testing.T) {
	testutil.AuthFixture(t)
	const marker = "synthetic-private-setting"
	t.Setenv("AWS_MAX_ATTEMPTS", marker)
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected network call")
		return nil, errors.New("blocked")
	})}
	_, err := checkAWSIdentityWithHTTP(context.Background(), "example", cfg.Profile{}, client)
	if err == nil || strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), `profile "example"`) {
		t.Fatal("SDK setup did not report a safe profile error")
	}
}
