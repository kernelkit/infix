package zapiwatcher

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kernelkit/infix/src/yangerd/internal/backoff"
	"github.com/kernelkit/infix/src/yangerd/internal/numconv"
	"github.com/kernelkit/infix/src/yangerd/internal/tree"
	"github.com/kernelkit/infix/src/yangerd/internal/zapi"
)

const (
	zapiSocketPath = "/var/run/frr/zserv.api"
	routingTreeKey = "ietf-routing:routing"

	// debounceDelay coalesces a burst of ZAPI route notifications into a
	// single RIB read.  FRR emits many RouteAdd/Del messages while a
	// protocol converges; without debouncing we would re-read the table
	// dozens of times in a few milliseconds.
	debounceDelay = 200 * time.Millisecond

	// queryTimeout bounds one vty table read, so a wedged zebra cannot
	// stall the refresh worker for good.
	queryTimeout = 5 * time.Second

	// retryDelay is the wait before a failed table read is tried again.
	retryDelay = time.Second
)

// subscribeTypes are the route types we ask zebra to redistribute.  We do
// not use the route payloads themselves -- redistribution only ever
// delivers the selected route per destination and does not reliably send
// a delete when a route is superseded.  The subscription exists purely so
// zebra notifies us that *something* changed; the authoritative table is
// then read from zebra's vty socket (see RouteQuerier).
var subscribeTypes = []zapi.RouteType{
	zapi.RouteKernel,
	zapi.RouteConnect,
	zapi.RouteLocal,
	zapi.RouteStatic,
	zapi.RouteRIP,
	zapi.RouteRIPNG,
	zapi.RouteOSPF,
	zapi.RouteOSPF6,
}

// RouteQuerier runs a "show ... json" command against FRR and returns its
// raw output.  Production code uses an frrvty.Client (zebra's vty socket);
// tests inject a fake.
type RouteQuerier interface {
	Query(ctx context.Context, command string) ([]byte, error)
}

// ZAPIWatcher keeps the operational RIB (ietf-routing:routing/ribs) in
// sync with FRR.  It does NOT reconstruct routes from the ZAPI stream:
// the ZAPI socket is used only as a change trigger, and the full routing
// table -- every candidate per destination, with FRR's own
// selected/installed flags, exactly as "show ip route" renders it -- is
// read from zebra's vty socket on each change.  Because every refresh is
// a complete snapshot, a route removed from zebra simply disappears; we
// never depend on receiving a ZAPI delete.
type ZAPIWatcher struct {
	tree    *tree.Tree
	querier RouteQuerier
	log     *slog.Logger
	refresh chan struct{}
	socket  string        // zserv API socket; overridable in tests
	retry   time.Duration // wait after a failed read; overridable in tests

	// onChange runs after each RIB snapshot.  A route change means the
	// protocols moved too, and FRR gives no other event for that.
	onChange func()
}

// SetOnChange registers fn to run after every RIB refresh.
func (w *ZAPIWatcher) SetOnChange(fn func()) {
	w.onChange = fn
}

func New(t *tree.Tree, querier RouteQuerier, log *slog.Logger) *ZAPIWatcher {
	if log == nil {
		log = slog.Default()
	}
	return &ZAPIWatcher{
		tree:    t,
		querier: querier,
		log:     log,
		refresh: make(chan struct{}, 1),
		socket:  zapiSocketPath,
		retry:   retryDelay,
	}
}

func (w *ZAPIWatcher) Run(ctx context.Context) error {
	// The refresh worker owns all writes to the tree and runs for the
	// lifetime of the watcher, independent of the ZAPI connection.
	go w.refreshLoop(ctx)

	return backoff.Retry(ctx, w.log, "zapi watcher", w.session)
}

// session runs one ZAPI connection until zebra closes it or ctx ends.
func (w *ZAPIWatcher) session(ctx context.Context) error {
	conn, err := w.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	// ReadMessage blocks with no deadline; closing the socket is what
	// unblocks it on shutdown.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	w.log.Info("zapi watcher: connected", "socket", w.socket)

	// Read the current table now that we are subscribed, so we have
	// data even if no further events arrive.
	w.triggerRefresh()

	return w.processMessages(ctx, conn)
}

func (w *ZAPIWatcher) connect(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{}
	conn, err := d.DialContext(ctx, "unix", w.socket)
	if err != nil {
		return nil, fmt.Errorf("dial zserv: %w", err)
	}

	hello := zapi.BuildMessage(zapi.CmdHello, zapi.DefaultVrf, zapi.EncodeHello())
	if _, err := conn.Write(hello); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send hello: %w", err)
	}

	for _, rt := range subscribeTypes {
		for _, afi := range []uint8{zapi.AFIIPv4, zapi.AFIIPv6} {
			msg := zapi.BuildMessage(zapi.CmdRedistributeAdd, zapi.DefaultVrf, zapi.EncodeRedistributeAdd(afi, rt))
			if _, err := conn.Write(msg); err != nil {
				conn.Close()
				return nil, fmt.Errorf("send redistribute-add: %w", err)
			}
			w.log.Debug("zapi watcher: subscribed", "afi", afi, "routeType", rt)
		}
	}

	return conn, nil
}

// processMessages drains the ZAPI stream.  We only care *that* a route
// changed, not what changed -- each route add/delete triggers a debounced
// re-read of the full table.
func (w *ZAPIWatcher) processMessages(ctx context.Context, conn net.Conn) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		hdr, _, err := zapi.ReadMessage(conn)
		if err != nil {
			return fmt.Errorf("read message: %w", err)
		}

		switch hdr.Command {
		case zapi.CmdRedistRouteAdd, zapi.CmdRedistRouteDel:
			w.log.Debug("zapi watcher: route change", "cmd", hdr.Command, "vrf", hdr.VrfID)
			w.triggerRefresh()
		}
	}
}

// triggerRefresh requests a table re-read.  The buffered channel collapses
// multiple pending requests into one.
func (w *ZAPIWatcher) triggerRefresh() {
	select {
	case w.refresh <- struct{}{}:
	default:
	}
}

func (w *ZAPIWatcher) refreshLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.refresh:
		}

		// Let a burst of notifications settle before reading.
		select {
		case <-ctx.Done():
			return
		case <-time.After(debounceDelay):
		}
		// Drain a request that arrived during the debounce window; the
		// upcoming read already reflects it.
		select {
		case <-w.refresh:
		default:
		}

		if w.writeRibs(ctx) {
			continue
		}

		// No ZAPI event is guaranteed to follow, so ask again ourselves.
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.retry):
		}
		w.triggerRefresh()
	}
}

// writeRibs reads the full IPv4 and IPv6 routing tables from zebra and
// replaces the ribs subtree.  On a query error it leaves the previous
// data untouched rather than blanking the table, and reports false.
func (w *ZAPIWatcher) writeRibs(ctx context.Context) bool {
	ipv4, err := w.collectRoutes(ctx, "ipv4")
	if err != nil {
		w.log.Warn("zapi watcher: read ipv4 routes", "err", err)
		return false
	}
	ipv6, err := w.collectRoutes(ctx, "ipv6")
	if err != nil {
		w.log.Warn("zapi watcher: read ipv6 routes", "err", err)
		return false
	}

	ribs := map[string]any{
		"rib": []map[string]any{
			{
				"name":           "ipv4",
				"address-family": "ietf-routing:ipv4",
				"routes":         map[string]any{"route": ipv4},
			},
			{
				"name":           "ipv6",
				"address-family": "ietf-routing:ipv6",
				"routes":         map[string]any{"route": ipv6},
			},
		},
	}

	data, err := json.Marshal(map[string]any{"ribs": ribs})
	if err != nil {
		w.log.Error("zapi watcher: marshal ribs", "err", err)
		return false
	}

	w.tree.Merge(routingTreeKey, data)
	if w.onChange != nil {
		w.onChange()
	}
	return true
}

// collectRoutes runs "show ip route json" / "show ipv6 route json" and
// transforms every entry into an ietf-routing route node.
func (w *ZAPIWatcher) collectRoutes(ctx context.Context, family string) ([]json.RawMessage, error) {
	command := "show ip route json"
	if family == "ipv6" {
		command = "show ipv6 route json"
	}

	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	out, err := w.querier.Query(ctx, command)
	if err != nil {
		return nil, err
	}

	// FRR prints "{}" for an empty table; otherwise a map of
	// prefix -> [route, ...] (multiple candidates per prefix).
	var table map[string][]map[string]any
	if err := json.Unmarshal(out, &table); err != nil {
		return nil, fmt.Errorf("parse %q: %w", command, err)
	}

	// The JSON object is sorted by prefix, as "show ip route" prints
	// it, but that is lost in the map.
	type keyed struct {
		key string
		p   netip.Prefix
	}
	prefixes := make([]keyed, 0, len(table))
	for prefix := range table {
		p, err := netip.ParsePrefix(prefix)
		if err != nil {
			continue
		}
		prefixes = append(prefixes, keyed{prefix, p})
	}
	sort.Slice(prefixes, func(i, j int) bool {
		if c := prefixes[i].p.Addr().Compare(prefixes[j].p.Addr()); c != 0 {
			return c < 0
		}
		return prefixes[i].p.Bits() < prefixes[j].p.Bits()
	})

	now := time.Now()
	routes := make([]json.RawMessage, 0, len(table))
	for _, k := range prefixes {
		for _, entry := range table[k.key] {
			routes = append(routes, transformRoute(family, k.key, entry, now))
		}
	}
	return routes, nil
}

// protocolMap maps FRR's protocol names to IETF routing-protocol
// identities.  Unknown protocols fall back to kernel so they still
// validate against the model.
var protocolMap = map[string]string{
	"kernel":    "infix-routing:kernel",
	"connected": "ietf-routing:direct",
	"local":     "infix-routing:kernel",
	"static":    "ietf-routing:static",
	"ospf":      "ietf-ospf:ospfv2",
	"ospf6":     "ietf-ospf:ospfv3",
	"rip":       "ietf-rip:rip",
	"ripng":     "ietf-rip:rip",
}

func protocolName(frr string) string {
	if p, ok := protocolMap[frr]; ok {
		return p
	}
	return "infix-routing:kernel"
}

// transformRoute converts one FRR JSON route entry into an ietf-routing
// route node.  It mirrors the legacy yanger ietf_routing.py:add_protocol.
func transformRoute(family, prefixKey string, route map[string]any, now time.Time) json.RawMessage {
	addrKey := "ietf-ipv4-unicast-routing:address"
	dpKey := "ietf-ipv4-unicast-routing:destination-prefix"
	nhAddrKey := "ietf-ipv4-unicast-routing:next-hop-address"
	hostLen := "32"
	if family == "ipv6" {
		addrKey = "ietf-ipv6-unicast-routing:address"
		dpKey = "ietf-ipv6-unicast-routing:destination-prefix"
		nhAddrKey = "ietf-ipv6-unicast-routing:next-hop-address"
		hostLen = "128"
	}

	dst := stringField(route, "prefix")
	if dst == "" {
		dst = prefixKey
	}
	if !strings.Contains(dst, "/") {
		plen := hostLen
		if v, ok := route["prefixLen"]; ok {
			plen = strconv.Itoa(numconv.IntOrZero(v))
		}
		dst = dst + "/" + plen
	}

	frr := stringField(route, "protocol")

	node := map[string]any{
		dpKey:              dst,
		"source-protocol":  protocolName(frr),
		"route-preference": numconv.IntOrZero(route["distance"]),
		"last-updated":     now.Add(-parseUptime(stringField(route, "uptime"))).Format(time.RFC3339),
	}

	// Metric is modelled only for OSPF and RIP routes.
	switch {
	case strings.Contains(frr, "ospf"):
		node["ietf-ospf:metric"] = numconv.IntOrZero(route["metric"])
	case strings.Contains(frr, "rip"):
		node["ietf-rip:metric"] = numconv.IntOrZero(route["metric"])
	}

	// "selected" is FRR's own best-path decision -- the '>' in
	// "show ip route".  active is a presence leaf, encoded as [null].
	if boolField(route, "selected") {
		node["active"] = []any{nil}
	}

	installed := boolField(route, "installed")

	nextHops := make([]map[string]any, 0)
	if hops, ok := route["nexthops"].([]any); ok {
		for _, h := range hops {
			hop, ok := h.(map[string]any)
			if !ok {
				continue
			}
			nh := map[string]any{}
			if ip := stringField(hop, "ip"); ip != "" {
				nh[addrKey] = ip
			} else if ifn := stringField(hop, "interfaceName"); ifn != "" {
				nh["outgoing-interface"] = ifn
			}
			// zebra marks the nexthop programmed into the FIB with
			// "fib":true (see zebra/zebra_vty.c).
			if installed && boolField(hop, "fib") {
				nh["infix-routing:installed"] = []any{nil}
			}
			if len(nh) > 0 {
				nextHops = append(nextHops, nh)
			}
		}
	}

	if len(nextHops) > 0 {
		node["next-hop"] = map[string]any{
			"next-hop-list": map[string]any{
				"next-hop": nextHops,
			},
		}
	} else {
		nh := map[string]any{}
		switch frr {
		case "blackhole":
			nh["special-next-hop"] = "blackhole"
		case "unreachable":
			nh["special-next-hop"] = "unreachable"
		default:
			if ifn := stringField(route, "interfaceName"); ifn != "" {
				nh["outgoing-interface"] = ifn
			}
			if gw := stringField(route, "nexthop"); gw != "" {
				nh[nhAddrKey] = gw
			}
		}
		node["next-hop"] = nh
	}

	encoded, err := json.Marshal(node)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return encoded
}

func stringField(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

// FRR uptime string formats (frrtime), ported from yanger's
// uptime2datetime: "HH:MM:SS", "XdXXhXXm", "XXwXdXXh".
var (
	uptimeHMS = regexp.MustCompile(`^(\d{2}):(\d{2}):(\d{2})$`)
	uptimeDHM = regexp.MustCompile(`^(\d+)d(\d{2})h(\d{2})m$`)
	uptimeWDH = regexp.MustCompile(`^(\d{2})w(\d)d(\d{2})h$`)
)

// parseUptime converts an FRR uptime string into a duration.  The
// last-updated leaf is then computed as now-uptime.  Unrecognised input
// yields zero (i.e. last-updated == now).
func parseUptime(s string) time.Duration {
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }

	if m := uptimeHMS.FindStringSubmatch(s); m != nil {
		return time.Duration(atoi(m[1]))*time.Hour +
			time.Duration(atoi(m[2]))*time.Minute +
			time.Duration(atoi(m[3]))*time.Second
	}
	if m := uptimeDHM.FindStringSubmatch(s); m != nil {
		return time.Duration(atoi(m[1]))*24*time.Hour +
			time.Duration(atoi(m[2]))*time.Hour +
			time.Duration(atoi(m[3]))*time.Minute
	}
	if m := uptimeWDH.FindStringSubmatch(s); m != nil {
		return time.Duration(atoi(m[1]))*7*24*time.Hour +
			time.Duration(atoi(m[2]))*24*time.Hour +
			time.Duration(atoi(m[3]))*time.Hour
	}
	return 0
}
