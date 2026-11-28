package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
	proc "asm/internal/process"
)

type profileRow struct {
	values  []string
	session string
	check   string
}

func listProfiles(ctx context.Context, output io.Writer, check bool, auth authentication.Service) error {
	prefs, err := cfg.ReadPreferences()
	if err != nil {
		return err
	}
	doc, err := cfg.LoadAWSDocument()
	if err != nil {
		return err
	}
	rows := []profileRow{}
	for _, name := range doc.ProfileNames() {
		section := "profile " + name
		if name == "default" {
			section = "default"
		}
		row := profileRow{values: []string{name}}
		var account, profileRegion string
		for _, key := range []string{"sso_session", "sso_account_id", "sso_role_name", "region"} {
			value, err := doc.Value(section, key)
			if err != nil {
				return err
			}
			switch key {
			case "sso_session":
				row.session = value
			case "sso_account_id":
				account = value
			case "region":
				profileRegion = value
			}
			if value == "" {
				value = "-"
			}
			row.values = append(row.values, value)
		}
		regions, regionErr := prefs.RegionsFor(account, profileRegion)
		if regionErr != nil && !errors.Is(regionErr, cfg.ErrNoRegions) {
			return regionErr
		}
		row.values[4] = "-"
		if len(regions) > 0 {
			row.values[4] = strings.Join(regions, ",")
		}
		rows = append(rows, row)
	}
	var failures []error
	if check {
		for i := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			row := &rows[i]
			if row.session == "" {
				row.check = "not checked"
				continue
			}
			name := row.values[0]
			_, err := auth.Authenticate(ctx, name, proc.SessionEnvironment(name), authentication.Options{NoLogin: true})
			row.check = "verified"
			if err != nil {
				row.check = "failed"
				var mismatch *authentication.IdentityMismatchError
				switch {
				case errors.Is(err, authentication.ErrLoginRequired):
					row.check = "login required"
				case errors.As(err, &mismatch):
					row.check = "wrong identity"
				}
				failures = append(failures, fmt.Errorf("check %q: %w", name, err))
			}
		}
	}
	// Read after live checks, once per session, to reflect refreshes consistently.
	now := time.Now()
	tokens := map[string]authentication.TokenState{}
	writer := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	header := "PROFILE\tSESSION\tACCOUNT\tROLE\tREGIONS\tSSO TOKEN\tEXPIRES IN"
	if check {
		header += "\tCHECK"
	}
	if _, err := fmt.Fprintln(writer, header); err != nil {
		return err
	}
	for _, row := range rows {
		token := authentication.TokenState{State: "-"}
		if row.session != "" {
			var ok bool
			token, ok = tokens[row.session]
			if !ok {
				token = authentication.CachedSSOToken(row.session, now)
				tokens[row.session] = token
			}
		}
		values := append(row.values, token.State, token.Remaining(now))
		if check {
			values = append(values, row.check)
		}
		if _, err := fmt.Fprintln(writer, strings.Join(values, "\t")); err != nil {
			return err
		}
	}
	return errors.Join(writer.Flush(), errors.Join(failures...))
}
