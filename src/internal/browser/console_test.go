package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const syntheticConsoleURL = "https://signin.aws.amazon.com/federation?Action=login&SigninToken=test-private-token"

type consoleReport struct {
	Directory string
	PID       int
}

func TestConsoleWindowsOutliveCallerAndRemainIsolated(t *testing.T) {
	bin := t.TempDir()
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASM_TEST_BINARY", binary)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AWS_SESSION_TOKEN", "test-inherited-token")
	worker := filepath.Join(bin, "worker")
	files := map[string]string{
		"worker":        "#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = __console-browser ] || exit 9\nexport ASM_TEST_WORKER=1\nexec \"$ASM_TEST_BINARY\" -test.run='^TestConsoleWorkerHelper$'\n",
		"google-chrome": "#!/bin/sh\nexport ASM_TEST_PEER=1\nexec \"$ASM_TEST_BINARY\" -test.run='^TestConsolePeerHelper$' -- \"$@\"\n",
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	type launch struct {
		report            consoleReport
		closed, workerPID string
	}
	var launches []launch
	defer func() {
		for _, launch := range launches {
			_ = os.WriteFile(launch.closed, nil, 0600)
			data, _ := os.ReadFile(launch.workerPID)
			var pid int
			if _, err := fmt.Sscanf(string(data), "%d", &pid); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGTERM)
			}
		}
	}()
	for _, mode := range []string{"window close", "quit"} {
		home := t.TempDir()
		report := filepath.Join(home, "report")
		closed := filepath.Join(home, "closed")
		owner := filepath.Join(home, "owner")
		t.Setenv("ASM_TEST_REPORT", report)
		t.Setenv("ASM_TEST_CLOSED", closed)
		t.Setenv("ASM_TEST_OWNER", owner)
		t.Setenv("ASM_TEST_MODE", mode)
		t.Setenv("ASM_TEST_WORKER_EXECUTABLE", worker)
		// A separate caller exits immediately after OpenConsole returns. Cleanup
		// must remain alive in the detached owner, with no inherited terminal pipes.
		caller := exec.Command(binary, "-test.run=^TestConsoleLaunchHelper$")
		caller.Env = append(os.Environ(), "ASM_TEST_LAUNCH=1")
		done := make(chan error, 1)
		go func() { done <- caller.Run() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal("Console caller failed")
			}
		case <-time.After(5 * time.Second):
			_ = caller.Process.Kill()
			t.Fatal("Console did not return promptly")
		}
		data, err := os.ReadFile(report)
		var got consoleReport
		if err != nil || json.Unmarshal(data, &got) != nil {
			t.Fatal("missing synthetic browser report")
		}
		launches = append(launches, launch{got, closed, owner})
		info, err := os.Stat(got.Directory)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatal("browser directory is not private or did not outlive caller")
		}
		if err := syscall.Kill(got.PID, 0); err != nil {
			t.Fatal("browser stopped when caller exited")
		}
	}
	first, second := launches[0], launches[1]
	if first.report.Directory == second.report.Directory {
		t.Fatal("Console windows share a data directory")
	}
	if err := os.WriteFile(filepath.Join(first.report.Directory, "cookie"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(second.report.Directory, "cookie")); !os.IsNotExist(err) {
		t.Fatal("Console windows share cookies")
	}
	if err := os.WriteFile(first.closed, nil, 0600); err != nil {
		t.Fatal(err)
	}
	awaitConsoleCleanup(t, first.report.Directory)
	if _, err := os.Stat(second.report.Directory); err != nil {
		t.Fatal("closing one Console stopped another")
	}
	if err := os.WriteFile(second.closed, nil, 0600); err != nil {
		t.Fatal(err)
	}
	awaitConsoleCleanup(t, second.report.Directory)

	// CDP setup failures may include private text. Only a fixed safe startup
	// error is allowed through the helper acknowledgement.
	t.Setenv("ASM_TEST_MODE", "reject")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := openConsole(ctx, worker, syntheticConsoleURL); err == nil || strings.Contains(err.Error(), "test-private-token") {
		t.Fatal("unsafe or missing startup failure")
	}
	t.Setenv("ASM_TEST_MODE", "stall")
	ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := openConsole(ctx, worker, syntheticConsoleURL); err != context.DeadlineExceeded {
		t.Fatal("startup cancellation was lost")
	}
	entries, err := os.ReadDir(temp)
	if err != nil || len(entries) != 0 {
		t.Fatal("browser data retained after close, failure or cancellation")
	}
}

func awaitConsoleCleanup(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("Console temporary directory was not removed")
}

func TestConsoleLaunchHelper(t *testing.T) {
	if os.Getenv("ASM_TEST_LAUNCH") != "1" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := openConsole(ctx, os.Getenv("ASM_TEST_WORKER_EXECUTABLE"), syntheticConsoleURL); err != nil {
		t.Fatal("isolated Console startup failed")
	}
}

func TestConsoleWorkerHelper(t *testing.T) {
	if os.Getenv("ASM_TEST_WORKER") != "1" {
		return
	}
	if err := os.WriteFile(os.Getenv("ASM_TEST_OWNER"), []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// Expected failed/cancelled launches are reported only through the startup
	// pipe; do not emit their synthetic private browser diagnostics.
	_ = RunConsoleWorker(ctx, os.Stdin, os.NewFile(3, "console-startup"))
}

func TestConsolePeerHelper(t *testing.T) {
	if os.Getenv("ASM_TEST_PEER") != "1" {
		return
	}
	var directory string
	for _, arg := range os.Args {
		if strings.Contains(arg, "test-private-token") {
			t.Fatal("Console URL exposed in browser arguments")
		}
		if strings.HasPrefix(arg, "--user-data-dir=") {
			directory = strings.TrimPrefix(arg, "--user-data-dir=")
		}
	}
	args := strings.Join(os.Args, " ")
	if directory == "" || !strings.Contains(args, "--incognito") || !strings.Contains(args, "--no-first-run") || !strings.Contains(args, "--remote-debugging-pipe") || os.Getenv("AWS_SESSION_TOKEN") != "" {
		t.Fatal("missing browser isolation or leaked AWS credentials")
	}
	input := os.NewFile(3, "browser-read")
	output := os.NewFile(4, "browser-write")
	defer input.Close()
	defer output.Close()
	reader := bufio.NewReader(input)
	created := false
	for {
		data, err := reader.ReadBytes(0)
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatal("synthetic browser pipe failed")
		}
		var request struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(data[:len(data)-1], &request) != nil {
			t.Fatal("bad browser request")
		}
		response := map[string]any{"id": request.ID}
		if os.Getenv("ASM_TEST_MODE") == "reject" {
			response["error"] = map[string]any{"code": -1, "message": "test-private-token"}
		} else if os.Getenv("ASM_TEST_MODE") == "stall" {
			time.Sleep(time.Minute)
			return
		} else {
			switch request.Method {
			case "Target.getTargets":
				id := "initial"
				if created {
					id = "console"
				}
				browserContext := "startup-unmanaged"
				if created {
					browserContext = "owned"
				}
				pages := []map[string]string{{"targetId": id, "type": "page", "browserContextId": browserContext}}
				if _, err := os.Stat(os.Getenv("ASM_TEST_CLOSED")); created && err == nil {
					if os.Getenv("ASM_TEST_MODE") == "quit" {
						return
					}
					pages = []map[string]string{{"targetId": "unrelated", "type": "page", "browserContextId": "other"}}
				}
				response["result"] = map[string]any{"targetInfos": pages}
			case "Target.createBrowserContext":
				var params struct {
					Dispose bool `json:"disposeOnDetach"`
				}
				if json.Unmarshal(request.Params, &params) != nil || !params.Dispose {
					t.Fatal("Console context is not disposable")
				}
				response["result"] = map[string]string{"browserContextId": "owned"}
			case "Target.createTarget":
				var params struct {
					URL       string `json:"url"`
					Context   string `json:"browserContextId"`
					NewWindow bool   `json:"newWindow"`
				}
				if json.Unmarshal(request.Params, &params) != nil || params.URL != syntheticConsoleURL || params.Context != "owned" || !params.NewWindow {
					t.Fatal("Console navigation lost identity or isolation")
				}
				created = true
				response["result"] = map[string]string{"targetId": "console"}
			case "Target.closeTarget":
				response["result"] = map[string]bool{"success": true}
				report, _ := json.Marshal(consoleReport{directory, os.Getpid()})
				if err := os.WriteFile(os.Getenv("ASM_TEST_REPORT"), report, 0600); err != nil {
					t.Fatal(err)
				}
			default:
				t.Fatal("unexpected Console browser command")
			}
		}
		encoded, _ := json.Marshal(response)
		if _, err := output.Write(append(encoded, 0)); err != nil {
			return
		}
	}
}

func TestConsoleRejectsInvalidURLsWithoutStartingAProcess(t *testing.T) {
	for _, raw := range []string{"", "https://example.invalid/?token=test-private-token", "http://signin.aws.amazon.com/federation?Action=login&SigninToken=test-private-token", strings.Repeat("x", maxConsoleURL+1)} {
		if err := openConsole(context.Background(), "/must-not-start", raw); err == nil || strings.Contains(err.Error(), "test-private-token") {
			t.Fatal("invalid Console URL accepted or disclosed")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := openConsole(ctx, "/must-not-start", syntheticConsoleURL); err != context.Canceled {
		t.Fatal("pre-cancelled Console started")
	}
}
