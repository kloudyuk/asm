package auth

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	signin "asm/internal/browser"
	proc "asm/internal/process"
	"asm/internal/testutil"
)

func TestAWSLoginSuppliesExpectedIdentityHintAndCleansUp(t *testing.T) {
	chrome := testutil.FakeHintBrowser(t)
	temporary, _ := testutil.FakeLoginCommands(t, `#!/bin/sh
printf '%s\n' 'https://oidc.eu-west-1.amazonaws.com/authorize?synthetic=1'
until [ -f "$ASM_TEST_READY" ]; do sleep 0.01; done
touch "$ASM_TEST_TOKEN"
`, chrome)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := os.CreateTemp(t.TempDir(), "login-output")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	originalOut, originalErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = output, output
	defer func() { os.Stdout, os.Stderr = originalOut, originalErr }()
	if err := runAWSLogin(ctx, "example-prod", "admin@example.com", proc.SessionEnvironment("example-prod"), signin.OpenSignIn); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	printed, err := io.ReadAll(output)
	if err != nil {
		t.Fatal(err)
	}
	want := "Opened a disposable Incognito sign-in window for admin@example.com; it will close automatically.\n"
	if string(printed) != want {
		t.Fatal("successful sign-in emitted unexpected diagnostic output")
	}
	data, err := os.ReadFile(os.Getenv("ASM_TEST_HINT_REPORT"))
	if err != nil {
		t.Fatal(err)
	}
	var report testutil.HintReport
	if json.Unmarshal(data, &report) != nil || report.Identity != "admin@example.com" || !report.Preserved {
		t.Fatal("expected identity did not reach Microsoft request")
	}
	entries, err := os.ReadDir(temporary)
	if err != nil || len(entries) != 0 {
		t.Fatal("browser temporary data retained")
	}
	if _, err := os.Stat(os.Getenv("ASM_TEST_TOKEN")); err != nil {
		t.Fatal("AWS token did not survive browser cleanup")
	}
}

func TestHintBrowserHelper(t *testing.T) { testutil.HintBrowserHelper(t) }
