package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	sdkconfig "github.com/aws/aws-sdk-go-v2/config"
)

// Profile contains AWS profile metadata without credentials.
type Profile struct {
	Session, AccountID, Role, Region, SSORegion, StartURL string
}

// loadSharedProfile parses metadata from both shared files without fetching
// credentials or running credential_process. Resolve paths at call time so env
// overrides and the current home directory apply consistently.
func loadSharedProfile(ctx context.Context, name, configPath string) (sdkconfig.SharedConfig, error) {
	credentialsPath, err := sharedCredentialsPath()
	if err != nil {
		return sdkconfig.SharedConfig{}, err
	}
	shared, err := sdkconfig.LoadSharedConfigProfile(ctx, name, func(o *sdkconfig.LoadSharedConfigOptions) {
		o.ConfigFiles = []string{configPath}
		o.CredentialsFiles = []string{credentialsPath}
	})
	if err == nil {
		return shared, nil
	}
	// SDK errors may embed setting values from either shared file.
	var missing sdkconfig.SharedConfigProfileNotExistError
	if errors.As(err, &missing) && missing.Profile == name {
		return sdkconfig.SharedConfig{}, errors.New("profile not found in AWS config or shared credentials file")
	}
	return sdkconfig.SharedConfig{}, errors.New("invalid AWS profile settings; check the AWS config and shared credentials files")
}

func sharedCredentialsPath() (string, error) {
	if path := os.Getenv("AWS_SHARED_CREDENTIALS_FILE"); path != "" {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".aws", "credentials"), nil
}

// ReadProfile returns only metadata; it never resolves credential providers.
func ReadProfile(name string) (Profile, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	path, err := AWSConfigPath()
	if err != nil {
		return Profile{}, err
	}
	shared, err := loadSharedProfile(ctx, name, path)
	if err != nil {
		return Profile{}, fmt.Errorf("read AWS profile %q: %w", name, err)
	}
	p := Profile{AccountID: shared.SSOAccountID, Role: shared.SSORoleName, Region: shared.Region}
	if shared.SSOSession != nil {
		p.Session = shared.SSOSession.Name
		p.StartURL = shared.SSOSession.SSOStartURL
		p.SSORegion = shared.SSOSession.SSORegion
	} else if shared.SSOStartURL != "" {
		return p, fmt.Errorf("profile %q uses legacy SSO; configure a named sso-session", name)
	}
	return p, nil
}
