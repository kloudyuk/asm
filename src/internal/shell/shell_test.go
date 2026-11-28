package shell

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChildShellLoadsLoginAliases(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is unavailable")
	}
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		".profile":      ". \"$HOME/shared.bashrc\"\n",
		"shared.bashrc": `alias k='"$HOME/bin/kubectl"'` + "\n",
		"bin/kubectl":   "#!/bin/sh\nprintf 'SYNTHETIC_KUBECTL=%s|%s|%s|%s|%s\\n' \"$AWS_PROFILE\" \"$AWS_REGION\" \"$AWS_DEFAULT_REGION\" \"$KUBECONFIG\" \"$*\"\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(home, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SHELL", bash)
	t.Setenv("KUBECONFIG", "synthetic-parent-config")
	environment := []string{
		"HOME=" + home,
		"PATH=" + bin + string(os.PathListSeparator) + "/usr/bin:/bin",
		"TERM=dumb",
		"AWS_PROFILE=synthetic-profile",
		"AWS_REGION=eu-west-1",
		"AWS_DEFAULT_REGION=eu-west-1",
		"KUBECONFIG=synthetic-child-config",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var output, stderr bytes.Buffer
	if err := Run(ctx, environment, strings.NewReader("k get pods\nexit\n"), &output, &stderr); err != nil {
		t.Fatalf("synthetic shell failed: %v\n%s", err, stderr.String())
	}
	want := "SYNTHETIC_KUBECTL=synthetic-profile|eu-west-1|eu-west-1|synthetic-child-config|get pods\n"
	if output.String() != want {
		t.Fatalf("login alias unavailable or child environment changed: %q", output.String())
	}
	if os.Getenv("KUBECONFIG") != "synthetic-parent-config" {
		t.Fatal("parent kubeconfig changed")
	}
}
