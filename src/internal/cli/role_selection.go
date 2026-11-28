package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"charm.land/huh/v2"

	authentication "asm/internal/auth"
	cfg "asm/internal/config"
)

var errSelectionCancelled = errors.New("selection cancelled")

type roleChoice struct {
	Role     authentication.Role
	Profiles []string
}

func roleChoices(doc *cfg.AWSDocument, roles []authentication.Role) ([]roleChoice, error) {
	choices := make([]roleChoice, 0, len(roles))
	for _, role := range roles {
		choice := roleChoice{Role: role}
		for _, name := range doc.Profiles() {
			section := "profile " + name
			if name == "default" {
				section = "default"
			}
			account, err := doc.Value(section, "sso_account_id")
			if err != nil {
				return nil, err
			}
			roleName, err := doc.Value(section, "sso_role_name")
			if err != nil {
				return nil, err
			}
			if account == role.AccountID && roleName == role.Role {
				choice.Profiles = append(choice.Profiles, name)
			}
		}
		choices = append(choices, choice)
	}
	return choices, nil
}

func defaultProfileName(doc *cfg.AWSDocument, prefs cfg.Preferences, p cfg.Profile, identity string, role authentication.Role) (string, error) {
	exact, err := doc.Bindings(p.Session, role.Binding())
	if err != nil {
		return "", err
	}
	if len(exact) == 1 && exact[0] != "default" {
		return exact[0], nil
	}
	candidates := []string{}
	for _, name := range doc.Profiles() {
		section := "profile " + name
		if name == "default" {
			continue
		}
		source, err := doc.Value(section, "sso_session")
		if err != nil {
			return "", err
		}
		pin := prefs.Sessions[source].ExpectedIdentity
		if pin != "" && !strings.EqualFold(pin, identity) {
			continue
		}
		same, err := cfg.SameSessionPortal(doc, source, p.StartURL, p.SSORegion)
		if err != nil {
			return "", err
		}
		if !same {
			continue
		}
		account, err := doc.Value(section, "sso_account_id")
		if err != nil {
			return "", err
		}
		roleName, err := doc.Value(section, "sso_role_name")
		if err != nil {
			return "", err
		}
		if account == role.AccountID && roleName == role.Role {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return suggestedProfile(role), nil
}

func roleSelectorForm(choices []roleChoice, selected *int) *huh.Form {
	labels := make([]string, 0, len(choices))
	for _, choice := range choices {
		label := fmt.Sprintf("%s | %s | %s", choice.Role.AccountName, choice.Role.AccountID, choice.Role.Role)
		if len(choice.Profiles) > 0 {
			label += " | profiles: " + strings.Join(choice.Profiles, ", ")
		}
		labels = append(labels, label)
	}
	return singleSelectorForm("Choose one account / role", labels, selected)
}

func selectRole(ctx context.Context, choices []roleChoice, input io.Reader, output io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if len(choices) == 0 {
		return -1, fmt.Errorf("no roles available")
	}
	selected := -1
	if err := runForm(ctx, roleSelectorForm(choices, &selected), input, output); err != nil {
		return -1, err
	}
	return selected, nil
}
