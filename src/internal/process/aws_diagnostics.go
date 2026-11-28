package process

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
)

// AWSDiagnostics captures a bounded stderr prefix and exposes only known AWS
// service codes, never raw messages, request IDs, URLs or other contents.
type AWSDiagnostics struct{ buffer bytes.Buffer }

func (buffer *AWSDiagnostics) Write(data []byte) (int, error) {
	length := len(data)
	if remaining := 16*1024 - buffer.buffer.Len(); remaining > 0 {
		_, _ = buffer.buffer.Write(data[:min(length, remaining)])
	}
	return length, nil
}

var awsErrorCodePattern = regexp.MustCompile(`An error occurred \(([A-Za-z0-9_.-]{1,80})\) when calling`)

func safeAWSErrorCode(stderr string) string {
	code := ""
	if matches := awsErrorCodePattern.FindStringSubmatch(stderr); len(matches) == 2 {
		code = matches[1]
	} else {
		var response struct {
			Code  string
			Error struct{ Code string }
		}
		if json.Unmarshal([]byte(stderr), &response) == nil {
			code = response.Error.Code
			if code == "" {
				code = response.Code
			}
		}
	}
	switch code {
	case "AccessDenied", "AccessDeniedException", "UnauthorizedOperation", "UnauthorizedException",
		"AuthFailure", "ExpiredToken", "ExpiredTokenException", "InvalidClientTokenId", "UnrecognizedClientException",
		"InvalidSignatureException", "SignatureDoesNotMatch", "RequestExpired", "OptInRequired", "RegionDisabledException",
		"ResourceNotFoundException", "Throttling", "ThrottlingException", "TooManyRequestsException",
		"ServiceUnavailable", "ServiceUnavailableException", "InternalFailure", "InternalServerError", "InvalidParameterException":
		return code
	}
	return ""
}

// Failure returns a safe CLI failure without exposing captured diagnostic text.
func (buffer *AWSDiagnostics) Failure(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if code := safeAWSErrorCode(buffer.buffer.String()); code != "" {
			return fmt.Errorf("AWS CLI failed (%s; %s)", code, exit.ProcessState)
		}
		return fmt.Errorf("AWS CLI failed (%s)", exit.ProcessState)
	}
	return errors.New("could not start AWS CLI; ensure aws is on PATH")
}
