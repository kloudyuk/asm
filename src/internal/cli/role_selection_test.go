package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	authentication "asm/internal/auth"
)

func selectorTestChoices() []roleChoice {
	return []roleChoice{
		{Role: authentication.Role{AccountID: "111111111111", AccountName: "Development", Role: "Developer"}, Profiles: []string{"dev"}},
		{Role: authentication.Role{AccountID: "222222222222", AccountName: "Production", Role: "ReadOnly"}},
	}
}

func selectorKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}) }

func selectorCode(code rune) tea.KeyPressMsg { return tea.KeyPressMsg(tea.Key{Code: code}) }

func selectorUpdate(form *huh.Form, message tea.Msg) {
	model, command := form.Update(message)
	if key, ok := message.(tea.KeyPressMsg); ok && key.Code != tea.KeyEnter {
		return
	}
	for i := 0; command != nil && i < 6; i++ {
		model, command = model.Update(command())
	}
}

func TestSelectorNavigationAndFilteringChooseOneRole(t *testing.T) {
	for _, mode := range []string{"arrows", "filter"} {
		t.Run(mode, func(t *testing.T) {
			selected := -1
			form := roleSelectorForm(selectorTestChoices(), &selected).WithWidth(100)
			form.Init()
			if form.State != huh.StateNormal {
				t.Fatal("selection committed before confirmation")
			}
			if !strings.Contains(form.View(), "111111111111") || !strings.Contains(form.View(), "profiles: dev") {
				t.Fatal("account/profile metadata missing")
			}
			if mode == "arrows" {
				selectorUpdate(form, selectorCode(tea.KeyDown))
			} else {
				selectorUpdate(form, selectorKey('/'))
				for _, r := range "ReadOnly" {
					selectorUpdate(form, selectorKey(r))
				}
			}
			if form.State != huh.StateNormal {
				t.Fatal("navigation committed selection")
			}
			selectorUpdate(form, selectorCode(tea.KeyEnter))
			if selected != 1 || form.State != huh.StateCompleted {
				t.Fatalf("selected=%d state=%v", selected, form.State)
			}
		})
	}
}

func TestSelectorEscapeCancelsEvenWhileFiltering(t *testing.T) {
	selected := -1
	form := roleSelectorForm(selectorTestChoices(), &selected)
	form.Init()
	selectorUpdate(form, selectorKey('/'))
	selectorUpdate(form, selectorCode(tea.KeyEscape))
	if form.State != huh.StateAborted {
		t.Fatal("Escape did not cancel")
	}
}

// This helper runs only when explicitly invoked by the synthetic PTY check.
// It never loads AWS configuration or performs authentication.
func TestSelectorPTYHelper(t *testing.T) {
	if os.Getenv("ASM_SELECTOR_PTY_TEST") != "1" {
		t.Skip("explicit synthetic PTY helper")
	}
	selected, err := selectRole(context.Background(), selectorTestChoices(), os.Stdin, os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("SELECTED=%d\n", selected)
	prompt := prompter{ctx: context.Background(), in: os.Stdin, out: os.Stdout, fields: defaultPromptFields()}
	name, err := prompt.text("Profile", "", validateProfileName)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("PROFILE=%s\n", name)
}

func TestSelectorRefusesEmptyChoices(t *testing.T) {
	if _, err := selectRole(context.Background(), nil, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("empty list accepted")
	}
}
