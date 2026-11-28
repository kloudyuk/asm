package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
)

// Wizard policy tests provide answers by value; keyboard behavior is covered
// separately through huh model tests and synthetic terminal checks.
func scriptedFields() promptFields {
	pending := ""
	hasPending := false
	read := func(input io.Reader) (string, error) {
		var result strings.Builder
		buffer := make([]byte, 1)
		for {
			_, err := io.ReadFull(input, buffer)
			if err != nil {
				return "", err
			}
			if buffer[0] == '\n' {
				return strings.TrimSpace(result.String()), nil
			}
			result.WriteByte(buffer[0])
		}
	}
	return promptFields{
		text: func(ctx context.Context, label, initial string, validate func(string) error, input io.Reader, output io.Writer) (string, error) {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			for {
				if initial != "" {
					fmt.Fprintf(output, "%s [%s]: ", label, initial)
				} else {
					fmt.Fprintf(output, "%s: ", label)
				}
				value, err := "", error(nil)
				if hasPending {
					value = pending
					hasPending = false
				} else {
					value, err = read(input)
				}
				if err != nil {
					return "", err
				}
				if value == "" {
					value = initial
				}
				if err := validate(value); err != nil {
					fmt.Fprintln(output, err)
					continue
				}
				return value, nil
			}
		},
		one: func(ctx context.Context, title string, options []string, initial int, input io.Reader, output io.Writer) (int, error) {
			if ctx.Err() != nil {
				return -1, ctx.Err()
			}
			fmt.Fprintln(output, title)
			if title == "Choose a profile to configure" {
				value, err := read(input)
				if err != nil {
					return -1, err
				}
				if value == "" && initial >= 0 {
					return initial, nil
				}
				for index, label := range options {
					if strings.HasPrefix(label, value+" | ") {
						return index, nil
					}
				}
				pending, hasPending = value, true
				return len(options) - 1, nil
			}
			return 0, nil
		},
		many: func(ctx context.Context, title string, options, selected []string, _ io.Reader, output io.Writer) (regionSelection, error) {
			if ctx.Err() != nil {
				return regionSelection{}, ctx.Err()
			}
			fmt.Fprintln(output, title)
			if len(selected) > 0 {
				return regionSelection{Regions: append([]string(nil), selected...)}, nil
			}
			return regionSelection{Regions: []string{options[0]}}, nil
		},
	}
}
