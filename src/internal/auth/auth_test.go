package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/aws/smithy-go"

	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func TestAuthenticationSharedFlow(t *testing.T) {
	for _, mode := range []string{"valid", "expired", "force", "no login", "wrong user", "network"} {
		t.Run(mode, func(t *testing.T) {
			_, identity := testutil.AuthFixture(t)
			calls, logins := 0, 0
			service := Service{
				Check: func(context.Context, string, cfg.Profile) (Identity, error) {
					calls++
					if (mode == "expired" || mode == "no login") && calls == 1 {
						return Identity{}, ErrLoginRequired
					}
					if mode == "network" {
						return Identity{}, errors.New("network unavailable")
					}
					if mode == "wrong user" {
						identity.Arn = strings.Replace(identity.Arn, "admin@example.com", "other@example.com", 1)
					}
					return identity, nil
				},
				Login: func(ctx context.Context, profile, identity string, environment []string) error {
					logins++
					if profile != "example-prod" || identity != "admin@example.com" {
						t.Fatal("wrong login target")
					}
					return nil
				},
			}
			_, err := service.Authenticate(context.Background(), "example-prod", nil, Options{ForceLogin: mode == "force", NoLogin: mode == "no login"})
			wantError := mode == "no login" || mode == "wrong user" || mode == "network"
			if (err != nil) != wantError {
				t.Fatalf("error=%v", err)
			}
			if mode == "wrong user" && !strings.Contains(err.Error(), "retry with asm login 'example-prod'") {
				t.Fatalf("missing profile recovery advice: %v", err)
			}
			wantLogins := 0
			if mode == "expired" || mode == "force" {
				wantLogins = 1
			}
			if logins != wantLogins {
				t.Fatalf("login count=%d, want %d", logins, wantLogins)
			}
			if mode == "expired" && calls != 2 {
				t.Fatalf("checks=%d", calls)
			}
		})
	}
}

func TestIdentityValidationRejectsWrongAccountRoleAndUser(t *testing.T) {
	p, valid := testutil.AuthFixture(t)
	for _, test := range []struct {
		name     string
		identity Identity
	}{
		{"valid", valid},
		{"valid mixed case", Identity{Account: p.AccountID, Arn: strings.Replace(valid.Arn, "admin@example.com", "Admin@EXAMPLE.com", 1)}},
		{"role case", Identity{Account: p.AccountID, Arn: strings.Replace(valid.Arn, "AdministratorAccess_", "administratoraccess_", 1)}},
		{"account", Identity{Account: "000000000000", Arn: valid.Arn}},
		{"arn account", Identity{Account: p.AccountID, Arn: strings.Replace(valid.Arn, p.AccountID, "000000000000", 1)}},
		{"role", Identity{Account: p.AccountID, Arn: strings.Replace(valid.Arn, "AdministratorAccess_", "AdministratorAccessExtra_", 1)}},
		{"user", Identity{Account: p.AccountID, Arn: strings.Replace(valid.Arn, "admin@example.com", "admin@example.com.invalid", 1)}},
		{"malformed", Identity{Account: p.AccountID, Arn: "invalid"}},
	} {
		if err := ValidateIdentity(p, "admin@example.com", test.identity); (err == nil) != strings.HasPrefix(test.name, "valid") {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}

func TestMissingPinStopsBeforeAuthentication(t *testing.T) {
	testutil.AuthFixture(t)
	if err := os.WriteFile(os.Getenv("ASM_CONFIG_FILE"), []byte("sessions: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	service := Service{Check: func(context.Context, string, cfg.Profile) (Identity, error) {
		t.Fatal("checked credentials without pin")
		return Identity{}, nil
	}}
	if _, err := service.Authenticate(context.Background(), "example-prod", nil, Options{}); err == nil {
		t.Fatal("missing pin accepted")
	}
}

func TestSessionLockIsScopedAndReleased(t *testing.T) {
	testutil.AuthFixture(t)
	unlock, err := LockSSOSession("admin")
	if err != nil {
		t.Fatal(err)
	}
	if second, err := LockSSOSession("admin"); err == nil {
		second()
		t.Fatal("same session locked twice")
	}
	other, err := LockSSOSession("standard")
	if err != nil {
		t.Fatal(err)
	}
	other()
	unlock()
	again, err := LockSSOSession("admin")
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestSSOAuthErrorsDoNotHideOtherFailures(t *testing.T) {
	for _, code := range []string{"UnauthorizedException", "InvalidGrantException", "InvalidClientException", "AccessDeniedException", "ThrottlingException"} {
		err := &smithy.GenericAPIError{Code: code, Message: "test"}
		want := code != "AccessDeniedException" && code != "ThrottlingException"
		if ssoAuthenticationError(err) != want {
			t.Errorf("classification %s", code)
		}
	}
	if ssoAuthenticationError(fmt.Errorf("network failure")) {
		t.Fatal("network failure treated as login")
	}
}

func TestFailedLoginStopsBeforeIdentityCheck(t *testing.T) {
	testutil.AuthFixture(t)
	service := Service{
		Login: func(context.Context, string, string, []string) error { return errors.New("login cancelled") },
		Check: func(context.Context, string, cfg.Profile) (Identity, error) {
			t.Fatal("checked after cancelled login")
			return Identity{}, nil
		},
	}
	if _, err := service.Authenticate(context.Background(), "example-prod", nil, Options{ForceLogin: true}); err == nil {
		t.Fatal("failed login accepted")
	}
}
