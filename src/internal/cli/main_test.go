package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	authentication "asm/internal/auth"
	"asm/internal/testutil"
)

func TestCobraCommandsAndPflagOptions(t *testing.T) {
	testutil.AuthFixture(t)
	for _, args := range [][]string{{"--help"}, {"login", "--help"}, {"configure", "--help"}, {"list", "--help"}, {"example-prod", "--eks", "--help"}, {"completion", "bash"}} {
		var output bytes.Buffer
		root := newRoot(strings.NewReader(""), &output, &output, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if len(args) > 1 && args[0] == "configure" && (strings.Contains(output.String(), "--include-skipped") || strings.Contains(output.String(), "--session") || strings.Contains(output.String(), "--repair")) {
			t.Fatal("retired configuration flag still exposed")
		}
		if len(args) > 1 && args[0] == "login" && strings.Contains(output.String(), "--repair") {
			t.Fatal("redundant login flag still exposed")
		}
	}
	root := newRoot(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
	command, _, err := root.Find([]string{"configure"})
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Parse([]string{"--force-login", "--expected-identity", "admin@example.com"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := command.Flags().GetBool("force-login"); !got {
		t.Fatal("pflag boolean not parsed")
	}
	for _, args := range [][]string{{""}, {"login"}, {"eks"}, {"eks", "one", "two"}, {"status"}, {"status", "example-prod"}, {"shell"}, {"configure", "--unknown"}, {"configure", "--expected-identity="}, {"configure", "--session", "admin"}, {"configure", "--include-skipped"}, {"configure", "--repair"}, {"login", "--repair", "example-prod"}, {"--eks"}, {"--region", "eu-west-1"}, {"example-prod", "--all-regions"}, {"example-prod", "--region="}, {"example-prod", "--region", "not-a-region"}, {"example-prod", "--region", "eu-west-1,us-east-1"}} {
		root := newRoot(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatalf("accepted invalid command %v", args)
		}
	}
}

func TestListAndCompletionNeverAuthenticate(t *testing.T) {
	testutil.AuthFixture(t)
	var output bytes.Buffer
	root := newRoot(strings.NewReader(""), &output, &output, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
	root.SetArgs([]string{"list"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "example-prod") || !strings.Contains(output.String(), "123456789012") {
		t.Fatalf("output=%s", output.String())
	}
	for _, args := range [][]string{{"__complete", "login", "example-"}, {"__complete", "example-"}, {"__complete", "--eks", "example-"}} {
		output.Reset()
		root = newRoot(strings.NewReader(""), &output, &output, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), "example-prod") {
			t.Fatalf("%v completion missing", args)
		}
	}
}

func TestCommandFailuresAreClearlyReported(t *testing.T) {
	for _, color := range []bool{false, true} {
		var stdout, stderr bytes.Buffer
		root := newRoot(strings.NewReader(""), &stdout, &stderr, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
		root.SetArgs([]string{"configure", "--unknown"})
		if status := execute(root, color); status != 1 {
			t.Fatalf("status=%d", status)
		}
		want := "ERROR: unknown flag: --unknown\n"
		if color {
			want = "\x1b[31mERROR: unknown flag: --unknown\x1b[0m\n"
		}
		if stderr.String() != want || stdout.Len() != 0 {
			t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
		}
	}
}

func TestSuccessfulCommandHasNoErrorMessage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	root := newRoot(strings.NewReader(""), &stdout, &stderr, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{})
	root.SetArgs([]string{"--help"})
	if status := execute(root, true); status != 0 || stderr.Len() != 0 {
		t.Fatalf("status=%d stderr=%q", status, stderr.String())
	}
}

func TestErrorColorRequiresTerminal(t *testing.T) {
	if errorColorEnabled(&bytes.Buffer{}) {
		t.Fatal("enabled colour for buffer")
	}
	file, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if errorColorEnabled(file) {
		t.Fatal("enabled colour for redirected stderr")
	}
	t.Setenv("NO_COLOR", "1")
	if errorColorEnabled(os.Stderr) {
		t.Fatal("ignored NO_COLOR")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if errorColorEnabled(os.Stderr) {
		t.Fatal("ignored TERM=dumb")
	}
}
