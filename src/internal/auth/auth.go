package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/aws/aws-sdk-go-v2/aws"

	cfg "asm/internal/config"
)

// Options controls login policy and an optional workload region for STS checks.
type Options struct {
	ForceLogin, NoLogin bool
	Region              string
}

// Service shares identity checks, discovery and interactive login across workflows.
type Service struct {
	Check         func(context.Context, string, cfg.Profile) (Identity, error)
	Login         func(context.Context, string, string, []string) error
	DiscoverRoles func(context.Context, cfg.Profile) ([]Role, error)
	checkRole     func(context.Context, string, cfg.Profile) (Identity, aws.Credentials, error)
	federate      func(context.Context, Identity, string, aws.Credentials) (string, error)
}

// NewService wires AWS identity checks, role discovery and isolated browser login.
func NewService() Service {
	return Service{Check: CheckIdentity, Login: Login, DiscoverRoles: DiscoverRoles, checkRole: checkRole, federate: federateConsole}
}

// Authenticate checks the profile and identity with at most one login attempt.
func (service Service) Authenticate(ctx context.Context, profile string, environment []string, options Options) (Identity, error) {
	return service.authenticateProfile(ctx, profile, environment, options, false, service.Check)
}

func (service Service) authenticateProfile(ctx context.Context, profile string, environment []string, options Options, requireSession bool, check func(context.Context, string, cfg.Profile) (Identity, error)) (Identity, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}
	p, err := cfg.ReadProfile(profile)
	if err != nil {
		return Identity{}, err
	}
	if options.Region != "" {
		if !cfg.ValidRegion(options.Region) {
			return Identity{}, errors.New("invalid AWS authentication region")
		}
		p.Region = options.Region
	}
	expected := ""
	if p.Session != "" {
		expected, err = cfg.ExpectedIdentity(p.Session)
		if err != nil {
			return Identity{}, err
		}
		unlock, err := LockSSOSession(p.Session)
		if err != nil {
			return Identity{}, err
		}
		defer unlock()
	} else if options.ForceLogin || requireSession {
		return Identity{}, fmt.Errorf("profile %q has no named SSO session", profile)
	}
	identity, err := service.authenticate(ctx, profile, p, expected, environment, options, func() (Identity, error) {
		return verifyIdentity(ctx, p, expected, func() (Identity, error) { return check(ctx, profile, p) })
	})
	command := "asm login '" + strings.ReplaceAll(profile, "'", "'\"'\"'") + "'"
	if err != nil {
		return identity, fmt.Errorf("profile %q: %w", profile, IdentityRecovery(err, command))
	}
	return identity, nil
}

// VerifiedRoles discovers roles and verifies the session through its first role.
// Configure holds the SSO session lock across this call, selection and staged save.
func (service Service) VerifiedRoles(ctx context.Context, profile string, p cfg.Profile, expected string, environment []string, options Options) ([]Role, Identity, error) {
	var roles []Role
	identity, err := service.authenticate(ctx, profile, p, expected, environment, options, func() (Identity, error) {
		var err error
		roles, err = service.DiscoverRoles(ctx, p)
		if err != nil {
			return Identity{}, err
		}
		if err := ctx.Err(); err != nil {
			return Identity{}, err
		}
		if len(roles) == 0 {
			return Identity{}, errors.New("no accessible roles discovered; no configuration saved")
		}
		probe := p
		probe.AccountID, probe.Role = roles[0].AccountID, roles[0].Role
		return service.Verify(ctx, profile, probe, expected)
	})
	return roles, identity, err
}

// Verify checks a role and its expected identity without interactive login.
// The caller holds the session lock while using a named SSO session.
func (service Service) Verify(ctx context.Context, profile string, p cfg.Profile, expected string) (Identity, error) {
	return verifyIdentity(ctx, p, expected, func() (Identity, error) { return service.Check(ctx, profile, p) })
}

func verifyIdentity(ctx context.Context, p cfg.Profile, expected string, check func() (Identity, error)) (Identity, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}
	identity, err := check()
	if ctx.Err() != nil {
		return Identity{}, ctx.Err()
	}
	if err == nil {
		err = ValidateIdentity(p, expected, identity)
	}
	return identity, safeAuthenticationError(err)
}

// Both profile authentication and configuration use this login-once policy.
func (service Service) authenticate(ctx context.Context, profile string, p cfg.Profile, expected string, environment []string, options Options, check func() (Identity, error)) (identity Identity, result error) {
	defer func() { result = safeAuthenticationError(result) }()
	login := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := service.Login(ctx, profile, expected, environment)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}
	if options.ForceLogin {
		if err := login(); err != nil {
			return Identity{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}
	identity, err := check()
	if ctx.Err() != nil {
		return Identity{}, ctx.Err()
	}
	if err != nil && p.Session != "" && !options.NoLogin && !options.ForceLogin && errors.Is(err, ErrLoginRequired) {
		if err := login(); err != nil {
			return Identity{}, err
		}
		identity, err = check()
	}
	if ctx.Err() != nil {
		return Identity{}, ctx.Err()
	}
	return identity, err
}

func sessionLockPath(session string) (string, error) {
	root, err := cfg.Directory()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(session))
	return filepath.Join(root, "locks", hex.EncodeToString(hash[:])+".lock"), nil
}

// LockSSOSession acquires a nonblocking session lock; the caller must release it.
func LockSSOSession(session string) (func(), error) {
	path, err := sessionLockPath(session)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("SSO session %q is in use by another asm command", session)
	}
	return func() { file.Close() }, nil
}
