package auth

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"

	cfg "asm/internal/config"
)

// Role describes an accessible account and permission-set role.
type Role struct{ AccountID, AccountName, Role string }

// Binding returns the configuration key for this role.
func (r Role) Binding() cfg.RoleBinding { return cfg.RoleBinding{AccountID: r.AccountID, Role: r.Role} }

func ssoSessionClient(p cfg.Profile, client aws.HTTPClient) (*sso.Client, *ssocreds.SSOTokenProvider, error) {
	path, err := ssocreds.StandardCachedTokenFilepath(p.Session)
	if err != nil {
		return nil, nil, err
	}
	cfg := aws.Config{Region: p.SSORegion, HTTPClient: client, Credentials: aws.AnonymousCredentials{}, RetryMaxAttempts: 2}
	return sso.NewFromConfig(cfg), ssocreds.NewSSOTokenProvider(ssooidc.NewFromConfig(cfg), path), nil
}

// DiscoverRoles retrieves all accessible account/role pages for a session.
func DiscoverRoles(ctx context.Context, p cfg.Profile) ([]Role, error) {
	return discoverRolesWithHTTP(ctx, p, &http.Client{Timeout: 15 * time.Second})
}

func discoverRolesWithHTTP(ctx context.Context, p cfg.Profile, httpClient aws.HTTPClient) ([]Role, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	client, provider, err := ssoSessionClient(p, httpClient)
	if err != nil {
		return nil, err
	}
	token, err := provider.RetrieveBearerToken(ctx)
	if err != nil {
		return nil, discoveryFailure("load session token for discovery", err)
	}
	accounts := sso.NewListAccountsPaginator(client, &sso.ListAccountsInput{AccessToken: &token.Value}, func(o *sso.ListAccountsPaginatorOptions) { o.StopOnDuplicateToken = true })
	accountTokens := map[string]bool{}
	roles := []Role{}
	seen := map[cfg.RoleBinding]bool{}
	for accounts.HasMorePages() {
		page, err := accounts.NextPage(ctx)
		if err != nil {
			return nil, discoveryFailure("discover accounts", err)
		}
		if page.NextToken != nil && *page.NextToken != "" {
			if accountTokens[*page.NextToken] {
				return nil, fmt.Errorf("account discovery repeated a pagination token")
			}
			accountTokens[*page.NextToken] = true
		}
		for _, account := range page.AccountList {
			id := aws.ToString(account.AccountId)
			name := aws.ToString(account.AccountName)
			if !regexp.MustCompile(`^[0-9]{12}$`).MatchString(id) {
				return nil, fmt.Errorf("discovery returned invalid account ID")
			}
			pager := sso.NewListAccountRolesPaginator(client, &sso.ListAccountRolesInput{AccessToken: &token.Value, AccountId: account.AccountId}, func(o *sso.ListAccountRolesPaginatorOptions) { o.StopOnDuplicateToken = true })
			roleTokens := map[string]bool{}
			for pager.HasMorePages() {
				result, err := pager.NextPage(ctx)
				if err != nil {
					return nil, discoveryFailure("discover roles for account "+id, err)
				}
				if result.NextToken != nil && *result.NextToken != "" {
					if roleTokens[*result.NextToken] {
						return nil, fmt.Errorf("role discovery repeated a pagination token")
					}
					roleTokens[*result.NextToken] = true
				}
				for _, role := range result.RoleList {
					entry := Role{AccountID: id, AccountName: name, Role: aws.ToString(role.RoleName)}
					if role.AccountId != nil && aws.ToString(role.AccountId) != id {
						return nil, fmt.Errorf("role discovery returned a mismatched account ID")
					}
					if entry.Role == "" {
						return nil, fmt.Errorf("discovery returned an empty role")
					}
					if !seen[entry.Binding()] {
						seen[entry.Binding()] = true
						roles = append(roles, entry)
					}
				}
			}
		}
	}
	sort.Slice(roles, func(i, j int) bool {
		a, b := roles[i], roles[j]
		if a.AccountName != b.AccountName {
			return a.AccountName < b.AccountName
		}
		if a.AccountID != b.AccountID {
			return a.AccountID < b.AccountID
		}
		return a.Role < b.Role
	})
	return roles, nil
}

func discoveryFailure(action string, err error) error {
	if ssoAuthenticationError(err) {
		return fmt.Errorf("%s: %w", action, ErrLoginRequired)
	}
	return fmt.Errorf("%s: %w", action, err)
}
