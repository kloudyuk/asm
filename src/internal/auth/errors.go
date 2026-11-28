package auth

import (
	"encoding/json"
	"errors"
	"time"
)

// SDK parsing errors may quote values read from SSO caches or responses. Apply
// the same policy at shared auth boundaries, before any command renders them.
func safeAuthenticationError(err error) error {
	var timestamp *time.ParseError
	var syntax *json.SyntaxError
	var field *json.UnmarshalTypeError
	if errors.As(err, &timestamp) || errors.As(err, &syntax) || errors.As(err, &field) {
		return errors.New("AWS authentication data could not be parsed")
	}
	return err
}
