package auth

import (
	"testing"
)

func TestOnlyAWSAuthorizationURLsAreOpened(t *testing.T) {
	for _, value := range []string{"https://oidc.eu-west-1.amazonaws.com/authorize?x=1", "https://oidc.eu-west-1.api.aws/authorize?x=1"} {
		if !isAWSAuthorizationURL(value) {
			t.Errorf("rejected %q", value)
		}
	}
	for _, value := range []string{"https://example.com/authorize", "http://oidc.eu-west-1.amazonaws.com/authorize", "https://oidc.eu-west-1.amazonaws.com.evil.com/authorize", "https://oidc.eu-west-1.amazonaws.com/not-authorize"} {
		if isAWSAuthorizationURL(value) {
			t.Errorf("accepted %q", value)
		}
	}
}
