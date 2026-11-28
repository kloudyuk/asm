package process

import (
	"io"
	"strings"
	"testing"
)

type readerOnly struct{ io.Reader }

func TestAWSDiagnosticPrivacyAndBoundedCapture(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"An error occurred (AccessDeniedException) when calling the ListClusters operation: private-message", "AccessDeniedException"},
		{`{"Error":{"Code":"UnauthorizedOperation","Message":"private-message"}}`, "UnauthorizedOperation"},
		{"An error occurred (private-secret) when calling the ListClusters operation: private-message", ""},
		{"private-provider-error", ""},
	} {
		if got := safeAWSErrorCode(test.input); got != test.want {
			t.Fatalf("unexpected extracted code %q", got)
		}
	}
	var buffer AWSDiagnostics
	data := strings.Repeat("x", 100000)
	if count, err := io.Copy(&buffer, readerOnly{strings.NewReader(data)}); err != nil || count != int64(len(data)) || buffer.buffer.Len() != 16*1024 {
		t.Fatal("stderr capture is not bounded")
	}
}
