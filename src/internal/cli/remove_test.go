package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"asm/internal/auth"
	cfg "asm/internal/config"
	"asm/internal/testutil"
)

func removalFixture(t *testing.T) (configureDependencies, []byte, []byte) {
	t.Helper()
	testutil.AuthFixture(t)
	path := os.Getenv("AWS_CONFIG_FILE")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("aws_secret_access_key = synthetic-private-value\n\n[default]\nregion = eu-west-1\n\n[profile keep]\nregion = us-west-2\n")...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	preferences, err := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	return configureDependencies{fields: scriptedFields(), save: cfg.SaveConfiguration}, data, preferences
}

func TestRemoveProfileSavesExactlyOneBlockWithOneBackup(t *testing.T) {
	for _, mode := range []string{"named", "selected", "absent preferences", "malformed preferences"} {
		t.Run(mode, func(t *testing.T) {
			deps, before, prefsBefore := removalFixture(t)
			if mode == "absent preferences" {
				if err := os.Remove(os.Getenv("ASM_CONFIG_FILE")); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "malformed preferences" {
				prefsBefore = []byte("intentionally: [invalid yaml")
				if err := os.WriteFile(os.Getenv("ASM_CONFIG_FILE"), prefsBefore, 0600); err != nil {
					t.Fatal(err)
				}
			}
			name := "example-prod"
			if mode == "selected" {
				name = ""
				deps.fields.one = func(_ context.Context, title string, options []string, initial int, _ io.Reader, _ io.Writer) (int, error) {
					if title != "Choose a profile to remove" || len(options) != 2 || initial != -1 || !strings.Contains(options[0], "example-prod") || !strings.Contains(options[0], "123456789012") {
						t.Fatal("unexpected removal selector")
					}
					for _, label := range options {
						if strings.Contains(label, "default") {
							t.Fatal("default offered for removal")
						}
					}
					return 0, nil
				}
			}
			var output bytes.Buffer
			if err := removeProfile(context.Background(), name, strings.NewReader("YeS\n"), &output, deps); err != nil {
				t.Fatal(err)
			}
			oldDoc, _ := cfg.ParseAWSConfig(before)
			doc, err := cfg.LoadAWSDocument()
			if err != nil || doc.HasProfile("example-prod") {
				t.Fatal("profile was not removed")
			}
			for _, section := range []string{"sso-session admin", "default", "profile keep"} {
				if !bytes.Equal(doc.SectionBytes(section), oldDoc.SectionBytes(section)) {
					t.Fatal("unselected AWS block changed")
				}
			}
			backup, err := os.ReadFile(os.Getenv("AWS_CONFIG_FILE") + ".asm-backup")
			if err != nil || !bytes.Equal(backup, before) {
				t.Fatal("previous config was not backed up")
			}
			prefsAfter, err := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if mode == "absent preferences" {
				if !os.IsNotExist(err) {
					t.Fatal("removal created an absent preferences file")
				}
			} else if err != nil || !bytes.Equal(prefsBefore, prefsAfter) {
				t.Fatal("removal changed asm preferences")
			}
			if _, err := os.Stat(os.Getenv("ASM_CONFIG_FILE") + ".asm-backup"); !os.IsNotExist(err) {
				t.Fatal("unchanged preferences were backed up")
			}
			if !strings.Contains(output.String(), "Removed profile") || strings.Count(output.String(), "? (y/n)") != 1 || strings.Contains(output.String(), "synthetic-private-value") {
				t.Fatal("missing confirmation, result or unsafe preview")
			}
		})
	}
}

func TestRemoveProfileCancellationAndFailureLeaveFilesUnchanged(t *testing.T) {
	for _, mode := range []string{"no", "default no", "cancel selector", "cancel confirmation", "context cancelled", "save error"} {
		t.Run(mode, func(t *testing.T) {
			deps, before, prefsBefore := removalFixture(t)
			name, input := "example-prod", "no\n"
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "default no":
				input = "\n"
			case "cancel selector":
				name = ""
				deps.fields.one = func(context.Context, string, []string, int, io.Reader, io.Writer) (int, error) {
					return -1, errSelectionCancelled
				}
			case "cancel confirmation":
				deps.fields.text = func(context.Context, string, string, func(string) error, io.Reader, io.Writer) (string, error) {
					return "", errSelectionCancelled
				}
			case "context cancelled":
				deps.fields.text = func(context.Context, string, string, func(string) error, io.Reader, io.Writer) (string, error) {
					cancel()
					return "yes", nil
				}
			case "save error":
				input = "y\n"
				deps.save = func(cfg.FileSnapshot, cfg.FileSnapshot, []byte, []byte) ([]string, error) {
					return nil, errors.New("injected save failure")
				}
			}
			err := removeProfile(ctx, name, strings.NewReader(input), io.Discard, deps)
			if (err != nil) != (mode == "context cancelled" || mode == "save error") {
				t.Fatalf("unexpected removal result: %v", err)
			}
			after, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			prefsAfter, _ := os.ReadFile(os.Getenv("ASM_CONFIG_FILE"))
			if !bytes.Equal(before, after) || !bytes.Equal(prefsBefore, prefsAfter) {
				t.Fatal("cancelled/failed removal changed files")
			}
		})
	}
}

func TestRemoveProfileRechecksConcurrentEditsAndUsesConfigureLock(t *testing.T) {
	for _, mode := range []string{"AWS edited", "preferences edited", "credentials referenced", "locked"} {
		t.Run(mode, func(t *testing.T) {
			deps, before, _ := removalFixture(t)
			want := before
			if mode == "locked" {
				unlock, err := cfg.LockConfiguration()
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
				if err := configure(context.Background(), configureOptions{}, nil, io.Discard, deps); err == nil {
					t.Fatal("configure ignored configuration lock")
				}
			} else {
				deps.fields.text = func(context.Context, string, string, func(string) error, io.Reader, io.Writer) (string, error) {
					path, content := os.Getenv("AWS_CONFIG_FILE"), append(append([]byte(nil), before...), []byte("# external edit\n")...)
					if mode == "preferences edited" {
						path = os.Getenv("ASM_CONFIG_FILE")
						content = []byte("# external preferences edit\n")
					}
					if mode == "credentials referenced" {
						path = os.Getenv("AWS_SHARED_CREDENTIALS_FILE")
						content = []byte("[new-dependent]\nsource_profile = example-prod\n")
					}
					if mode == "AWS edited" {
						want = content
					}
					if err := os.WriteFile(path, content, 0600); err != nil {
						t.Fatal(err)
					}
					return "y", nil
				}
			}
			if err := removeProfile(context.Background(), "example-prod", nil, io.Discard, deps); err == nil {
				t.Fatal("concurrent change was ignored")
			}
			after, _ := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
			if !bytes.Equal(after, want) {
				t.Fatal("removal overwrote a concurrent edit")
			}
		})
	}
}

func TestRemoveCommandCompletionAndEmptyInventory(t *testing.T) {
	deps, _, _ := removalFixture(t)
	var output bytes.Buffer
	root := newRoot(strings.NewReader("n\n"), &output, &output, auth.Service{}, deps, defaultShellDependencies(), versionInfo{})
	root.SetArgs([]string{"__complete", "remove", ""})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "example-prod") || strings.Contains(output.String(), "default") {
		t.Fatal("invalid removal completion")
	}
	for _, args := range [][]string{{"remove", "default"}, {"remove", "missing"}, {"remove", ""}, {"remove", "one", "two"}} {
		root := newRoot(nil, io.Discard, io.Discard, auth.Service{}, deps, defaultShellDependencies(), versionInfo{})
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatalf("invalid removal accepted: %v", args)
		}
	}
	if err := os.WriteFile(os.Getenv("AWS_CONFIG_FILE"), []byte("[default]\nregion = eu-west-1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := removeProfile(context.Background(), "", nil, &output, configureDependencies{}); err != nil || !strings.Contains(output.String(), "No removable profiles") {
		t.Fatalf("unexpected empty inventory result: %v", err)
	}
	files, _ := filepath.Glob(os.Getenv("AWS_CONFIG_FILE") + ".asm-backup*")
	if len(files) != 0 {
		t.Fatal("no-op removal created backups")
	}
}

// TestRemovePTYHelper runs only under the external synthetic terminal harness.
func TestRemovePTYHelper(t *testing.T) {
	if os.Getenv("ASM_REMOVE_PTY") != "1" {
		return
	}
	_, before, _ := removalFixture(t)
	if os.Getenv("ASM_REMOVE_BLOCKED") == "1" {
		before = append(before, []byte("[profile dependent]\nsource_profile = example-prod\n")...)
		if err := os.WriteFile(os.Getenv("AWS_CONFIG_FILE"), before, 0600); err != nil {
			t.Fatal(err)
		}
	}
	deps := configureDependencies{fields: defaultPromptFields(), save: cfg.SaveConfiguration}
	root := newRoot(os.Stdin, os.Stdout, os.Stderr, auth.Service{}, deps, defaultShellDependencies(), versionInfo{})
	args := []string{"remove"}
	if os.Getenv("ASM_REMOVE_NAMED") == "1" {
		args = append(args, "example-prod")
	}
	root.SetArgs(args)
	status := execute(root, false)
	if status != 0 && !(status == 1 && os.Getenv("ASM_REMOVE_BLOCKED") == "1") {
		t.Fatalf("unexpected CLI status %d", status)
	}
	after, err := os.ReadFile(os.Getenv("AWS_CONFIG_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ASM_REMOVE_EXPECT_REMOVED") == "1" {
		doc, err := cfg.LoadAWSDocument()
		if err != nil || doc.HasProfile("example-prod") {
			t.Fatal("confirmed removal failed")
		}
		println("PTY_REMOVED=true")
	} else {
		if !bytes.Equal(before, after) {
			t.Fatal("cancelled or blocked removal changed config")
		}
		println("PTY_UNCHANGED=true")
	}
}
