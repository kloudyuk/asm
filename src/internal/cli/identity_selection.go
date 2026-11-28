package cli

import (
	"context"
	"errors"
	"io"

	"charm.land/huh/v2"
)

func identitySelectorForm(identities []string, selected *int) *huh.Form {
	labels := append([]string(nil), identities...)
	labels = append(labels, "+ Add a new identity…")
	return singleSelectorForm("Choose an identity", labels, selected)
}

func selectIdentity(ctx context.Context, identities []string, input io.Reader, output io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if len(identities) == 0 {
		return -1, errors.New("no known identities available")
	}
	selected := -1
	if err := runForm(ctx, identitySelectorForm(identities, &selected), input, output); err != nil {
		return -1, err
	}
	return selected, nil
}
