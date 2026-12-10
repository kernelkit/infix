package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
)

// fakePingServer answers the RPCs of a ping session and delivers events
// on the stream once the session is started.  A non-zero startStatus has
// start-reachability fail with it.
func fakePingServer(t *testing.T, events string, startStatus int) (*httptest.Server, *map[string]any) {
	t.Helper()
	var input map[string]any
	started := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "admin" || pass != "secret" {
			t.Errorf("credentials not forwarded on %s: %q %q %v", r.URL.Path, user, pass, ok)
		}
		switch r.URL.Path {
		case "/operations/ietf-subscribed-notifications:establish-subscription":
			io.WriteString(w, `{"ietf-subscribed-notifications:output":{"id":1,`+ //nolint:errcheck
				`"ietf-restconf-subscribed-notifications:uri":"https://device/streams/subscribed/1"}}`)
		case "/streams/subscribed/1":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-started:
				io.WriteString(w, events) //nolint:errcheck
			case <-r.Context().Done():
			}
		case "/operations/infix-diagnostics:start-reachability":
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &input); err != nil {
				t.Errorf("input is not JSON: %v", err)
			}
			if startStatus != 0 {
				w.Header().Set("Content-Type", "application/yang-data+json")
				w.WriteHeader(startStatus)
				io.WriteString(w, `{"ietf-restconf:errors":{"error":[{"error-type":"application",`+ //nolint:errcheck
					`"error-tag":"access-denied","error-message":"Access denied."}]}}`)
				return
			}
			io.WriteString(w, `{"infix-diagnostics:output":{"id":7}}`) //nolint:errcheck
			close(started)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &input
}

func pingRequest(srv *httptest.Server, query string) string {
	h := &DiagnosticsHandler{RC: restconf.NewClient(srv.URL, true)}
	req := httptest.NewRequest(http.MethodGet, "/maintenance/diagnostics/run?"+query, nil)
	req = req.WithContext(restconf.ContextWithCredentials(req.Context(),
		restconf.Credentials{Username: "admin", Password: "secret"}))
	rec := httptest.NewRecorder()
	h.Run(rec, req)
	return rec.Body.String()
}

func notification(body string) string {
	return `data: {"ietf-restconf:notification":{"eventTime":"2026-12-09T12:00:00Z",` + body + "}}\n\n"
}

func TestPingStreamsSessionNotifications(t *testing.T) {
	events := notification(`"infix-diagnostics:probe":{"id":6,"sequence":1,"result":"lost"}`) +
		notification(`"infix-diagnostics:probe":{"id":7,"address":"192.0.2.1","sequence":1,`+
			`"result":"reply","round-trip-time":"0.412","ttl":64}`) +
		notification(`"infix-diagnostics:probe":{"id":7,"address":"192.0.2.1","sequence":2,"result":"lost"}`) +
		notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"completed","summary":`+
			`{"sent":2,"received":1,"loss":50,"min":"0.412","avg":"0.412","max":"0.412"}}`)
	srv, input := fakePingServer(t, events, 0)

	out := pingRequest(srv, "tool=ping&target=192.0.2.1&count=2&family=4")

	in, _ := (*input)["infix-diagnostics:input"].(map[string]any)
	if in["destination"] != "192.0.2.1" || in["count"] != float64(2) || in["address-family"] != "ipv4" {
		t.Errorf("unexpected start-reachability input: %v", *input)
	}
	want := []string{
		"data: Reply from 192.0.2.1: seq=1 ttl=64 time=0.412 ms\n",
		"data: No answer: seq=2\n",
		"data: 2 probes sent, 1 received, 50% loss\n",
		"data: Round-trip min/avg/max = 0.412/0.412/0.412 ms\n",
		"event: done\n",
	}
	for _, line := range want {
		if !strings.Contains(out, line) {
			t.Errorf("missing %q in:\n%s", line, out)
		}
	}
	if strings.Count(out, "No answer") != 1 {
		t.Errorf("a probe of another session got through:\n%s", out)
	}
}

func TestPingReportsRefusedStart(t *testing.T) {
	srv, _ := fakePingServer(t, "", http.StatusForbidden)

	out := pingRequest(srv, "tool=ping&target=192.0.2.1")

	if !strings.Contains(out, "data: Error: cannot start ping: Access denied.\n") ||
		!strings.Contains(out, "event: done\n") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestPingReportsFailedSession(t *testing.T) {
	events := notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"failed",` +
		`"text":"no-such-host.invalid: Name or service not known","summary":{"sent":0,"received":0}}`)
	srv, _ := fakePingServer(t, events, 0)

	out := pingRequest(srv, "tool=ping&target=no-such-host.invalid")

	if !strings.Contains(out, "data: Error: no-such-host.invalid: Name or service not known\n") {
		t.Errorf("unexpected output:\n%s", out)
	}
}
