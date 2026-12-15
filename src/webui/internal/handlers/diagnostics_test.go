package handlers

import (
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
)

// fakeDiagServer answers the RPCs of a session started with rpc and
// delivers events on the stream once it is started.  A non-zero
// startStatus has the start fail with it.
func fakeDiagServer(t *testing.T, rpc, events string, startStatus int) (*httptest.Server, *map[string]any) {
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
		case "/data/ietf-interfaces:interfaces":
			io.WriteString(w, `{"ietf-interfaces:interfaces":{"interface":[{"name":"e1"}]}}`) //nolint:errcheck
		case "/operations/infix-diagnostics:" + rpc:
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

func runRequest(srv *httptest.Server, query string) string {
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
			`"result":"reply","round-trip-time":412,"ttl":64}`) +
		notification(`"infix-diagnostics:probe":{"id":7,"address":"192.0.2.1","sequence":2,"result":"lost"}`) +
		notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"completed","summary":`+
			`{"sent":2,"received":1,"loss":50,"min":412,"avg":412,"max":412}}`)
	srv, input := fakeDiagServer(t, "start-reachability", events, 0)

	out := runRequest(srv, "tool=ping&target=192.0.2.1&count=2&family=4")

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
	srv, _ := fakeDiagServer(t, "start-reachability", "", http.StatusForbidden)

	out := runRequest(srv, "tool=ping&target=192.0.2.1")

	if !strings.Contains(out, "data: Error: cannot start ping: Access denied.\n") ||
		!strings.Contains(out, "event: done\n") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestPingReportsFailedSession(t *testing.T) {
	events := notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"failed",` +
		`"text":"no-such-host.invalid: Name or service not known","summary":{"sent":0,"received":0}}`)
	srv, _ := fakeDiagServer(t, "start-reachability", events, 0)

	out := runRequest(srv, "tool=ping&target=no-such-host.invalid")

	if !strings.Contains(out, "data: Error: no-such-host.invalid: Name or service not known\n") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestTracerouteStreamsHopStatistics(t *testing.T) {
	events := notification(`"infix-diagnostics:hop-probe":{"id":7,"hop":1,"address":"192.0.2.1",`+
		`"sequence":1,"result":"reply","round-trip-time":500}`) +
		notification(`"infix-diagnostics:hop-probe":{"id":7,"hop":2,"sequence":1,"result":"lost"}`) +
		notification(`"infix-diagnostics:hop-probe":{"id":7,"hop":1,"address":"192.0.2.1",`+
			`"sequence":2,"result":"reply","round-trip-time":1500}`) +
		notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"completed"}`)
	srv, input := fakeDiagServer(t, "start-path-discovery", events, 0)

	out := runRequest(srv, "tool=traceroute&target=192.0.2.9&rounds=2&maxhops=8")

	in, _ := (*input)["infix-diagnostics:input"].(map[string]any)
	if in["destination"] != "192.0.2.9" || in["rounds"] != float64(2) || in["max-hops"] != float64(8) {
		t.Errorf("unexpected start-path-discovery input: %v", *input)
	}
	want := []string{
		`data: {"avg":0.5,"best":0.5,"host":"192.0.2.1","idx":0,"last":0.5,"loss":0,"snt":1,"worst":0.5}` + "\n",
		`data: {"avg":0,"best":0,"host":"???","idx":1,"last":0,"loss":100,"snt":1,"worst":0}` + "\n",
		`data: {"avg":1,"best":0.5,"host":"192.0.2.1","idx":0,"last":1.5,"loss":0,"snt":2,"worst":1.5}` + "\n",
		"event: done\n",
	}
	for _, line := range want {
		if !strings.Contains(out, line) {
			t.Errorf("missing %q in:\n%s", line, out)
		}
	}
}

func TestScanStreamsHostsAndPorts(t *testing.T) {
	events := notification(`"infix-diagnostics:scan-host":{"id":7,"address":"192.0.2.1"}`) +
		notification(`"infix-diagnostics:scan-port":{"id":7,"address":"192.0.2.1","port":22,`+
			`"protocol":"tcp","state":"open","service":"ssh"}`) +
		notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"completed"}`)
	srv, input := fakeDiagServer(t, "start-port-scan", events, 0)

	out := runRequest(srv, "tool=scan&target=192.0.2.0/30&scan=common-ports")

	in, _ := (*input)["infix-diagnostics:input"].(map[string]any)
	if in["destination"] != "192.0.2.0/30" || in["scan"] != "common-ports" {
		t.Errorf("unexpected start-port-scan input: %v", *input)
	}
	want := []string{
		"data: Host 192.0.2.1 answers\n",
		"data:      22/tcp  open                ssh\n",
		"data: 1 hosts answered, 1 ports listed\n",
		"event: done\n",
	}
	for _, line := range want {
		if !strings.Contains(out, line) {
			t.Errorf("missing %q in:\n%s", line, out)
		}
	}
}

func TestScanRefusesUnknownScan(t *testing.T) {
	h := &DiagnosticsHandler{}
	req := httptest.NewRequest(http.MethodGet, "/maintenance/diagnostics/run?tool=scan&target=192.0.2.1&scan=-A", nil)
	rec := httptest.NewRecorder()
	h.Run(rec, req)

	if !strings.Contains(rec.Body.String(), "data: Error: unknown scan\n") {
		t.Errorf("unexpected output:\n%s", rec.Body.String())
	}
}

func TestCaptureStreamsPackets(t *testing.T) {
	events := notification(`"infix-diagnostics:packet":{"id":7,"time":"2026-12-09T12:00:01.250000Z",`+
		`"text":"IP 192.0.2.1 > 192.0.2.2: ICMP echo request, id 1, seq 1, length 64"}`) +
		notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"completed",`+
			`"capture":{"packets":1,"dropped":0}}`)
	srv, input := fakeDiagServer(t, "start-capture", events, 0)

	out := runRequest(srv, "tool=capture&iface=e1&count=5&duration=10&filter=icmp+and+host+192.0.2.1")

	in, _ := (*input)["infix-diagnostics:input"].(map[string]any)
	if in["interface"] != "e1" || in["count"] != float64(5) || in["duration"] != float64(10) ||
		in["filter"] != "icmp and host 192.0.2.1" {
		t.Errorf("unexpected start-capture input: %v", *input)
	}
	if _, ok := in["destination"]; ok {
		t.Errorf("a capture has no destination: %v", *input)
	}
	want := []string{
		"data: 12:00:01.250000 IP 192.0.2.1 > 192.0.2.2: ICMP echo request, id 1, seq 1, length 64\n",
		"data: 1 packets captured\n",
		"event: done\n",
	}
	for _, line := range want {
		if !strings.Contains(out, line) {
			t.Errorf("missing %q in:\n%s", line, out)
		}
	}
}

func TestCaptureRefusesUnknownInterface(t *testing.T) {
	srv, _ := fakeDiagServer(t, "start-capture", "", 0)

	out := runRequest(srv, "tool=capture&iface=-w&count=5")

	if !strings.Contains(out, "data: Error: choose an interface\n") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestResolveListsLookupAnswers(t *testing.T) {
	events := notification(`"infix-diagnostics:lookup-answer":{"id":7,"address":"192.0.2.1"}`) +
		notification(`"infix-diagnostics:lookup-answer":{"id":7,"address":"2001:db8::1"}`) +
		notification(`"infix-diagnostics:session-ended":{"id":7,"reason":"completed"}`)
	srv, input := fakeDiagServer(t, "start-lookup", events, 0)

	tmpl := template.Must(template.ParseFS(os.DirFS("../../templates"), "pages/diagnostics.html"))
	h := &DiagnosticsHandler{RC: restconf.NewClient(srv.URL, true), Template: tmpl}
	req := httptest.NewRequest(http.MethodGet, "/maintenance/diagnostics/resolve?name=example.com&family=6", nil)
	req = req.WithContext(restconf.ContextWithCredentials(req.Context(),
		restconf.Credentials{Username: "admin", Password: "secret"}))
	rec := httptest.NewRecorder()
	h.Resolve(rec, req)

	in, _ := (*input)["infix-diagnostics:input"].(map[string]any)
	if in["host"] != "example.com" || in["address-family"] != "ipv6" {
		t.Errorf("unexpected start-lookup input: %v", *input)
	}
	out := rec.Body.String()
	if !strings.Contains(out, "<code>192.0.2.1</code>") || !strings.Contains(out, "<code>2001:db8::1</code>") {
		t.Errorf("unexpected output:\n%s", out)
	}
}
