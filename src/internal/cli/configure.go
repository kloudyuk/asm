package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
	proc "asm/internal/process"
)

type configureOptions struct {
	StartURL, SSORegion, ExpectedIdentity, Region string
	ForceLogin                                    bool
}

type configureDependencies struct {
	fields         promptFields
	auth           authentication.Service
	save           func(cfg.FileSnapshot, cfg.FileSnapshot, []byte, []byte) ([]string, error)
	selectRole     func(context.Context, []roleChoice, io.Reader, io.Writer) (int, error)
	selectIdentity func(context.Context, []string, io.Reader, io.Writer) (int, error)
}

func defaultConfigureDependencies() configureDependencies {
	return configureDependencies{
		fields:         defaultPromptFields(),
		auth:           authentication.NewService(),
		save:           cfg.SaveConfiguration,
		selectRole:     selectRole,
		selectIdentity: selectIdentity,
	}
}

func validConfigureIdentity(value string) bool {
	return cfg.ValidIdentity(value) && cfg.ValidName(value)
}

func suggestedProfile(role authentication.Role) string {
	name := strings.ToLower(role.AccountName + "-" + role.Role)
	name = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(name, "-")
	name = strings.Trim(name, "-")
	if name == "" {
		name = role.AccountID + "-role"
	}
	return name
}

func configure(ctx context.Context, options configureOptions, input io.Reader, output io.Writer, deps configureDependencies) (result error) {
	defer func() {
		if errors.Is(result, errSelectionCancelled) {
			fmt.Fprintln(output, "No configuration changes saved.")
			result = nil
		}
	}()
	if err := validateConfigureOptions(options); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := cfg.Directory()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, "configure.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("another asm configure is in progress")
	}
	awsPath, err := cfg.AWSConfigPath()
	if err != nil {
		return err
	}
	prefsPath, err := cfg.PreferencesPath()
	if err != nil {
		return err
	}
	awsFile, err := cfg.Snapshot(awsPath)
	if err != nil {
		return err
	}
	prefsFile, err := cfg.Snapshot(prefsPath)
	if err != nil {
		return err
	}
	doc, err := cfg.ParseAWSConfig(awsFile.Data)
	if err != nil {
		return err
	}
	prefs, err := cfg.LoadPreferences(prefsFile.Data)
	if err != nil {
		return err
	}
	prompt := prompter{ctx: ctx, in: input, out: output, fields: deps.fields}
	if options.ExpectedIdentity == "" {
		known := cfg.KnownIdentities(prefs)
		if len(known) > 0 {
			index, err := deps.selectIdentity(ctx, known, input, output)
			if errors.Is(err, errSelectionCancelled) {
				fmt.Fprintln(output, "No configuration changes saved.")
				return nil
			}
			if err != nil {
				return err
			}
			if index < 0 || index > len(known) {
				return errors.New("no valid identity selected")
			}
			if index < len(known) {
				options.ExpectedIdentity = known[index]
			}
		}
		if options.ExpectedIdentity == "" {
			options.ExpectedIdentity, err = prompt.text("Identity to sign in as", "", validateIdentity)
			if err != nil {
				return err
			}
		}
	}
	if !validConfigureIdentity(options.ExpectedIdentity) {
		return fmt.Errorf("invalid expected identity %q", options.ExpectedIdentity)
	}
	if err := configurePortal(&options, doc, prefs, prompt); err != nil {
		return err
	}
	sessionName, aliases, err := cfg.IdentitySession(doc, prefs, options.ExpectedIdentity, options.StartURL, options.SSORegion)
	if err != nil {
		return err
	}
	unlock, err := authentication.LockSSOSession(sessionName)
	if err != nil {
		return err
	}
	defer unlock()
	section := "sso-session " + sessionName
	scopes, err := doc.Value(section, "sso_registration_scopes")
	if err != nil {
		return err
	}
	for _, alias := range aliases {
		oldScopes, err := doc.Value("sso-session "+alias, "sso_registration_scopes")
		if err != nil {
			return err
		}
		for _, scope := range strings.FieldsFunc(oldScopes, func(c rune) bool { return c == ',' || c == ' ' || c == '\t' }) {
			present := false
			for _, existing := range strings.FieldsFunc(scopes, func(c rune) bool { return c == ',' || c == ' ' || c == '\t' }) {
				if scope == existing {
					present = true
				}
			}
			if !present {
				if scopes != "" {
					scopes += ","
				}
				scopes += scope
			}
		}
	}
	hasScope := false
	for _, scope := range strings.FieldsFunc(scopes, func(c rune) bool { return c == ',' || c == ' ' || c == '\t' }) {
		if scope == "sso:account:access" {
			hasScope = true
		}
	}
	if !hasScope {
		if scopes != "" {
			scopes += ","
		}
		scopes += "sso:account:access"
	}
	for _, pair := range [][2]string{{"sso_start_url", options.StartURL}, {"sso_region", options.SSORegion}, {"sso_registration_scopes", scopes}} {
		if err := doc.Set(section, pair[0], pair[1]); err != nil {
			return err
		}
	}
	// Login uses a temporary config so real AWS configuration stays staged.
	temporary, err := os.MkdirTemp("", "asm-configure-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	bootstrap := cfg.NewAWSDocument()
	for _, pair := range [][2]string{{"sso_start_url", options.StartURL}, {"sso_region", options.SSORegion}, {"sso_registration_scopes", scopes}} {
		if err := bootstrap.Set(section, pair[0], pair[1]); err != nil {
			return err
		}
	}
	if err := bootstrap.Set("profile asm-configure", "sso_session", sessionName); err != nil {
		return err
	}
	path := filepath.Join(temporary, "config")
	if err := os.WriteFile(path, bootstrap.Bytes(), 0600); err != nil {
		return err
	}
	environment := proc.WithEnvironment(proc.SessionEnvironment("asm-configure"), "AWS_CONFIG_FILE", path)
	fmt.Fprintln(output, "Checking AWS access and discovering roles...")
	session := cfg.Profile{Session: sessionName, StartURL: options.StartURL, SSORegion: options.SSORegion, Region: options.Region}
	recovery := "asm configure --force-login --expected-identity " + options.ExpectedIdentity
	roles, _, err := deps.auth.VerifiedRoles(ctx, "asm-configure", session, options.ExpectedIdentity, environment, authentication.Options{ForceLogin: options.ForceLogin})
	if err != nil {
		return authentication.IdentityRecovery(err, recovery)
	}
	fmt.Fprintf(output, "Verified identity: %s\n", options.ExpectedIdentity)
	choices, err := roleChoices(doc, roles)
	if err != nil {
		return err
	}
	index, err := deps.selectRole(ctx, choices, input, output)
	if errors.Is(err, errSelectionCancelled) {
		fmt.Fprintln(output, "No configuration changes saved.")
		return nil
	}
	if err != nil {
		return err
	}
	if index < 0 || index >= len(roles) {
		return fmt.Errorf("no valid role selected")
	}
	role := roles[index]
	if index != 0 {
		probe := session
		probe.AccountID = role.AccountID
		probe.Role = role.Role
		if _, err := deps.auth.Verify(ctx, "asm-configure", probe, options.ExpectedIdentity); err != nil {
			return authentication.IdentityRecovery(err, recovery)
		}
	}
	fmt.Fprintf(output, "Selected account %q (%s), role %q.\n", role.AccountName, role.AccountID, role.Role)
	regions, err := configureRegions(&prefs, doc, role.AccountID, prompt)
	if err != nil {
		return err
	}
	if options.Region == "" {
		options.Region, err = configureProfileRegion(regions, prompt)
		if err != nil {
			return err
		}
	}
	name, err := configureProfileName(doc, prefs, session, options.ExpectedIdentity, role, prompt)
	if err != nil {
		return err
	}
	if err := cfg.SharedCredentialsConflict(name); err != nil {
		return err
	}
	replacing := doc.HasProfile(name)
	if replacing {
		before, err := cfg.ProfileSummary(doc, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(output, "\nOverwrite ENTIRE profile %q.\nExisting binding: %s\nAll existing settings and comments in that block will be discarded.\n", name, before)
	} else {
		fmt.Fprintf(output, "\nCreate profile %q.\n", name)
	}
	block, err := cfg.GeneratedProfile(name, sessionName, role.Binding(), options.Region, doc.Newline())
	if err != nil {
		return err
	}
	if err := doc.ReplaceProfile(name, block); err != nil {
		return err
	}
	doc.SeparateSections()
	preference := prefs.Sessions[sessionName]
	preference.ExpectedIdentity = options.ExpectedIdentity
	preference.StartURL = cfg.NormalizePortal(options.StartURL)
	preference.SSORegion = options.SSORegion
	prefs.Sessions[sessionName] = preference
	prefsData, err := yaml.Marshal(prefs)
	if err != nil {
		return err
	}
	if err := cfg.ValidateCandidate(path, doc.Bytes(), doc.ProfileNames()); err != nil {
		return err
	}
	fmt.Fprintf(output, "\nSession %q: start URL %s; SSO region %s; identity %s\nComplete new profile block:\n%s", sessionName, options.StartURL, options.SSORegion, options.ExpectedIdentity, block)
	if len(prefs.Regions) > 0 {
		fmt.Fprintf(output, "Default regions: %s\n", strings.Join(prefs.Regions, ", "))
	}
	fmt.Fprintf(output, "Regions for account %s: %s\n", role.AccountID, strings.Join(regions, ", "))
	confirm, err := prompt.confirm()
	if err != nil {
		return err
	}
	if !confirm {
		fmt.Fprintln(output, "No configuration changes saved.")
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	unchanged := bytes.Equal(awsFile.Data, doc.Bytes()) && bytes.Equal(prefsFile.Data, prefsData)
	backups, err := deps.save(awsFile, prefsFile, doc.Bytes(), prefsData)
	for _, path := range backups {
		fmt.Fprintf(output, "Backup: %s\n", path)
	}
	if err != nil {
		return err
	}
	if unchanged {
		fmt.Fprintln(output, "Configuration is already up to date.")
		return nil
	}
	fmt.Fprintln(output, "Saved AWS configuration and asm preferences.")
	return nil
}
