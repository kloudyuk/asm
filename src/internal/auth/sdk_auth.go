package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	sdkconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"

	cfg "asm/internal/config"
)

// Identity is the account and ARN returned by STS.
type Identity struct{ Account, Arn string }

// ErrLoginRequired marks SSO failures that permit an interactive login retry.
var ErrLoginRequired = errors.New("SSO login required")

// IdentityMismatchError reports authentication as an unexpected role-session user.
type IdentityMismatchError struct{ session, actual, expected string }

func (err *IdentityMismatchError) Error() string {
	return fmt.Sprintf("SSO session %q authenticated as %q, expected %q", err.session, err.actual, err.expected)
}

// IdentityRecovery adds workflow-specific recovery advice to identity mismatches.
func IdentityRecovery(err error, command string) error {
	var mismatch *IdentityMismatchError
	if errors.As(err, &mismatch) {
		return fmt.Errorf("%w; retry with %s", err, command)
	}
	return err
}

// Each check creates a new SSO provider, obtaining fresh role credentials rather
// than using the AWS CLI's on-disk role credential cache. Credentials stay in memory.
func CheckIdentity(ctx context.Context, profile string, p cfg.Profile) (Identity, error) {
	return checkAWSIdentityWithHTTP(ctx, profile, p, &http.Client{Timeout: 15 * time.Second})
}

func checkAWSIdentityWithHTTP(ctx context.Context, profile string, p cfg.Profile, client aws.HTTPClient) (Identity, error) {
	identity, _, err := checkIdentityAndRole(ctx, profile, p, client)
	return identity, err
}

func checkRole(ctx context.Context, profile string, p cfg.Profile) (Identity, aws.Credentials, error) {
	return checkIdentityAndRole(ctx, profile, p, &http.Client{Timeout: 15 * time.Second})
}

func checkIdentityAndRole(ctx context.Context, profile string, p cfg.Profile, client aws.HTTPClient) (Identity, aws.Credentials, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var cfg aws.Config
	var roleCredentials aws.Credentials
	if p.Session != "" {
		if p.AccountID == "" || p.Role == "" || p.SSORegion == "" || p.StartURL == "" {
			return Identity{}, aws.Credentials{}, fmt.Errorf("profile %q has incomplete SSO configuration", profile)
		}
		ssoClient, tokenProvider, err := ssoSessionClient(p, client)
		if err != nil {
			return Identity{}, aws.Credentials{}, err
		}
		if _, err = tokenProvider.RetrieveBearerToken(ctx); err != nil {
			if ssoAuthenticationError(err) {
				return Identity{}, aws.Credentials{}, fmt.Errorf("%w for session %q", ErrLoginRequired, p.Session)
			}
			return Identity{}, aws.Credentials{}, fmt.Errorf("load SSO session %q: %w", p.Session, err)
		}
		provider := ssocreds.New(ssoClient, p.AccountID, p.Role, p.StartURL, func(o *ssocreds.Options) { o.SSOTokenProvider = tokenProvider })
		roleCredentials, err = provider.Retrieve(ctx)
		if err != nil {
			if ssoAuthenticationError(err) {
				return Identity{}, aws.Credentials{}, fmt.Errorf("%w for session %q", ErrLoginRequired, p.Session)
			}
			return Identity{}, aws.Credentials{}, fmt.Errorf("obtain SSO role credentials: %w", err)
		}
		region := p.Region
		if region == "" {
			region = p.SSORegion
		}
		cfg = aws.Config{Region: region, HTTPClient: client, Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) { return roleCredentials, nil }), RetryMaxAttempts: 2}
	} else {
		var err error
		options := []func(*sdkconfig.LoadOptions) error{sdkconfig.WithSharedConfigProfile(profile), sdkconfig.WithHTTPClient(client)}
		if p.Region != "" {
			options = append(options, sdkconfig.WithRegion(p.Region))
		}
		cfg, err = sdkconfig.LoadDefaultConfig(ctx, options...)
		if err != nil {
			if ctx.Err() != nil {
				return Identity{}, aws.Credentials{}, ctx.Err()
			}
			// SDK setup errors can include raw file or environment values.
			return Identity{}, aws.Credentials{}, fmt.Errorf("load AWS SDK settings for profile %q: check shared AWS settings and environment overrides", profile)
		}
	}
	output, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return Identity{}, aws.Credentials{}, fmt.Errorf("check AWS caller: %w", err)
	}
	identity := Identity{Account: aws.ToString(output.Account), Arn: aws.ToString(output.Arn)}
	if identity.Account == "" || identity.Arn == "" {
		return identity, aws.Credentials{}, fmt.Errorf("AWS returned an incomplete caller identity")
	}
	return identity, roleCredentials, nil
}

func ssoAuthenticationError(err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	var invalid *ssocreds.InvalidTokenError
	if errors.As(err, &invalid) {
		return true
	}
	var api smithy.APIError
	if errors.As(err, &api) {
		switch api.ErrorCode() {
		case "UnauthorizedException", "InvalidGrantException", "InvalidClientException", "UnauthorizedClientException", "ExpiredTokenException":
			return true
		}
	}
	// The SDK reports an expired token with no refresh metadata as a plain error.
	return strings.Contains(err.Error(), "cached SSO token is expired, or not present, and cannot be refreshed")
}

// ValidateIdentity checks the account, permission-set role and expected username.
func ValidateIdentity(p cfg.Profile, expected string, actual Identity) error {
	if p.AccountID != "" && actual.Account != p.AccountID {
		return fmt.Errorf("AWS returned account %s, expected %s", actual.Account, p.AccountID)
	}
	if p.Session == "" {
		return nil
	}
	parsed, err := arn.Parse(actual.Arn)
	if err != nil || parsed.Service != "sts" || parsed.AccountID != p.AccountID {
		return fmt.Errorf("unexpected AWS caller ARN %q", actual.Arn)
	}
	parts := strings.Split(parsed.Resource, "/")
	rolePattern := regexp.MustCompile(`^AWSReservedSSO_` + regexp.QuoteMeta(p.Role) + `_[0-9a-fA-F]{16}$`)
	if len(parts) != 3 || parts[0] != "assumed-role" || !rolePattern.MatchString(parts[1]) {
		return fmt.Errorf("AWS caller does not have expected SSO role %q", p.Role)
	}
	if !strings.EqualFold(parts[2], expected) {
		return &IdentityMismatchError{session: p.Session, actual: parts[2], expected: expected}
	}
	return nil
}
