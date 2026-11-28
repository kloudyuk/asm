package cli

import (
	"bytes"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"

	authentication "asm/internal/auth"
)

func TestResolveVersion(t *testing.T) {
	metadata := func(version, revision, modified string) *debug.BuildInfo {
		return &debug.BuildInfo{
			Main:     debug.Module{Version: version},
			Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: revision}, {Key: "vcs.modified", Value: modified}},
		}
	}
	for _, test := range []struct {
		name, version, commit string
		info                  *debug.BuildInfo
		want                  versionInfo
	}{
		{"no metadata", "", "", nil, versionInfo{"dev", "unknown"}},
		{"linker metadata", " v1.2.3 ", " abc123456789 ", nil, versionInfo{"v1.2.3", "abc1234"}},
		{"module release", "", "", metadata("v2.0.0", "123456789abc", "false"), versionInfo{"v2.0.0", "1234567"}},
		{"local dirty build", "", "", metadata("(devel)", "123456789abc", "true"), versionInfo{"dev", "1234567-dirty"}},
		{"linker precedence with dirty checkout", "v1.2.3", "abc123456789", metadata("v2.0.0", "123456789abc", "true"), versionInfo{"v1.2.3", "abc1234-dirty"}},
		{"explicit dirty commit", "dev", "abc1234-dirty", metadata("", "", "true"), versionInfo{"dev", "abc1234-dirty"}},
		{"short commit", "", "abc", nil, versionInfo{"dev", "abc"}},
		{"missing revision", "", "", metadata("(devel)", "", "true"), versionInfo{"dev", "unknown"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveVersion(test.info, test.version, test.commit); got != test.want {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestVersionCommandIsOfflineAndRejectsArguments(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "missing-aws-config"))
	t.Setenv("ASM_CONFIG_FILE", filepath.Join(t.TempDir(), "missing-asm-config"))
	var stdout, stderr bytes.Buffer
	root := newRoot(strings.NewReader(""), &stdout, &stderr, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{Version: "v1.2.3", Commit: "abc123456789"})
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^version: v1\.2\.3 \(abc1234(-dirty)?\)\n$`).MatchString(stdout.String()) || stderr.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	root = newRoot(strings.NewReader(""), &stdout, &stderr, authentication.Service{}, configureDependencies{}, defaultShellDependencies(), versionInfo{Version: "v1.2.3", Commit: "abc123456789"})
	root.SetArgs([]string{"version", "extra"})
	if err := root.Execute(); err == nil {
		t.Fatal("version accepted an unexpected positional argument")
	}
}
