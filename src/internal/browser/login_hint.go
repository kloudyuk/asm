package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	cfg "asm/internal/config"
)

// Append only the hint, leaving signed SAML query bytes and their order intact.
func microsoftLoginHint(raw, identity, method, resource string) (string, bool) {
	if (method != "GET" && method != "POST") || resource != "Document" || !cfg.ValidIdentity(identity) {
		return raw, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "login.microsoftonline.com") || u.User != nil {
		return raw, false
	}
	parts := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] != "saml2" {
		return raw, false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || query.Has("login_hint") {
		return raw, false
	}
	reload := query.Get("sso_reload") == "true"
	if (query.Has("sso_reload") && !reload) || (method == "GET" && query.Get("SAMLRequest") == "" && !reload) {
		return raw, false
	}
	base, fragment, hasFragment := strings.Cut(raw, "#")
	separator := "?"
	if strings.Contains(base, "?") {
		separator = "&"
		if strings.HasSuffix(base, "?") || strings.HasSuffix(base, "&") {
			separator = ""
		}
	}
	base += separator + "login_hint=" + url.QueryEscape(identity)
	if hasFragment {
		base += "#" + fragment
	}
	return base, true
}

func isSSOReload(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Query().Get("sso_reload") == "true"
}

// OpenSignIn opens an isolated window and attempts a Microsoft identity hint.
func OpenSignIn(ctx context.Context, authorizationURL, identity string) (*Browser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !cfg.ValidIdentity(identity) {
		return nil, errors.New("expected sign-in identity is missing or invalid")
	}
	browser, err := startDisposableBrowser("about:blank", true)
	if err == nil {
		browser.hints = newLoginHintClient(ctx, browser.pipe, identity)
		setup, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = browser.hints.start(setup, authorizationURL)
		cancel()
		if err == nil {
			return browser, nil
		}
		if cleanup := browser.Close(); cleanup != nil {
			return nil, cleanup
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	fmt.Fprintln(os.Stderr, "Microsoft sign-in hint unavailable; enter your identity manually.")
	return OpenDisposable(authorizationURL)
}

// This narrow CDP client uses chromedp's private-pipe transport without enabling
// DOM, Runtime, Network logging or a TCP debugger. It handles only our tab's
// SAML document requests. Protocol errors and payloads are never logged.
type loginHintClient struct {
	conn     chromedp.Transport
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	mu       sync.Mutex
	next     int64
	pending  map[int64]chan *cdproto.Message
	session  target.SessionID
	identity string
	handlers sync.WaitGroup
	warn     sync.Once
	initial  sync.Once
	reload   sync.Once
}

func newLoginHintClient(ctx context.Context, conn chromedp.Transport, identity string) *loginHintClient {
	ctx, cancel := context.WithCancel(ctx)
	client := &loginHintClient{conn: conn, ctx: ctx, cancel: cancel, done: make(chan struct{}), pending: map[int64]chan *cdproto.Message{}, identity: identity}
	go client.read()
	return client
}

func (client *loginHintClient) close() {
	client.cancel()
	client.conn.Close()
	<-client.done
	client.handlers.Wait()
}

func (client *loginHintClient) read() {
	defer close(client.done)
	for {
		message := new(cdproto.Message)
		if err := client.conn.Read(client.ctx, message); err != nil {
			return
		}
		client.mu.Lock()
		reply := client.pending[message.ID]
		if message.ID != 0 {
			delete(client.pending, message.ID)
		}
		session := client.session
		client.mu.Unlock()
		if message.ID != 0 {
			if reply != nil {
				reply <- message
			}
		} else if string(message.Method) == "Fetch.requestPaused" && session != "" && message.SessionID == session {
			client.handlers.Add(1)
			go func() { defer client.handlers.Done(); client.resume(message) }()
		}
	}
}

func (client *loginHintClient) call(ctx context.Context, session target.SessionID, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(params)
	if err != nil {
		return errors.New("invalid browser command")
	}
	reply := make(chan *cdproto.Message, 1)
	client.mu.Lock()
	client.next++
	id := client.next
	client.pending[id] = reply
	client.mu.Unlock()
	defer func() { client.mu.Lock(); delete(client.pending, id); client.mu.Unlock() }()
	if err := client.conn.Write(ctx, &cdproto.Message{ID: id, SessionID: session, Method: cdproto.MethodType(method), Params: data}); err != nil {
		return errors.New("browser connection unavailable")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-client.done:
		return errors.New("browser connection closed")
	case message := <-reply:
		if message.Error != nil {
			return errors.New("browser command rejected")
		}
		if result != nil && json.Unmarshal(message.Result, result) != nil {
			return errors.New("invalid browser response")
		}
		return nil
	}
}

func (client *loginHintClient) start(ctx context.Context, authorizationURL string) error {
	var session target.SessionID
	for session == "" {
		var targets struct {
			Infos []struct {
				ID      string `json:"targetId"`
				Type    string `json:"type"`
				URL     string `json:"url"`
				Context string `json:"browserContextId"`
			} `json:"targetInfos"`
		}
		if err := client.call(ctx, "", "Target.getTargets", struct{}{}, &targets); err != nil {
			return err
		}
		for _, info := range targets.Infos {
			if info.Type != "page" || info.URL != "about:blank" || info.Context == "" {
				continue
			}
			var attached struct {
				Session target.SessionID `json:"sessionId"`
			}
			if err := client.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": info.ID, "flatten": true}, &attached); err != nil {
				return err
			}
			session = attached.Session
			break
		}
		if session == "" {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	client.mu.Lock()
	client.session = session
	client.mu.Unlock()
	patterns := []map[string]string{{"urlPattern": "https://login.microsoftonline.com/*/saml2*", "resourceType": "Document", "requestStage": "Request"}}
	if err := client.call(ctx, session, "Fetch.enable", map[string]any{"patterns": patterns}, nil); err != nil {
		return err
	}
	// Navigation can wait on AWS/Microsoft network responses. Do not apply the
	// short local setup timeout to it or reopen the browser on a slow redirect.
	client.handlers.Add(1)
	go func() {
		defer client.handlers.Done()
		var navigation struct {
			Error string `json:"errorText"`
		}
		err := client.call(client.ctx, session, "Page.navigate", map[string]string{"url": authorizationURL}, &navigation)
		if client.ctx.Err() == nil && (err != nil || navigation.Error != "") {
			client.warn.Do(func() { fmt.Fprintln(os.Stderr, "Could not navigate to AWS sign-in; cancel and retry the command.") })
		}
	}()
	return nil
}

func (client *loginHintClient) resume(message *cdproto.Message) {
	var event struct {
		ID      string `json:"requestId"`
		Type    string `json:"resourceType"`
		Request struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
	}
	if json.Unmarshal(message.Params, &event) != nil || event.ID == "" {
		ctx, cancel := context.WithTimeout(client.ctx, 3*time.Second)
		defer cancel()
		_ = client.call(ctx, message.SessionID, "Fetch.disable", struct{}{}, nil)
		client.warn.Do(func() { fmt.Fprintln(os.Stderr, "Microsoft sign-in hint unavailable; enter your identity manually.") })
		return
	}
	params := map[string]string{"requestId": event.ID}
	// Microsoft may reload its sign-in page after the initial SAML POST. Carry
	// the hint through at most one such reload, without inspecting bodies or
	// changing subsequent submissions in either navigation category.
	rewritten, changed := event.Request.URL, false
	reload := isSSOReload(event.Request.URL)
	applyHint := func() {
		rewritten, changed = microsoftLoginHint(event.Request.URL, client.identity, event.Request.Method, event.Type)
	}
	if reload {
		client.reload.Do(applyHint)
	} else {
		client.initial.Do(applyHint)
	}
	if changed {
		params["url"] = rewritten
	}
	ctx, cancel := context.WithTimeout(client.ctx, 3*time.Second)
	err := client.call(ctx, message.SessionID, "Fetch.continueRequest", params, nil)
	cancel()
	if err == nil {
		return
	}
	if client.ctx.Err() != nil {
		return
	}
	client.warn.Do(func() { fmt.Fprintln(os.Stderr, "Microsoft sign-in hint unavailable; enter your identity manually.") })
	// If rewriting was rejected, retry the original request. Disabling Fetch
	// as a last resort releases interception so manual sign-in can continue.
	ctx, cancel = context.WithTimeout(client.ctx, 3*time.Second)
	defer cancel()
	delete(params, "url")
	if err := client.call(ctx, message.SessionID, "Fetch.continueRequest", params, nil); err != nil {
		_ = client.call(ctx, message.SessionID, "Fetch.disable", struct{}{}, nil)
	}
}
