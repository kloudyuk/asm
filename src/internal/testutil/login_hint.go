package testutil

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type HintWireMessage struct {
	ID      int64           `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Session string          `json:"sessionId,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   any             `json:"error,omitempty"`
}

type HintReport struct {
	Methods         []string `json:"methods"`
	Identity        string   `json:"identity"`
	Preserved       bool     `json:"preserved"`
	ResumedOriginal bool     `json:"resumed_original"`
}

type HintRequest struct {
	URL, Method string
}

// A synthetic Chrome pipe peer. Only the five methods required for request
// interception are accepted; enabling DOM/Runtime/Network would fail the test.
func ServeHintPeer(reader io.Reader, writer io.Writer, request HintRequest, reject bool, finished func(HintReport)) error {
	input := bufio.NewReader(reader)
	write := func(value HintWireMessage) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_, err = writer.Write(append(data, 0))
		return err
	}
	var navigate *HintWireMessage
	var report HintReport
	for {
		data, err := input.ReadBytes(0)
		if err != nil {
			return err
		}
		var message HintWireMessage
		if err := json.Unmarshal(data[:len(data)-1], &message); err != nil {
			return err
		}
		report.Methods = append(report.Methods, message.Method)
		reply := HintWireMessage{ID: message.ID, Session: message.Session, Result: map[string]any{}}
		switch message.Method {
		case "Target.getTargets":
			reply.Result = map[string]any{"targetInfos": []map[string]string{
				{"targetId": "regular", "type": "page", "url": "about:blank"},
				{"targetId": "private", "type": "page", "url": "about:blank", "browserContextId": "private-context"},
			}}
		case "Target.attachToTarget":
			var params struct {
				ID      string `json:"targetId"`
				Flatten bool   `json:"flatten"`
			}
			if json.Unmarshal(message.Params, &params) != nil || params.ID != "private" || !params.Flatten {
				return errors.New("did not attach to the private tab")
			}
			reply.Result = map[string]string{"sessionId": "private-session"}
		case "Fetch.enable":
			var params struct {
				Patterns []map[string]string `json:"patterns"`
			}
			if json.Unmarshal(message.Params, &params) != nil || len(params.Patterns) != 1 || params.Patterns[0]["urlPattern"] != "https://login.microsoftonline.com/*/saml2*" || params.Patterns[0]["resourceType"] != "Document" || params.Patterns[0]["requestStage"] != "Request" {
				return errors.New("interception was not narrowly scoped")
			}
		case "Page.navigate":
			if len(report.Methods) < 4 || report.Methods[len(report.Methods)-2] != "Fetch.enable" {
				return errors.New("navigated before enabling interception")
			}
			navigate = &message
			params, _ := json.Marshal(map[string]any{"requestId": "saml", "resourceType": "Document", "request": map[string]string{"url": request.URL, "method": request.Method, "postData": "synthetic-private-body"}})
			if err := write(HintWireMessage{Method: "Fetch.requestPaused", Session: "private-session", Params: params}); err != nil {
				return err
			}
			continue // Delay navigation acknowledgement to exercise concurrent replies.
		case "Fetch.continueRequest":
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(message.Params, &fields); err != nil {
				return err
			}
			for key := range fields {
				if key != "requestId" && key != "url" {
					return errors.New("overrode request method, body or headers")
				}
			}
			var params struct {
				ID  string `json:"requestId"`
				URL string `json:"url"`
			}
			if json.Unmarshal(message.Params, &params) != nil || params.ID != "saml" || message.Session != "private-session" {
				return errors.New("continued the wrong request")
			}
			if reject && params.URL != "" {
				reply.Result = nil
				reply.Error = map[string]any{"code": -32602, "message": "synthetic rejected request containing private data"}
				if err := write(reply); err != nil {
					return err
				}
				continue
			}
			if params.URL == "" {
				report.ResumedOriginal = true
			} else {
				parsed, err := url.Parse(params.URL)
				if err != nil {
					return err
				}
				report.Identity = parsed.Query().Get("login_hint")
				report.Preserved = strings.HasPrefix(params.URL, request.URL)
			}
			if err := write(reply); err != nil {
				return err
			}
			if navigate == nil {
				return errors.New("continued before navigating")
			}
			if err := write(HintWireMessage{ID: navigate.ID, Session: navigate.Session, Result: map[string]string{"frameId": "synthetic-frame"}}); err != nil {
				return err
			}
			navigate = nil
			finished(report)
			continue
		default:
			return errors.New("unexpected browser protocol method")
		}
		if message.Method != "Target.getTargets" && message.Method != "Target.attachToTarget" && message.Session != "private-session" {
			return errors.New("browser command escaped the private session")
		}
		if err := write(reply); err != nil {
			return err
		}
	}
}

func FakeHintBrowser(t *testing.T) string {
	t.Helper()
	t.Setenv("ASM_TEST_HINT_HELPER", "1")
	t.Setenv("ASM_TEST_BINARY", os.Args[0])
	t.Setenv("ASM_TEST_HINT_REPORT", filepath.Join(t.TempDir(), "report.json"))
	return "#!/bin/sh\nexec \"$ASM_TEST_BINARY\" -test.run=^TestHintBrowserHelper$ -- \"$@\"\n"
}

func HintBrowserHelper(t *testing.T) {
	if os.Getenv("ASM_TEST_HINT_HELPER") != "1" {
		t.Skip("subprocess helper")
	}
	if !strings.Contains(strings.Join(os.Args, " "), "--remote-debugging-pipe") {
		t.Fatal("private pipe flag missing")
	}
	if err := os.WriteFile(os.Getenv("ASM_TEST_CHROME_LOG"), []byte(strings.Join(os.Args, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer := os.NewFile(3, "commands"), os.NewFile(4, "replies")
	defer reader.Close()
	defer writer.Close()
	err := ServeHintPeer(reader, writer, HintRequest{"https://login.microsoftonline.com/tenant/saml2", "POST"}, false, func(report HintReport) {
		data, _ := json.Marshal(report)
		if err := os.WriteFile(os.Getenv("ASM_TEST_HINT_REPORT"), data, 0600); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(os.Getenv("ASM_TEST_READY"), nil, 0600); err != nil {
			t.Error(err)
		}
	})
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}
