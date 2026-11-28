package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	cfg "asm/internal/config"
)

const selectionHelp = "↑/↓ navigate • / filter • Enter select • Esc/Ctrl+C cancel"

// regionSelection keeps an editor action separate from selected region values.
type regionSelection struct {
	Regions []string
	AddMore bool
}

type promptFields struct {
	text func(context.Context, string, string, func(string) error, io.Reader, io.Writer) (string, error)
	one  func(context.Context, string, []string, int, io.Reader, io.Writer) (int, error)
	many func(context.Context, string, []string, []string, io.Reader, io.Writer) (regionSelection, error)
}

func defaultPromptFields() promptFields {
	return promptFields{text: inputText, one: selectOne, many: selectMany}
}

type prompter struct {
	ctx    context.Context
	in     io.Reader
	out    io.Writer
	fields promptFields
}

func (p prompter) text(label, initial string, validate func(string) error) (string, error) {
	return p.fields.text(p.ctx, label, initial, validate, p.in, p.out)
}
func (p prompter) one(label string, options []string, initial int) (int, error) {
	selected, err := p.fields.one(p.ctx, label, options, initial, p.in, p.out)
	if err != nil {
		return -1, err
	}
	if selected < 0 || selected >= len(options) {
		return -1, fmt.Errorf("%s: no valid option selected", label)
	}
	return selected, nil
}
func (p prompter) many(label string, options, selected []string) (regionSelection, error) {
	return p.fields.many(p.ctx, label, options, selected, p.in, p.out)
}
func (p prompter) confirm() (bool, error) {
	answer, err := p.text("Save AWS configuration and asm preferences? (y/n)", "n", func(value string) error {
		switch strings.ToLower(value) {
		case "y", "yes", "n", "no":
			return nil
		}
		return errors.New("Enter y/yes or n/no")
	})
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), err
}

func formFor(fields ...huh.Field) *huh.Form {
	keys := huh.NewDefaultKeyMap()
	keys.Quit.SetKeys("esc", "ctrl+c")
	return huh.NewForm(huh.NewGroup(fields...)).WithKeyMap(keys)
}
func singleSelectorForm(title string, labels []string, selected *int) *huh.Form {
	options := make([]huh.Option[int], 0, len(labels))
	for index, label := range labels {
		options = append(options, huh.NewOption(label, index))
	}
	return formFor(huh.NewSelect[int]().Title(title).Description(selectionHelp).Options(options...).Value(selected).Height(12))
}
func runForm(ctx context.Context, form *huh.Form, input io.Reader, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := form.WithInput(input).WithOutput(output).RunWithContext(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, huh.ErrUserAborted) {
		return errSelectionCancelled
	}
	return err
}
func selectOne(ctx context.Context, title string, options []string, initial int, input io.Reader, output io.Writer) (int, error) {
	if len(options) == 0 {
		return -1, errors.New("no choices available")
	}
	selected := initial
	if err := runForm(ctx, singleSelectorForm(title, options, &selected), input, output); err != nil {
		return -1, err
	}
	return selected, nil
}
func textForm(label, initial string, value *string, validate func(string) error) *huh.Form {
	return formFor(huh.NewInput().Title(label).Description("Enter continue • Esc/Ctrl+C cancel").Placeholder(initial).Value(value).Validate(func(value string) error {
		value = strings.TrimSpace(value)
		if value == "" {
			value = initial
		}
		return validate(value)
	}))
}
func inputText(ctx context.Context, label, initial string, validate func(string) error, input io.Reader, output io.Writer) (string, error) {
	value := ""
	if err := runForm(ctx, textForm(label, initial, &value, validate), input, output); err != nil {
		return "", err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		value = initial
	}
	return value, nil
}
func regionEditorShortcut(addMore *bool, msg tea.Msg) tea.Msg {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "ctrl+r" {
		*addMore = true
		// Use huh's public field-progression message so this also works while
		// filtering, when the field's normal Enter/submit binding is disabled.
		return huh.NextField()
	}
	return msg
}
func regionEditorForm(title string, labels []string, selected *[]string, addMore *bool) *huh.Form {
	options := make([]huh.Option[string], 0, len(labels))
	for _, label := range labels {
		options = append(options, huh.NewOption(label, label))
	}
	field := huh.NewMultiSelect[string]().Title(title).
		Description("Space toggle • Ctrl+A all/none • Ctrl+R add regions\n↑/↓ navigate • / filter • Enter continue • Esc/Ctrl+C cancel").
		Options(options...).Value(selected).Height(12).Validate(func(values []string) error {
		if len(values) == 0 && !*addMore {
			return errors.New("Select at least one region, or press Ctrl+R to add regions")
		}
		return nil
	})
	return formFor(field).WithProgramOptions(tea.WithFilter(func(_ tea.Model, msg tea.Msg) tea.Msg {
		return regionEditorShortcut(addMore, msg)
	}))
}
func selectMany(ctx context.Context, title string, options, initial []string, input io.Reader, output io.Writer) (regionSelection, error) {
	result := regionSelection{Regions: append([]string(nil), initial...)}
	if err := runForm(ctx, regionEditorForm(title, options, &result.Regions, &result.AddMore), input, output); err != nil {
		return regionSelection{}, err
	}
	return result, nil
}
func validateIdentity(value string) error {
	if !validConfigureIdentity(value) {
		return errors.New("Enter a username without spaces, slashes or control characters")
	}
	return nil
}
func validateStartURL(value string) error {
	if !cfg.ValidStartURL(value) {
		return errors.New("Enter an HTTPS AWS start URL without credentials or query parameters")
	}
	return nil
}
func validateRegion(value string) error {
	if !cfg.ValidRegion(value) {
		return errors.New("Enter a valid AWS region name")
	}
	return nil
}
func validateProfileName(value string) error {
	if !cfg.ValidName(value) || value == "default" {
		return errors.New("Use a name starting with a letter or number, containing letters, numbers, . _ @ + or -; default is reserved")
	}
	return nil
}
