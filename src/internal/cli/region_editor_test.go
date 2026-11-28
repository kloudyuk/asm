package cli

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

func controlKey(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: code, Mod: tea.ModCtrl})
}

func TestRegionSelectAllIncludesOnlyRegionValues(t *testing.T) {
	regions := []string{"ap-southeast-1", "eu-west-1"}
	selected := []string{}
	addMore := false
	form := regionEditorForm("Regions", regions, &selected, &addMore)
	form.Init()
	selectorUpdate(form, controlKey('a'))
	if !reflect.DeepEqual(selected, regions) || addMore {
		t.Fatal("Select all selected an action or omitted a region")
	}
	selectorUpdate(form, controlKey('a'))
	if len(selected) != 0 || addMore {
		t.Fatal("Select none activated Add regions")
	}
	selectorUpdate(form, controlKey('a'))
	selectorUpdate(form, selectorCode(tea.KeyEnter))
	if form.State != huh.StateCompleted || addMore || !reflect.DeepEqual(selected, regions) {
		t.Fatal("confirming Select all activated Add regions")
	}
}

func TestAddRegionShortcutPreservesSelection(t *testing.T) {
	for _, mode := range []string{"selected", "empty", "filtered"} {
		t.Run(mode, func(t *testing.T) {
			regions := []string{"ap-southeast-1", "eu-west-1"}
			selected := []string{"eu-west-1"}
			if mode == "empty" {
				selected = nil
			}
			want := append([]string(nil), selected...)
			addMore := false
			form := regionEditorForm("Regions", regions, &selected, &addMore)
			form.Init()
			if mode == "filtered" {
				selectorUpdate(form, selectorKey('/'))
				for _, r := range "no-matching-region" {
					selectorUpdate(form, selectorKey(r))
				}
			}
			key := regionEditorShortcut(&addMore, controlKey('r'))
			selectorUpdate(form, key)
			if form.State != huh.StateCompleted || !addMore || strings.Join(selected, ",") != strings.Join(want, ",") {
				t.Fatal("Add regions did not preserve selection or work while filtering")
			}
		})
	}
}

func TestProfileRegionPromptsExplainDefault(t *testing.T) {
	prompt := prompter{ctx: context.Background(), in: strings.NewReader(""), out: io.Discard, fields: promptFields{
		one: func(_ context.Context, title string, options []string, _ int, _ io.Reader, _ io.Writer) (int, error) {
			if title != "Choose the default AWS region for this profile" || options[len(options)-1] != "+ Enter another default region…" {
				t.Fatal("profile region selector did not explain default")
			}
			return len(options) - 1, nil
		},
		text: func(_ context.Context, title, initial string, _ func(string) error, _ io.Reader, _ io.Writer) (string, error) {
			if title != "Default AWS region for this profile" || initial != "" {
				t.Fatal("custom profile region did not explain default or invented a default")
			}
			return "us-east-1", nil
		},
	}}
	if region, err := configureProfileRegion([]string{"eu-west-1"}, prompt); err != nil || region != "us-east-1" {
		t.Fatal("custom default region was not used")
	}
}
