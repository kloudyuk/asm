package process

import (
	"os"
	"strings"
	"testing"
)

func TestCredentialOverridesAreRemoved(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "synthetic")
	t.Setenv("AWS_PROFILE", "wrong")
	env := strings.Join(SessionEnvironment("chosen"), "\n")
	if strings.Contains(env, "AWS_ACCESS_KEY_ID=") || strings.Contains(env, "AWS_PROFILE=wrong") || !strings.Contains(env, "AWS_PROFILE=chosen") {
		t.Fatal("credential override retained")
	}
	if os.Getenv("AWS_PROFILE") != "wrong" {
		t.Fatal("parent environment changed")
	}
}
