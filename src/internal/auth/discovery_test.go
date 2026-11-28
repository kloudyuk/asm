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

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"

	"asm/internal/testutil"
)

func seedDiscoveryToken(t *testing.T, session string) {
	t.Helper()
	path, err := ssocreds.StandardCachedTokenFilepath(session)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"accessToken":"synthetic-token","expiresAt":"2099-01-01T00:00:00Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryReadsEveryAccountAndRolePage(t *testing.T) {
	p, _ := testutil.AuthFixture(t)
	seedDiscoveryToken(t, p.Session)
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("x-amz-sso_bearer_token") != "synthetic-token" {
			t.Fatal("missing SSO token")
		}
		body := ""
		query := req.URL.Query()
		if strings.HasSuffix(req.URL.Path, "/accounts") {
			if query.Get("next_token") == "" {
				body = `{"accountList":[{"accountId":"111111111111","accountName":"First"}],"nextToken":"accounts-2"}`
			} else {
				body = `{"accountList":[{"accountId":"222222222222","accountName":"Second"}]}`
			}
		} else if query.Get("account_id") == "111111111111" {
			if query.Get("next_token") == "" {
				body = `{"roleList":[{"roleName":"ReadOnly"}],"nextToken":"roles-2"}`
			} else {
				body = `{"roleList":[{"roleName":"Admin"}]}`
			}
		} else {
			body = `{"roleList":[{"roleName":"Dev"}]}`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	roles, err := discoverRolesWithHTTP(context.Background(), p, client)
	if err != nil || len(roles) != 3 || calls != 5 {
		t.Fatalf("roles=%v calls=%d err=%v", roles, calls, err)
	}
}

func TestDiscoveryRefusesRepeatedPaginationTokens(t *testing.T) {
	p, _ := testutil.AuthFixture(t)
	seedDiscoveryToken(t, p.Session)
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"accountList":[],"nextToken":"repeat"}`))}, nil
	})}
	if _, err := discoverRolesWithHTTP(context.Background(), p, client); err == nil || calls != 2 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestDiscoveryMissingTokenRequestsLoginWithoutCallingAWS(t *testing.T) {
	p, _ := testutil.AuthFixture(t)
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("missing token should not call AWS")
		return nil, errors.New("blocked")
	})}
	_, err := discoverRolesWithHTTP(context.Background(), p, client)
	if !errors.Is(err, ErrLoginRequired) {
		t.Fatalf("err=%v", err)
	}
}
