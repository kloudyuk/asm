package browser

import (
	"context"
	"errors"
	"io"
	"net/url"
	"time"

	"github.com/chromedp/chromedp"
)

const maxConsoleURL = 64 * 1024

func validConsoleURL(raw string) bool {
	if len(raw) > maxConsoleURL {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host == "signin.aws.amazon.com" && parsed.User == nil && parsed.Path == "/federation" && parsed.Fragment == "" && parsed.Query().Get("Action") == "login" && parsed.Query().Get("SigninToken") != ""
}

type consoleTarget struct {
	ID      string `json:"targetId"`
	Type    string `json:"type"`
	Context string `json:"browserContextId"`
}

func consoleTargets(ctx context.Context, client *chromedp.Browser) ([]consoleTarget, error) {
	var response struct {
		Infos []consoleTarget `json:"targetInfos"`
	}
	err := client.Call(ctx, "Target.getTargets", struct{}{}, &response)
	return response.Infos, err
}

// RunConsoleWorker owns a single Console instance until its final private tab
// closes. It never logs protocol data, URLs, SDK responses or browser stderr.
func RunConsoleWorker(ctx context.Context, input io.Reader, ready io.WriteCloser) (result error) {
	acknowledged := false
	defer func() {
		if !acknowledged {
			_, _ = ready.Write([]byte{'0'})
		}
		_ = ready.Close()
	}()
	data, err := io.ReadAll(io.LimitReader(input, maxConsoleURL+1))
	if err != nil || !validConsoleURL(string(data)) {
		return errors.New("invalid Console startup request")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	window, err := startDisposableBrowser("about:blank", true)
	if err != nil {
		return errors.New("could not start isolated Console browser")
	}
	defer func() { result = errors.Join(result, window.Close()) }()
	lifetime, stop := context.WithCancel(ctx)
	defer stop()
	silent := func(string, ...any) {}
	client, err := chromedp.NewBrowserTransport(lifetime, window.pipe, chromedp.WithBrowserLogf(silent), chromedp.WithBrowserErrorf(silent))
	if err != nil {
		return errors.New("Console browser control unavailable")
	}
	startup, cancel := context.WithTimeout(lifetime, 10*time.Second)
	defer cancel()
	var initial consoleTarget
	for initial.ID == "" {
		targets, err := consoleTargets(startup, client)
		if err != nil {
			return errors.New("Console browser startup failed")
		}
		for _, target := range targets {
			if target.Type == "page" && target.Context != "" {
				initial = target
				break
			}
		}
		if initial.ID == "" {
			select {
			case <-startup.Done():
				return startup.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	// Startup Incognito contexts are not registered with DevTools' context
	// manager. Create an explicit private context for the Console, then remove
	// the startup blank tab. Never put the federation URL on Chrome's argv.
	var owned struct {
		ID string `json:"browserContextId"`
	}
	if err := client.Call(startup, "Target.createBrowserContext", map[string]bool{"disposeOnDetach": true}, &owned); err != nil || owned.ID == "" {
		return errors.New("could not create isolated Console context")
	}
	var created struct {
		ID string `json:"targetId"`
	}
	if err := client.Call(startup, "Target.createTarget", map[string]any{"url": string(data), "browserContextId": owned.ID, "newWindow": true}, &created); err != nil || created.ID == "" {
		return errors.New("could not open Console tab")
	}
	var closed struct {
		Success bool `json:"success"`
	}
	if err := client.Call(startup, "Target.closeTarget", map[string]string{"targetId": initial.ID}, &closed); err != nil || !closed.Success {
		return errors.New("could not finish Console browser startup")
	}
	if _, err := ready.Write([]byte{'1'}); err != nil {
		return errors.New("Console caller disconnected during startup")
	}
	acknowledged = true
	ready.Close()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-window.Done():
			return nil
		case <-client.LostConnection:
			return nil
		case <-ticker.C:
			query, cancel := context.WithTimeout(lifetime, 3*time.Second)
			targets, err := consoleTargets(query, client)
			cancel()
			if err != nil {
				return errors.New("Console browser control lost")
			}
			pages := false
			for _, target := range targets {
				if target.Type == "page" && target.Context == owned.ID {
					pages = true
					break
				}
			}
			if !pages {
				return nil
			}
		}
	}
}
