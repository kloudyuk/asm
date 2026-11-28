package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"

	cfg "asm/internal/config"
)

const federationEndpoint = "https://signin.aws.amazon.com/federation"

// ConsoleURL exchanges the same temporary role credentials used to verify the
// pinned identity. The returned URL is sensitive and must go only to the browser.
func (service Service) ConsoleURL(ctx context.Context, profile, region string, environment []string) (string, error) {
	var credentials aws.Credentials
	identity, err := service.authenticateProfile(ctx, profile, environment, Options{Region: region}, true, func(ctx context.Context, name string, p cfg.Profile) (Identity, error) {
		identity, role, err := service.checkRole(ctx, name, p)
		credentials = role
		return identity, err
	})
	if err != nil {
		return "", err
	}
	return service.federate(ctx, identity, region, credentials)
}

func federateConsole(ctx context.Context, identity Identity, region string, credentials aws.Credentials) (string, error) {
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return consoleURL(ctx, identity, region, credentials, client)
}

func consoleURL(ctx context.Context, identity Identity, region string, credentials aws.Credentials, client aws.HTTPClient) (string, error) {
	caller, err := arn.Parse(identity.Arn)
	if err != nil || caller.Partition != "aws" {
		return "", errors.New("--web requires a profile in the standard AWS partition")
	}
	if !credentials.HasKeys() || credentials.SessionToken == "" || credentials.Expired() {
		return "", errors.New("AWS console federation requires usable temporary role credentials")
	}
	session, err := json.Marshal(map[string]string{
		"sessionId": credentials.AccessKeyID, "sessionKey": credentials.SecretAccessKey, "sessionToken": credentials.SessionToken,
	})
	if err != nil {
		return "", errors.New("could not encode the AWS console federation request")
	}
	form := url.Values{"Action": {"getSigninToken"}, "Session": {string(session)}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, federationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("could not create the AWS console federation request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("could not reach the AWS console federation endpoint")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("AWS console federation failed (HTTP %d)", response.StatusCode)
	}
	const maxResponse = 64 * 1024
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var result struct{ SigninToken string }
	if err != nil || len(body) > maxResponse || json.Unmarshal(body, &result) != nil || strings.TrimSpace(result.SigninToken) == "" {
		return "", errors.New("AWS console federation returned an invalid sign-in response")
	}
	destination := url.URL{Scheme: "https", Host: "console.aws.amazon.com", Path: "/console/home", RawQuery: url.Values{"region": {region}}.Encode()}
	login := url.Values{"Action": {"login"}, "Destination": {destination.String()}, "SigninToken": {result.SigninToken}}
	return federationEndpoint + "?" + login.Encode(), nil
}
