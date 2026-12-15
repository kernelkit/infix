// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"infix/webui/internal/restconf"
)

const diagModule = "infix-diagnostics"

// DiagnosticsHandler serves the Maintenance > Diagnostics page: ping,
// traceroute, port scan, DNS lookup and packet capture.  Every tool runs on the device as
// a session of infix-diagnostics, with the logged-in user's credentials,
// so NACM decides who may use it.  Results stream over SSE, a client that
// goes away (the Stop button closing the EventSource) stops the session.
type DiagnosticsHandler struct {
	RC       *restconf.Client
	Template *template.Template
}

type diagPageData struct {
	PageData
	Interfaces []string
	Active     string
}

// Overview renders the Diagnostics page with Ping pre-selected.
// GET /maintenance/diagnostics
func (h *DiagnosticsHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := diagPageData{
		PageData:   newPageData(w, r, "diagnostics", "Diagnostics"),
		Interfaces: h.interfaceNames(r),
		Active:     "ping",
	}
	tmplName := "diagnostics.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// interfaceNames returns configured interface names for the source
// dropdown, best-effort: an error just yields an empty list (the form
// still offers "Auto").
func (h *DiagnosticsHandler) interfaceNames(r *http.Request) []string {
	if h.RC == nil {
		return nil
	}
	var wrap interfacesWrapper
	if err := h.RC.Get(r.Context(), "/data/ietf-interfaces:interfaces", &wrap); err != nil {
		log.Printf("diagnostics: interface list: %v", err)
		return nil
	}
	names := make([]string, 0, len(wrap.Interfaces.Interface))
	for _, i := range wrap.Interfaces.Interface {
		names = append(names, i.Name)
	}
	return names
}

// validIface returns iface only if it's a real configured interface;
// otherwise "" (treated as Auto).
func (h *DiagnosticsHandler) validIface(r *http.Request, iface string) string {
	if iface == "" {
		return ""
	}
	for _, n := range h.interfaceNames(r) {
		if n == iface {
			return iface
		}
	}
	return ""
}

// ─── Input validation ────────────────────────────────────────────────

// validTarget rejects what is plainly not a host before asking the
// device: empty input, anything with whitespace and a leading '-'.
func validTarget(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	if strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func clampInt(s string, def, min, max int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// ─── SSE helpers ─────────────────────────────────────────────────────

// keepStreamOpen lifts the server's write timeout off an event stream.
func keepStreamOpen(w http.ResponseWriter) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
		log.Printf("event stream: clear write deadline: %v", err)
	}
}

func sseLine(w io.Writer, f http.Flusher, s string) {
	// SSE data fields must be single-line; collapse any CR/LF.
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", " ")
	fmt.Fprintf(w, "event: line\ndata: %s\n\n", s)
	f.Flush()
}

func sseDone(w io.Writer, f http.Flusher) {
	fmt.Fprint(w, "event: done\ndata: end\n\n")
	f.Flush()
}

// ─── Sessions ────────────────────────────────────────────────────────

// diagSession is one session of infix-diagnostics to run and follow.
type diagSession struct {
	what    string                                 // for error texts, e.g. "ping"
	rpc     string                                 // start operation
	input   map[string]any                         // its input
	events  []string                               // notifications to follow, besides session-ended
	onEvent func(name string, raw json.RawMessage) // one of events, of this session
	onEnd   func(raw json.RawMessage)              // the session is over and did not fail, optional
	onFail  func(text string)                      // the session failed
	idle    func()                                 // called now and then while waiting
}

// sessionError says at which stage a session was lost.
type sessionError struct {
	stage string
	err   error
}

func (e *sessionError) Error() string {
	msg := e.stage
	var re *restconf.Error
	if errors.As(e.err, &re) && re.Message != "" {
		msg += ": " + re.Message
	}
	return msg
}

func (e *sessionError) Unwrap() error { return e.err }

// runSession starts s and delivers its notifications until it ends.  A
// cancelled ctx stops the session on the device.
func (h *DiagnosticsHandler) runSession(ctx context.Context, s diagSession) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	names := append([]string{"session-ended"}, s.events...)
	for i, name := range names {
		names[i] = "/" + diagModule + ":" + name
	}
	events, err := h.RC.Subscribe(ctx, strings.Join(names, " | "))
	if err != nil {
		return &sessionError{"cannot follow the " + s.what, err}
	}

	var reply struct {
		Output struct {
			ID uint32 `json:"id"`
		} `json:"infix-diagnostics:output"`
	}
	err = h.RC.CallRPC(ctx, "/operations/"+diagModule+":"+s.rpc,
		map[string]any{diagModule + ":input": s.input}, &reply)
	if err != nil {
		return &sessionError{"cannot start " + s.what, err}
	}
	id := reply.Output.ID

	stop := func() {
		sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer scancel()
		err := h.RC.CallRPC(sctx, "/operations/"+diagModule+":stop",
			map[string]any{diagModule + ":input": map[string]any{"id": id}}, nil)
		if err != nil {
			log.Printf("diagnostics: stop %s session %d: %v", s.what, id, err)
		}
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			stop()
			return ctx.Err()
		case event, ok := <-events:
			if !ok {
				stop()
				return &sessionError{"lost contact with the " + s.what, nil}
			}
			for name, raw := range event {
				var head struct {
					ID     uint32 `json:"id"`
					Reason string `json:"reason"`
					Text   string `json:"text"`
				}
				if json.Unmarshal(raw, &head) != nil || head.ID != id {
					continue
				}
				name = strings.TrimPrefix(name, diagModule+":")
				if name != "session-ended" {
					s.onEvent(name, raw)
					continue
				}
				if head.Reason == "failed" {
					s.onFail(head.Text)
				} else if s.onEnd != nil {
					s.onEnd(raw)
				}
				return nil
			}
		case <-heartbeat.C:
			if s.idle != nil {
				s.idle()
			}
		}
	}
}

// ─── Run ─────────────────────────────────────────────────────────────

// Run streams the results of a session as SSE.  Event protocol:
//
//	event: line  — a text line to append
//	event: hop   — JSON hop statistics to upsert into the traceroute table
//	event: done  — the session is over; client closes the stream
//	: comment    — keep-alive
//
// GET /maintenance/diagnostics/run?tool=&target=&iface=&family=&...
func (h *DiagnosticsHandler) Run(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	q := r.URL.Query()
	target := q.Get("target")

	keepStreamOpen(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// A few bytes up front so the proxy commits and EventSource.onopen
	// fires promptly even before the session reports anything.
	fmt.Fprint(w, ": stream opened\n\n")
	flusher.Flush()

	line := func(s string) { sseLine(w, flusher, s) }
	fail := func(msg string) {
		line("Error: " + msg)
		sseDone(w, flusher)
	}
	tool := q.Get("tool")
	iface := h.validIface(r, q.Get("iface"))
	in := map[string]any{}
	if tool == "capture" {
		if iface == "" {
			fail("choose an interface")
			return
		}
	} else {
		if !validTarget(target) {
			fail("invalid target")
			return
		}

		in["destination"] = target
		setFamily(in, q.Get("family"))
		if iface != "" {
			in["source-interface"] = iface
		}
	}

	s := diagSession{
		input:  in,
		onFail: func(text string) { line("Error: " + text) },
		idle: func() {
			fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		},
	}
	switch tool {
	case "capture":
		captureSession(&s, iface, q.Get("count"), q.Get("duration"), q.Get("filter"), line)
	case "ping":
		pingSession(&s, q.Get("count"), q.Get("size"), line)
	case "traceroute":
		pathSession(&s, q.Get("rounds"), q.Get("maxhops"), func(payload []byte) {
			fmt.Fprintf(w, "event: hop\ndata: %s\n\n", payload)
			flusher.Flush()
		})
	case "scan":
		if !scanSession(&s, q.Get("scan"), line) {
			fail("unknown scan")
			return
		}
	default:
		fail("unknown tool")
		return
	}

	err := h.runSession(r.Context(), s)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		log.Printf("diagnostics: %v", errors.Join(err, errors.Unwrap(err)))
		line("Error: " + err.Error())
	}
	sseDone(w, flusher)
}

// setFamily puts the address family chosen in the form in the input of
// a session, nothing for Auto.
func setFamily(in map[string]any, family string) {
	if family == "ipv4" || family == "ipv6" {
		in["address-family"] = family
	}
}

// ─── Ping ────────────────────────────────────────────────────────────

func pingSession(s *diagSession, count, size string, line func(string)) {
	s.what = "ping"
	s.rpc = "start-reachability"
	s.events = []string{"probe"}
	s.input["count"] = clampInt(count, 3, 1, 100)
	s.input["size"] = clampInt(size, 56, 0, 65500)
	s.input["timeout"] = 2

	s.onEvent = func(_ string, raw json.RawMessage) {
		var p pingProbe
		if json.Unmarshal(raw, &p) == nil {
			line(p.String())
		}
	}
	s.onEnd = func(raw json.RawMessage) {
		var e struct {
			Summary struct {
				Sent     uint32 `json:"sent"`
				Received uint32 `json:"received"`
				Loss     uint8  `json:"loss"`
				Min      uint32 `json:"min"`
				Avg      uint32 `json:"avg"`
				Max      uint32 `json:"max"`
			} `json:"summary"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}

		sum := e.Summary
		line("")
		line(fmt.Sprintf("%d probes sent, %d received, %d%% loss", sum.Sent, sum.Received, sum.Loss))
		if sum.Received > 0 {
			line(fmt.Sprintf("Round-trip min/avg/max = %.3f/%.3f/%.3f ms", msec(sum.Min), msec(sum.Avg), msec(sum.Max)))
		}
	}
}

// msec converts a round-trip time of the model, in microseconds.
func msec(usec uint32) float64 {
	return float64(usec) / 1000
}

// pingProbe is the probe notification of infix-diagnostics.
type pingProbe struct {
	Address  string `json:"address"`
	Sequence uint32 `json:"sequence"`
	Result   string `json:"result"`
	RTT      uint32 `json:"round-trip-time"`
	TTL      *uint8 `json:"ttl"`
}

func (p pingProbe) String() string {
	switch p.Result {
	case "reply", "duplicate":
		s := fmt.Sprintf("Reply from %s: seq=%d", p.Address, p.Sequence)
		if p.TTL != nil {
			s += fmt.Sprintf(" ttl=%d", *p.TTL)
		}
		s += fmt.Sprintf(" time=%.3f ms", msec(p.RTT))
		if p.Result == "duplicate" {
			s += " (duplicate)"
		}
		return s
	case "unreachable":
		return fmt.Sprintf("Destination unreachable: seq=%d", p.Sequence)
	}
	return fmt.Sprintf("No answer: seq=%d", p.Sequence)
}

// ─── Traceroute ──────────────────────────────────────────────────────

// pathHop accumulates the statistics of one hop over the rounds.
type pathHop struct {
	host              string
	sent, recv        int
	last, best, worst float64
	sum               float64
}

// pathSession follows a path discovery and turns each hop-probe into the
// running statistics of its hop.
func pathSession(s *diagSession, rounds, maxhops string, emit func([]byte)) {
	s.what = "traceroute"
	s.rpc = "start-path-discovery"
	s.events = []string{"hop-probe"}
	s.input["rounds"] = clampInt(rounds, 1, 1, 3600)
	s.input["max-hops"] = clampInt(maxhops, 30, 1, 64)

	hops := map[int]*pathHop{}
	s.onEvent = func(_ string, raw json.RawMessage) {
		var p struct {
			Hop     int    `json:"hop"`
			Address string `json:"address"`
			Result  string `json:"result"`
			RTT     uint32 `json:"round-trip-time"`
		}
		if json.Unmarshal(raw, &p) != nil || p.Hop < 1 {
			return
		}

		hop := hops[p.Hop]
		if hop == nil {
			hop = &pathHop{host: "???"}
			hops[p.Hop] = hop
		}
		hop.sent++
		if rtt := msec(p.RTT); p.Result == "reply" {
			hop.recv++
			hop.last = rtt
			hop.sum += rtt
			if hop.recv == 1 || rtt < hop.best {
				hop.best = rtt
			}
			if rtt > hop.worst {
				hop.worst = rtt
			}
			if p.Address != "" {
				hop.host = p.Address
			}
		}

		avg := 0.0
		if hop.recv > 0 {
			avg = hop.sum / float64(hop.recv)
		}
		payload, _ := json.Marshal(map[string]any{
			"idx": p.Hop - 1, "host": hop.host, "snt": hop.sent,
			"loss": 100 * float64(hop.sent-hop.recv) / float64(hop.sent),
			"last": hop.last, "avg": avg, "best": hop.best, "worst": hop.worst,
		})
		emit(payload)
	}
}

// ─── Port scan ───────────────────────────────────────────────────────

// scanSession follows a port scan, false when scan is not one the model
// knows.
func scanSession(s *diagSession, scan string, line func(string)) bool {
	switch scan {
	case "hosts", "common-ports", "ports", "services":
	default:
		return false
	}

	s.what = "port scan"
	s.rpc = "start-port-scan"
	s.events = []string{"scan-host", "scan-port"}
	s.input["scan"] = scan

	hosts, ports := 0, 0
	s.onEvent = func(name string, raw json.RawMessage) {
		var p struct {
			Address  string `json:"address"`
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
			State    string `json:"state"`
			Service  string `json:"service"`
			Version  string `json:"version"`
		}
		if json.Unmarshal(raw, &p) != nil {
			return
		}

		if name == "scan-host" {
			hosts++
			line(fmt.Sprintf("Host %s answers", p.Address))
			return
		}
		ports++
		line(strings.TrimRight(fmt.Sprintf("  %5d/%s  %-18s  %s  %s",
			p.Port, p.Protocol, p.State, p.Service, p.Version), " "))
	}
	s.onEnd = func(json.RawMessage) {
		line("")
		line(fmt.Sprintf("%d hosts answered, %d ports listed", hosts, ports))
	}

	return true
}

// ─── Capture ─────────────────────────────────────────────────────────

func captureSession(s *diagSession, iface, count, duration, filter string, line func(string)) {
	s.what = "capture"
	s.rpc = "start-capture"
	s.events = []string{"packet"}
	s.input["interface"] = iface
	s.input["count"] = clampInt(count, 100, 1, 1000)
	s.input["duration"] = clampInt(duration, 60, 1, 3600)
	if filter = strings.TrimSpace(filter); filter != "" {
		s.input["filter"] = filter
	}

	s.onEvent = func(_ string, raw json.RawMessage) {
		var p struct {
			Time string `json:"time"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &p) != nil {
			return
		}
		if t, err := time.Parse(time.RFC3339Nano, p.Time); err == nil {
			p.Text = t.UTC().Format("15:04:05.000000") + " " + p.Text
		}
		line(p.Text)
	}
	s.onEnd = func(raw json.RawMessage) {
		var e struct {
			Capture struct {
				Packets uint32 `json:"packets"`
				Dropped uint32 `json:"dropped"`
			} `json:"capture"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}

		line("")
		if e.Capture.Dropped > 0 {
			line(fmt.Sprintf("%d packets captured, %d dropped", e.Capture.Packets, e.Capture.Dropped))
		} else {
			line(fmt.Sprintf("%d packets captured", e.Capture.Packets))
		}
	}
}

// ─── DNS lookup ──────────────────────────────────────────────────────

// Resolve runs a lookup session and returns an HTML fragment for the
// client to swap into the result pane.
// GET /maintenance/diagnostics/resolve?name=&family=
func (h *DiagnosticsHandler) Resolve(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	data := map[string]any{"Name": q.Get("name")}
	if answers, failed := h.lookup(r.Context(), q.Get("name"), q.Get("family")); failed != "" {
		data["Error"] = failed
	} else {
		data["Addrs"] = answers
	}
	if err := h.Template.ExecuteTemplate(w, "diag-dns-result", data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// lookup returns the answers of a lookup session, or the text that says
// why there are none.
func (h *DiagnosticsHandler) lookup(ctx context.Context, name, family string) ([]string, string) {
	if !validTarget(name) {
		return nil, "invalid name"
	}

	in := map[string]any{"host": name}
	setFamily(in, family)

	var answers []string
	failed := ""
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := h.runSession(ctx, diagSession{
		what:   "lookup",
		rpc:    "start-lookup",
		input:  in,
		events: []string{"lookup-answer"},
		onEvent: func(_ string, raw json.RawMessage) {
			var a struct {
				Address string `json:"address"`
				Name    string `json:"name"`
			}
			if json.Unmarshal(raw, &a) == nil {
				answers = append(answers, a.Address+a.Name)
			}
		},
		onFail: func(text string) { failed = text },
	})
	switch {
	case err != nil:
		log.Printf("diagnostics: %v", errors.Join(err, errors.Unwrap(err)))
		return nil, err.Error()
	case failed != "":
		return nil, failed
	case len(answers) == 0:
		return nil, "no answer"
	}
	return answers, ""
}
