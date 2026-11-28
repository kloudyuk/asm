package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsoleBrowserHandoff(t *testing.T) {
	const signInURL = "https://example.invalid/?token=test-private-token"
	launcher := filepath.Join(t.TempDir(), "opener")
	t.Setenv("AWS_SESSION_TOKEN", "test-inherited-token")
	for _, fail := range []bool{false, true} {
		script := "#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = '" + signInURL + "' ] && [ -z \"$AWS_SESSION_TOKEN\" ] || exit 2\n"
		if fail {
			script += "printf '%s\\n' \"$1\" >&2\nexit 1\n"
		}
		if err := os.WriteFile(launcher, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		err := openConsole(context.Background(), launcher, signInURL)
		if (err != nil) != fail || (err != nil && strings.Contains(err.Error(), "test-private-token")) {
			t.Fatal("unexpected or unsafe browser launcher result")
		}
	}
}
