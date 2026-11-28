package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/chromedp"

	"asm/internal/testutil"
)

const syntheticSAML = "https://login.microsoftonline.com/tenant/saml2?SAMLRequest=a%2Bb%2Fc%3D&RelayState=x%20y&SigAlg=synthetic&Signature=z%2bz%3D"

func TestMicrosoftLoginHintPreservesSAMLAndScope(t *testing.T) {
	for _, test := range []struct {
		name, raw, method, resource, identity string
		change                                bool
	}{
		{"signed request", syntheticSAML, "GET", "Document", "Admin+Ops@example.com", true},
		{"fragment", syntheticSAML + "#keep", "GET", "Document", "user@example.com", true},
		{"existing hint", syntheticSAML + "&login_hint=existing%40example.com", "GET", "Document", "user@example.com", false},
		{"empty existing hint", syntheticSAML + "&login_hint=", "GET", "Document", "user@example.com", false},
		{"encoded hint key", syntheticSAML + "&login%5fhint=existing", "GET", "Document", "user@example.com", false},
		{"other host", strings.Replace(syntheticSAML, "login.microsoftonline.com", "example.com", 1), "GET", "Document", "user@example.com", false},
		{"host suffix", strings.Replace(syntheticSAML, "login.microsoftonline.com", "login.microsoftonline.com.evil.test", 1), "GET", "Document", "user@example.com", false},
		{"userinfo", strings.Replace(syntheticSAML, "https://", "https://user@", 1), "GET", "Document", "user@example.com", false},
		{"http", strings.Replace(syntheticSAML, "https://", "http://", 1), "GET", "Document", "user@example.com", false},
		{"port", strings.Replace(syntheticSAML, ".com/", ".com:8443/", 1), "GET", "Document", "user@example.com", false},
		{"other endpoint", strings.Replace(syntheticSAML, "/saml2?", "/login?", 1), "GET", "Document", "user@example.com", false},
		{"endpoint suffix", strings.Replace(syntheticSAML, "/saml2?", "/saml2/other?", 1), "GET", "Document", "user@example.com", false},
		{"no SAML request", "https://login.microsoftonline.com/tenant/saml2?state=keep", "GET", "Document", "user@example.com", false},
		{"invalid query", syntheticSAML + "&bad=%zz", "GET", "Document", "user@example.com", false},
		{"POST with query", syntheticSAML, "POST", "Document", "user@example.com", true},
		{"POST reload", "https://login.microsoftonline.com/tenant/saml2?sso_reload=true", "POST", "Document", "user@example.com", true},
		{"GET reload", "https://login.microsoftonline.com/tenant/saml2?sso_reload=true", "GET", "Document", "user@example.com", true},
		{"false reload", "https://login.microsoftonline.com/tenant/saml2?sso_reload=false", "GET", "Document", "user@example.com", false},
		{"empty reload", "https://login.microsoftonline.com/tenant/saml2?sso_reload=", "GET", "Document", "user@example.com", false},
		{"POST other host", "https://example.com/tenant/saml2", "POST", "Document", "user@example.com", false},
		{"POST existing hint", "https://login.microsoftonline.com/tenant/saml2?login_hint=existing", "POST", "Document", "user@example.com", false},
		{"DELETE", syntheticSAML, "DELETE", "Document", "user@example.com", false},
		{"subresource", syntheticSAML, "GET", "XHR", "user@example.com", false},
		{"missing identity", syntheticSAML, "GET", "Document", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, changed := microsoftLoginHint(test.raw, test.identity, test.method, test.resource)
			if changed != test.change {
				t.Fatalf("changed=%v", changed)
			}
			if !changed {
				if got != test.raw {
					t.Fatal("untargeted URL changed")
				}
				return
			}
			before, fragment, hasFragment := strings.Cut(test.raw, "#")
			want := before + "&login_hint=" + url.QueryEscape(test.identity)
			if hasFragment {
				want += "#" + fragment
			}
			if got != want {
				t.Fatal("existing signed query bytes changed")
			}
			parsed, _ := url.Parse(got)
			if parsed.Query().Get("login_hint") != test.identity {
				t.Fatal("identity was not correctly escaped")
			}
		})
	}
}

func TestLoginHintPrivatePipeProtocol(t *testing.T) {
	for _, test := range []struct {
		name, raw, method string
		reject, hint      bool
	}{
		{"hint accepted", syntheticSAML, "GET", false, true},
		{"hint rejected", syntheticSAML, "GET", true, false},
		{"SAML POST", "https://login.microsoftonline.com/private-tenant/saml2?RelayState=private-relay", "POST", false, true},
		{"SAML POST without query", "https://login.microsoftonline.com/private-tenant/saml2", "POST", false, true},
		{"SAML POST hint rejected", "https://login.microsoftonline.com/private-tenant/saml2", "POST", true, false},
		{"reload GET", "https://login.microsoftonline.com/private-tenant/saml2?sso_reload=true", "GET", false, true},
		{"reload POST", "https://login.microsoftonline.com/private-tenant/saml2?sso_reload=true", "POST", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			parent, child := net.Pipe()
			defer child.Close()
			reports := make(chan testutil.HintReport, 1)
			peerDone := make(chan error, 1)
			go func() {
				peerDone <- testutil.ServeHintPeer(child, child, testutil.HintRequest{URL: test.raw, Method: test.method}, test.reject, func(report testutil.HintReport) { reports <- report })
			}()
			client := newLoginHintClient(context.Background(), chromedp.NewPipeConn(parent, parent), "admin@example.com")
			defer client.close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := client.start(ctx, "https://oidc.eu-west-1.amazonaws.com/authorize?synthetic=1"); err != nil {
				t.Fatal(err)
			}
			select {
			case report := <-reports:
				if !test.hint {
					if !report.ResumedOriginal || report.Identity != "" {
						t.Fatal("did not resume the original request")
					}
				} else if report.Identity != "admin@example.com" || !report.Preserved {
					t.Fatal("hint did not preserve the SAML request")
				}
			case err := <-peerDone:
				t.Fatalf("synthetic peer: %v", err)
			case <-ctx.Done():
				t.Fatal("request was not resumed")
			}
		})
	}
}

func TestLoginHintSetupFallbackCleansControlledAttempt(t *testing.T) {
	chrome := "#!/bin/sh\ncase \" $* \" in *' --remote-debugging-pipe '*) exit 0;; esac\n" + strings.TrimPrefix(testutil.FakeBrowser, "#!/bin/sh\n")
	temporary, log := testutil.FakeLoginCommands(t, "#!/bin/sh\nexit 90\n", chrome)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	browser, err := OpenSignIn(ctx, "https://oidc.eu-west-1.amazonaws.com/authorize?synthetic=1", "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	defer browser.Close()
	testutil.WaitForFile(t, log)
	data, err := os.ReadFile(log)
	if err != nil || strings.Contains(string(data), "--remote-debugging-pipe") || !strings.Contains(string(data), "https://oidc.eu-west-1.amazonaws.com/authorize?") {
		t.Fatal("fallback did not open the original authorization URL normally")
	}
	entries, err := os.ReadDir(temporary)
	if err != nil || len(entries) != 1 {
		t.Fatal("controlled attempt was not cleaned up")
	}
	if err := browser.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(temporary)
	if err != nil || len(entries) != 0 {
		t.Fatal("fallback browser data retained")
	}
}

func TestMicrosoftLoginHintPOSTURLSeparators(t *testing.T) {
	const endpoint = "https://login.microsoftonline.com/tenant/saml2"
	for _, test := range []struct{ raw, want string }{
		{endpoint, endpoint + "?login_hint=user%40example.com"},
		{endpoint + "?", endpoint + "?login_hint=user%40example.com"},
		{endpoint + "#keep", endpoint + "?login_hint=user%40example.com#keep"},
		{endpoint + "?RelayState=x%20y&", endpoint + "?RelayState=x%20y&login_hint=user%40example.com"},
	} {
		got, changed := microsoftLoginHint(test.raw, "user@example.com", "POST", "Document")
		if !changed || got != test.want {
			t.Fatal("POST hint did not preserve the URL and use the correct separator")
		}
	}
}

func TestLoginHintBoundsInitialAndReloadChanges(t *testing.T) {
	parent, child := net.Pipe()
	defer child.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client := newLoginHintClient(ctx, chromedp.NewPipeConn(parent, parent), "admin@example.com")
	defer client.close()
	requestIDs := []string{"initial", "reload", "submission", "later-reload"}
	peerDone := make(chan error, 1)
	go func() {
		peerDone <- func() error {
			input := bufio.NewReader(child)
			for attempt := range requestIDs {
				data, err := input.ReadBytes(0)
				if err != nil {
					return err
				}
				var message testutil.HintWireMessage
				if err := json.Unmarshal(data[:len(data)-1], &message); err != nil {
					return err
				}
				var fields map[string]string
				if err := json.Unmarshal(message.Params, &fields); err != nil {
					return err
				}
				if message.Method != "Fetch.continueRequest" || fields["requestId"] != requestIDs[attempt] {
					return errors.New("unexpected request continuation")
				}
				if attempt == 0 {
					if len(fields) != 2 || fields["url"] != "https://login.microsoftonline.com/tenant/saml2?login_hint=admin%40example.com" {
						return errors.New("initial navigation did not receive only a URL hint")
					}
				} else if attempt == 1 {
					if len(fields) != 2 || fields["url"] != "https://login.microsoftonline.com/tenant/saml2?sso_reload=true&login_hint=admin%40example.com" {
						return errors.New("reload did not receive only a URL hint")
					}
				} else if len(fields) != 1 {
					return errors.New("later submission was modified")
				}
				reply, _ := json.Marshal(testutil.HintWireMessage{ID: message.ID, Session: message.Session, Result: map[string]any{}})
				if _, err := child.Write(append(reply, 0)); err != nil {
					return err
				}
			}
			return nil
		}()
	}()
	for attempt := range requestIDs {
		endpoint := "https://login.microsoftonline.com/tenant/saml2"
		if attempt%2 == 1 {
			endpoint += "?sso_reload=true"
		}
		params, _ := json.Marshal(map[string]any{
			"requestId": requestIDs[attempt], "resourceType": "Document",
			"request": map[string]string{"url": endpoint, "method": "POST", "postData": "synthetic-private-body"},
		})
		client.resume(&cdproto.Message{SessionID: "private-session", Params: params})
	}
	if err := <-peerDone; err != nil {
		t.Fatal(err)
	}
}
