package monitor

import (
	"encoding/json"
	"fmt"
	"github.com/kernelkit/infix/src/yangerd/internal/iface"
	"github.com/kernelkit/infix/src/yangerd/internal/mcd"
	"github.com/kernelkit/infix/src/yangerd/internal/tree"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
)

func TestExtractOperStatus(t *testing.T) {
	tests := []struct {
		name   string
		raw    json.RawMessage
		want   string
		wantOK bool
	}{
		{
			name:   "valid single entry",
			raw:    json.RawMessage(`[{"operstate":"UP"}]`),
			want:   "UP",
			wantOK: true,
		},
		{
			name:   "multiple entries first wins",
			raw:    json.RawMessage(`[{"operstate":"DOWN"},{"operstate":"UP"}]`),
			want:   "DOWN",
			wantOK: true,
		},
		{
			name:   "missing operstate",
			raw:    json.RawMessage(`[{"ifname":"eth0"}]`),
			want:   "",
			wantOK: false,
		},
		{
			name:   "empty array",
			raw:    json.RawMessage(`[]`),
			want:   "",
			wantOK: false,
		},
		{
			name:   "invalid json",
			raw:    json.RawMessage(`{`),
			want:   "",
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := extractOperStatus(tt.raw)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("extractOperStatus() = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestIsBridgeFDB(t *testing.T) {
	tests := []struct {
		name   string
		update netlink.NeighUpdate
		want   bool
	}{
		{
			name:   "bridge family",
			update: netlink.NeighUpdate{Neigh: netlink.Neigh{Family: syscall.AF_BRIDGE}},
			want:   true,
		},
		{
			name:   "master index set",
			update: netlink.NeighUpdate{Neigh: netlink.Neigh{MasterIndex: 10}},
			want:   true,
		},
		{
			name:   "master flag set",
			update: netlink.NeighUpdate{Neigh: netlink.Neigh{Flags: netlink.NTF_MASTER}},
			want:   true,
		},
		{
			name:   "non-bridge",
			update: netlink.NeighUpdate{},
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBridgeFDB(tt.update); got != tt.want {
				t.Fatalf("isBridgeFDB() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMergeAugments(t *testing.T) {
	doc := json.RawMessage(`{"interface":[{"name":"eth0","type":"infix-if-type:ethernet"},{"name":"br0","type":"infix-if-type:bridge"}]}`)

	eth := map[string]json.RawMessage{
		"eth0": json.RawMessage(`{"ethernet":{"speed":"1.000","duplex":"full"},"speed":"1000000000"}`),
	}
	bridges := map[string]iface.BridgeInfo{
		"br0": {Name: "br0", Index: 2, AgingTime: 300, Ports: []string{"eth0"}},
	}

	got := mergeAugments(doc, augments{ethernet: eth, bridges: bridges})

	var root map[string]any
	if err := json.Unmarshal(got, &root); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	ifaces := root["interface"].([]any)
	eth0 := ifaces[0].(map[string]any)
	if _, ok := eth0["ieee802-ethernet-interface:ethernet"]; !ok {
		t.Fatal("ethernet augment not merged into eth0")
	}

	br0 := ifaces[1].(map[string]any)
	bridge, ok := br0["infix-interfaces:bridge"]
	if !ok {
		t.Fatal("bridge augment not created for br0")
	}
	bridgeMap := bridge.(map[string]any)
	if bridgeMap["aging-time"] != float64(300) {
		t.Fatalf("aging-time = %v, want 300", bridgeMap["aging-time"])
	}
}

func TestMergeAugmentsNoOp(t *testing.T) {
	doc := json.RawMessage(`{"interface":[{"name":"lo"}]}`)
	got := mergeAugments(doc, augments{})
	if string(got) != string(doc) {
		t.Fatalf("expected no-op, got %s", string(got))
	}
}

func TestMergeAugmentsInvalidDoc(t *testing.T) {
	doc := json.RawMessage(`{invalid`)
	eth := map[string]json.RawMessage{"eth0": json.RawMessage(`{}`)}
	got := mergeAugments(doc, augments{ethernet: eth})
	if string(got) != string(doc) {
		t.Fatalf("expected passthrough on invalid doc, got %s", string(got))
	}
}

func TestTreeKey(t *testing.T) {
	if treeKey != "ietf-interfaces:interfaces" {
		t.Fatalf("treeKey = %q, want %q", treeKey, "ietf-interfaces:interfaces")
	}
}

func TestTransformMDB(t *testing.T) {
	// transformMDB receives the output of filterByMDBBridge: a flat array of entries
	raw := json.RawMessage(`[{"dev":"br0","port":"e3","grp":"224.1.1.1","state":"temp"},{"dev":"br0","port":"e4","grp":"224.1.1.1","state":"permanent"},{"dev":"br0","port":"e3","grp":"ff02::6a","state":"temp"}]`)

	result := transformMDB(raw)
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	filters, ok := result["multicast-filter"].([]map[string]any)
	if !ok {
		t.Fatalf("unexpected type: %T", result["multicast-filter"])
	}
	if len(filters) != 2 {
		t.Fatalf("expected 2 filters, got %d", len(filters))
	}

	if filters[0]["group"] != "224.1.1.1" {
		t.Fatalf("unexpected group: %v", filters[0]["group"])
	}

	out, _ := json.Marshal(result)
	if !json.Valid(out) {
		t.Fatalf("invalid JSON: %s", out)
	}
}

func TestTransformMDBEmpty(t *testing.T) {
	if transformMDB(json.RawMessage(`[]`)) != nil {
		t.Fatal("expected nil for empty")
	}
	if transformMDB(json.RawMessage(`[{"dev":"br0","port":"br0","grp":"ff02::6a","state":"temp"}]`)) == nil {
		t.Fatal("expected non-nil for router-only entry")
	}
}

func TestSTPFingerprintDeterministic(t *testing.T) {
	br1 := map[string]json.RawMessage{
		"br0": json.RawMessage(`{"root-id":"1.000.00:a0:85:00:01:00"}`),
		"br1": json.RawMessage(`{"root-id":"2.000.00:a0:85:00:02:00"}`),
	}
	br2 := map[string]json.RawMessage{
		"br1": json.RawMessage(`{"root-id":"2.000.00:a0:85:00:02:00"}`),
		"br0": json.RawMessage(`{"root-id":"1.000.00:a0:85:00:01:00"}`),
	}
	pt1 := map[string]json.RawMessage{"e1": json.RawMessage(`{"state":"forwarding"}`)}
	pt2 := map[string]json.RawMessage{"e1": json.RawMessage(`{"state":"forwarding"}`)}

	if stpFingerprint(br1, pt1) != stpFingerprint(br2, pt2) {
		t.Fatal("fingerprint must be independent of map iteration order")
	}

	br2["br0"] = json.RawMessage(`{"root-id":"8.000.00:a0:85:00:01:00"}`)
	if stpFingerprint(br1, pt1) == stpFingerprint(br2, pt2) {
		t.Fatal("fingerprint must change when STP data changes")
	}
}

func names(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var out []string
	for _, row := range decodeRows(raw) {
		out = append(out, rowString(row, "ifname"))
	}
	return out
}

// Rows are keyed by ifindex: a rename replaces the old row instead of
// leaving it behind, and a later delete leaves nothing.
func TestReplaceRowsByIfindexRenameThenDelete(t *testing.T) {
	links := json.RawMessage(`[{"ifindex":1,"ifname":"lo"},{"ifindex":5,"ifname":"foo"}]`)

	if got := nameByIndex(links, 5); got != "foo" {
		t.Fatalf("nameByIndex = %q, want foo", got)
	}

	links = replaceRows(links, "ifindex", 5, json.RawMessage(`[{"ifindex":5,"ifname":"bar"}]`))
	if got := names(t, links); !reflect.DeepEqual(got, []string{"lo", "bar"}) {
		t.Fatalf("after rename = %v, want [lo bar]", got)
	}

	links = replaceRows(links, "ifindex", 5, nil)
	if got := names(t, links); !reflect.DeepEqual(got, []string{"lo"}) {
		t.Fatalf("after delete = %v, want [lo]", got)
	}

	if got := string(replaceRows(links, "ifindex", 1, nil)); got != "[]" {
		t.Fatalf("empty result = %s, want []", got)
	}
}

func TestReplaceRowsByDev(t *testing.T) {
	neighs := json.RawMessage(`[{"dst":"10.0.0.1","dev":"eth0"},{"dst":"10.0.0.2","dev":"eth1"}]`)
	fresh := withField(json.RawMessage(`[{"dst":"10.0.0.9"}]`), "dev", "eth0")
	got := replaceRows(neighs, "dev", "eth0", fresh)

	var rows []map[string]string
	if err := json.Unmarshal(got, &rows); err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{{"dst": "10.0.0.2", "dev": "eth1"}, {"dst": "10.0.0.9", "dev": "eth0"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %v, want %v", rows, want)
	}
}

// A bridge whose last group left has no entry, so its filters go away.
func TestMDBByBridge(t *testing.T) {
	raw := json.RawMessage(`[{"mdb":[{"dev":"br0","port":"e1","grp":"239.1.1.1","state":"temp"},` +
		`{"dev":"br1","port":"e2","grp":"239.2.2.2","state":"permanent"}],"router":{}}]`)
	got := mdbByBridge(raw)
	if len(got) != 2 || got["br0"] == nil || got["br1"] == nil {
		t.Fatalf("got %v", got)
	}
	if got := mdbByBridge(json.RawMessage(`[{"mdb":[],"router":{}}]`)); len(got) != 0 {
		t.Fatalf("empty dump gave %v", got)
	}
}

func TestSetWireguardAllClearsAndSkipsUnchanged(t *testing.T) {
	m := New(nil, nil, nil, nil, tree.New(), nil, slog.Default())
	peer := map[string]json.RawMessage{"wg0": json.RawMessage(`{"peer-status":{}}`)}

	m.SetWireguardAll(peer)
	if m.wireguard["wg0"] == nil {
		t.Fatal("wg0 not staged")
	}
	before, _ := m.tree.Info(treeKey)
	m.SetWireguardAll(peer)
	if after, _ := m.tree.Info(treeKey); !after.LastUpdated.Equal(before.LastUpdated) {
		t.Fatal("unchanged WireGuard data rebuilt the document")
	}

	m.SetWireguardAll(nil)
	if len(m.wireguard) != 0 {
		t.Fatalf("wireguard staging not cleared: %v", m.wireguard)
	}
}

type noFiles struct{}

func (noFiles) Exists(string) bool              { return false }
func (noFiles) ReadFile(string) (string, error) { return "", os.ErrNotExist }
func (noFiles) ListDir(string) []string         { return nil }

// The startup sweep asks ethtool for ethernet ports only, not for the
// loopback, bridges or VLANs in the same dump.
func TestEthernetNames(t *testing.T) {
	dump := json.RawMessage(`[
		{"ifindex": 1, "ifname": "lo", "link_type": "loopback"},
		{"ifindex": 2, "ifname": "eth0", "link_type": "ether"},
		{"ifindex": 3, "ifname": "br0", "link_type": "ether", "linkinfo": {"info_kind": "bridge"}},
		{"ifindex": 4, "ifname": "eth0.10", "link_type": "ether", "linkinfo": {"info_kind": "vlan"}},
		{"ifindex": 5, "ifname": "eth1", "link_type": "ether"}
	]`)

	got := ethernetNames(dump, noFiles{})
	want := []string{"eth0", "eth1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ethernetNames = %v, want %v", got, want)
	}
}

// A delete of the old wifi0 handled after the new wifi0 took the name
// must not drop the new interface's name-keyed state.
func TestLateDeleteKeepsReusedName(t *testing.T) {
	m := New(nil, nil, nil, nil, tree.New(), nil, slog.Default())
	m.links = json.RawMessage(`[{"ifindex":14,"ifname":"wifi0"},{"ifindex":16,"ifname":"wifi0"}]`)
	m.wifi["wifi0"] = json.RawMessage(`{"station":{"ssid":"campus"}}`)

	m.removeInterface(14)

	if m.wifi["wifi0"] == nil {
		t.Fatal("late delete of the old wifi0 dropped the new one's wifi data")
	}
	if got := nameByIndex(m.links, 16); got != "wifi0" {
		t.Fatalf("new wifi0 row lost, links %s", m.links)
	}

	m.removeInterface(16)
	if m.wifi["wifi0"] != nil {
		t.Fatal("deleting the last wifi0 kept its wifi data")
	}
}

func TestLinkGone(t *testing.T) {
	for _, tc := range []struct {
		typ    uint16
		family uint8
		want   bool
	}{
		{syscall.RTM_DELLINK, syscall.AF_UNSPEC, true},
		{syscall.RTM_DELLINK, syscall.AF_BRIDGE, false},
		{syscall.RTM_NEWLINK, syscall.AF_UNSPEC, false},
	} {
		var u netlink.LinkUpdate
		u.Header.Type = tc.typ
		u.Family = tc.family
		if got := linkGone(u); got != tc.want {
			t.Errorf("linkGone(type %d, family %d) = %v, want %v", tc.typ, tc.family, got, tc.want)
		}
	}
}

func TestLinkRowFor(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`[{"ifindex":16,"ifname":"wifi0"}]`, true},
		{`[{}]`, false},
		{`[{"ifindex":14,"ifname":"wifi0"}]`, false},
		{`[{"ifindex":16}]`, false},
		{`[]`, false},
	} {
		if got := linkRowFor(json.RawMessage(tc.raw), 16); got != tc.want {
			t.Errorf("linkRowFor(%s) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestLastChangeStampsTransitionsOnly(t *testing.T) {
	m := New(nil, nil, nil, nil, tree.New(), nil, slog.Default())
	m.tree.Set(treeKey, json.RawMessage(`{"interface":[{"name":"e1","oper-status":"up"},{"name":"e2","oper-status":"down"}]}`))

	if got := m.OnDemand(); got != nil {
		t.Fatalf("no transitions yet, want nil overlay, got %s", got)
	}

	m.mu.Lock()
	m.lastOperStatus["e1"] = "DOWN"
	m.lastOperStatus["e2"] = "DOWN"
	m.updateOperStatus("e1", json.RawMessage(`[{"ifname":"e1","operstate":"UP"}]`))
	m.updateOperStatus("e2", json.RawMessage(`[{"ifname":"e2","operstate":"DOWN"}]`))
	m.mu.Unlock()

	var out struct {
		Interface []map[string]any `json:"interface"`
	}
	if err := json.Unmarshal(m.OnDemand(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Interface) != 2 {
		t.Fatalf("overlay must carry the whole list, got %d entries", len(out.Interface))
	}
	if _, ok := out.Interface[0]["last-change"].(string); !ok {
		t.Errorf("e1 changed state, want last-change, got %v", out.Interface[0])
	}
	if _, ok := out.Interface[1]["last-change"]; ok {
		t.Errorf("e2 kept its state, want no last-change, got %v", out.Interface[1])
	}

	m.mu.Lock()
	m.forgetName("e1")
	m.mu.Unlock()
	if got := m.OnDemand(); got != nil {
		t.Errorf("stamp must go with the interface, got %s", got)
	}
}

func TestOverlayStampsLastChange(t *testing.T) {
	doc := json.RawMessage(`{"interface":[{"name":"e1"},{"name":"e2"}]}`)
	changed := time.Now()
	stamps := map[string]time.Time{"e1": changed}

	out := overlay(doc, stamps, changed.Add(time.Minute), nil, nil, nil, nil, nil)
	want := changed.UTC().Format("2006-01-02T15:04:05+00:00")
	if !strings.Contains(string(out), `{"last-change":"`+want+`","name":"e1"}`) {
		t.Errorf("want %s on e1 in %s", want, out)
	}
	if !strings.Contains(string(out), `{"name":"e2"}`) {
		t.Errorf("e2 must be untouched in %s", out)
	}
	if got := overlay(json.RawMessage(`garbage`), stamps, changed, nil, nil, nil, nil, nil); got != nil {
		t.Errorf("bad doc must yield no overlay, got %s", got)
	}
}

func TestOverlayQueriers(t *testing.T) {
	doc := json.RawMessage(`{"interface":[
	 {"name":"br0","infix-interfaces:bridge":{"vlans":{"vlan":[
	   {"vid":10,"multicast":{"snooping":true}},
	   {"vid":20,"multicast":{"snooping":true}}]}}},
	 {"name":"br0.20","infix-interfaces:vlan":{"id":20,"lower-layer-if":"br0"}},
	 {"name":"br1","infix-interfaces:bridge":{"multicast":{"snooping":false}}},
	 {"name":"e1"}]}`)
	qs := []mcd.Querier{
		{Interface: "br0", Family: "ipv4", VID: 10, State: "up", Address: "10.0.0.1", Interval: 125, Version: 3},
		{Interface: "br0.20", Family: "ipv4", State: "proxy", Address: "0.0.0.0", Interval: 30, Version: 3},
	}

	var root struct {
		Interface []map[string]json.RawMessage `json:"interface"`
	}
	if err := json.Unmarshal(overlay(doc, nil, time.Now(), nil, func() []mcd.Querier { return qs }, nil, nil, nil), &root); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"br0": `{"vlans":{"vlan":[` +
			`{"multicast":{"active-querier":[{"address":"10.0.0.1","family":"ipv4","local":true,"query-interval":125,"version":3}],"querier":"auto","query-interval":125,"snooping":true},"vid":10},` +
			`{"multicast":{"active-querier":[{"address":"0.0.0.0","family":"ipv4","local":true,"query-interval":30,"version":3}],"querier":"proxy","query-interval":30,"snooping":true},"vid":20}]}}`,
		"br1": `{"multicast":{"querier":"off","snooping":false}}`,
	}
	for _, ifc := range root.Interface {
		var name string
		json.Unmarshal(ifc["name"], &name)
		if got, ok := ifc["infix-interfaces:bridge"]; ok && string(got) != want[name] {
			t.Errorf("%s:\n got  %s\n want %s", name, got, want[name])
		}
	}

	out := overlay(doc, nil, time.Now(), nil, nil, nil, nil, nil)
	if strings.Contains(string(out), "querier") {
		t.Errorf("no querier source must leave the bridges alone: %s", out)
	}
}

// sysfsFiles is a FileChecker serving ifalias files from a map.
type sysfsFiles map[string]string

func (f sysfsFiles) Exists(path string) bool { _, ok := f[path]; return ok }
func (f sysfsFiles) ListDir(string) []string { return nil }
func (f sysfsFiles) ReadFile(path string) (string, error) {
	if v, ok := f[path]; ok {
		return v, nil
	}
	return "", os.ErrNotExist
}

// A description set while the interface is down never reaches the link
// row, the provider must take it from sysfs on every read.
func TestOnDemandRefreshesDescriptionFromSysfs(t *testing.T) {
	fc := sysfsFiles{
		"/sys/class/net/wan/ifalias": "Uplink\n",
		"/sys/class/net/e2/ifalias":  "\n",
	}
	m := New(nil, nil, nil, nil, tree.New(), fc, slog.Default())
	m.tree.Set(treeKey, json.RawMessage(`{"interface":[`+
		`{"name":"wan"},`+
		`{"name":"e2","description":"stale"},`+
		`{"name":"eth0","description":"kept"}]}`))

	var out struct {
		Interface []map[string]any `json:"interface"`
	}
	if err := json.Unmarshal(m.OnDemand(), &out); err != nil {
		t.Fatal(err)
	}
	if got := out.Interface[0]["description"]; got != "Uplink" {
		t.Errorf("wan: want description from sysfs, got %v", got)
	}
	if got, ok := out.Interface[1]["description"]; ok {
		t.Errorf("e2: alias cleared in sysfs, want no description, got %v", got)
	}
	if got := out.Interface[2]["description"]; got != "kept" {
		t.Errorf("eth0: unreadable in sysfs, want link row value kept, got %v", got)
	}
}

// Counters change without link events, the provider must take them
// from sysfs on every read.
func TestOnDemandRefreshesStatisticsFromSysfs(t *testing.T) {
	fc := sysfsFiles{}
	for _, c := range iface.Counters {
		fc["/sys/class/net/lan1/statistics/"+c.File] = "0\n"
	}
	fc["/sys/class/net/lan1/statistics/rx_bytes"] = "123456\n"
	fc["/sys/class/net/lan1/statistics/tx_bytes"] = "7890\n"
	fc["/sys/class/net/lan1/statistics/rx_errors"] = "3\n"
	m := New(nil, nil, nil, nil, tree.New(), fc, slog.Default())
	m.tree.Set(treeKey, json.RawMessage(`{"interface":[`+
		`{"name":"lan1","statistics":{"in-octets":"64"}},`+
		`{"name":"veth0","statistics":{"in-octets":"64"}}]}`))

	var out struct {
		Interface []struct {
			Statistics json.RawMessage `json:"statistics"`
		} `json:"interface"`
	}
	if err := json.Unmarshal(m.OnDemand(), &out); err != nil {
		t.Fatal(err)
	}
	// counter64 is a string in JSON, counter32 a number
	want := `{"in-discards":0,"in-errors":3,"in-multicast-pkts":"0","in-octets":"123456","out-discards":0,"out-errors":0,"out-octets":"7890"}`
	if got := string(out.Interface[0].Statistics); got != want {
		t.Errorf("lan1: want %s from sysfs, got %s", want, got)
	}
	if got := string(out.Interface[1].Statistics); got != `{"in-octets":"64"}` {
		t.Errorf("veth0: unreadable in sysfs, want link row value kept, got %s", got)
	}
}

// LACP changes the state of a port without link events, the provider
// must take it from sysfs on every read.
func TestOnDemandRefreshesLACPFromSysfs(t *testing.T) {
	fc := sysfsFiles{
		"/sys/class/net/lag0/bonding/ad_aggregator":                  "2\n",
		"/sys/class/net/lag0/bonding/ad_actor_key":                   "9\n",
		"/sys/class/net/lag0/bonding/ad_partner_key":                 "9\n",
		"/sys/class/net/lag0/bonding/ad_partner_mac":                 "00:a0:85:00:01:02\n",
		"/sys/class/net/e2/bonding_slave/ad_aggregator_id":           "2\n",
		"/sys/class/net/e2/bonding_slave/ad_actor_oper_port_state":   "63\n",
		"/sys/class/net/e2/bonding_slave/ad_partner_oper_port_state": "63\n",
	}
	m := New(nil, nil, nil, nil, tree.New(), fc, slog.Default())
	m.tree.Set(treeKey, json.RawMessage(`{"interface":[`+
		`{"name":"lag0","infix-interfaces:lag":{"mode":"lacp","lacp":{"rate":"fast","aggregator-id":1,"partner-key":1,"partner-mac":"00:00:00:00:00:00"}}},`+
		`{"name":"e2","infix-interfaces:lag-port":{"lag":"lag0","state":"active","lacp":{"aggregator-id":1,"actor-state":["active","in_sync"],"partner-state":["active","short_timeout","aggregating","in_sync"]}}},`+
		`{"name":"e3","infix-interfaces:lag-port":{"lag":"lag0","state":"active","lacp":{"aggregator-id":1,"actor-state":["active"],"partner-state":["defaulted"]}}},`+
		`{"name":"e4","infix-interfaces:lag-port":{"lag":"lag1","state":"backup"}}]}`))

	var out struct {
		Interface []struct {
			Lag  json.RawMessage `json:"infix-interfaces:lag"`
			Port json.RawMessage `json:"infix-interfaces:lag-port"`
		} `json:"interface"`
	}
	if err := json.Unmarshal(m.OnDemand(), &out); err != nil {
		t.Fatal(err)
	}
	all := `["active","short_timeout","aggregating","in_sync","collecting","distributing"]`
	want := `{"lacp":{"actor-key":9,"aggregator-id":2,"partner-key":9,"partner-mac":"00:a0:85:00:01:02","rate":"fast"},"mode":"lacp"}`
	if got := string(out.Interface[0].Lag); got != want {
		t.Errorf("lag0: want %s from sysfs, got %s", want, got)
	}
	want = `{"lacp":{"actor-state":` + all + `,"aggregator-id":2,"partner-state":` + all + `},"lag":"lag0","state":"active"}`
	if got := string(out.Interface[1].Port); got != want {
		t.Errorf("e2: want %s from sysfs, got %s", want, got)
	}
	want = `{"lacp":{"actor-state":["active"],"aggregator-id":1,"partner-state":["defaulted"]},"lag":"lag0","state":"active"}`
	if got := string(out.Interface[2].Port); got != want {
		t.Errorf("e3: unreadable in sysfs, want link row value kept, got %s", got)
	}
	if got := string(out.Interface[3].Port); got != `{"lag":"lag1","state":"backup"}` {
		t.Errorf("e4: static LAG port, want no lacp container, got %s", got)
	}
}

const vlanBridgeLinks = `[
 {"ifindex":5,"ifname":"br0","operstate":"UP","linkinfo":{"info_kind":"bridge","info_data":{"vlan_filtering":1,"vlan_protocol":"802.1Q","mcast_snooping":1}}},
 {"ifindex":6,"ifname":"br1","operstate":"UP","linkinfo":{"info_kind":"bridge","info_data":{"vlan_filtering":0,"vlan_protocol":"802.1Q","mcast_snooping":0}}},
 {"ifindex":2,"ifname":"e1","operstate":"UP","master":"br0","linkinfo":{"info_slave_kind":"bridge","info_slave_data":{"state":"forwarding","fastleave":false,"multicast_router":1,"bcast_flood":true,"flood":true,"mcast_flood":true}}},
 {"ifindex":3,"ifname":"e2","operstate":"UP","master":"br0","linkinfo":{"info_slave_kind":"bridge","info_slave_data":{"state":"forwarding","fastleave":false,"multicast_router":1,"bcast_flood":true,"flood":true,"mcast_flood":true}}},
 {"ifindex":4,"ifname":"e9","operstate":"UP","master":"br1","linkinfo":{"info_slave_kind":"bridge","info_slave_data":{"state":"forwarding","fastleave":false,"multicast_router":1,"bcast_flood":true,"flood":true,"mcast_flood":true}}}
]`

func vlanAugments(t *testing.T) augments {
	t.Helper()
	return augments{
		bridges: iface.Bridges(json.RawMessage(vlanBridgeLinks)),
		vlans: iface.ParseVLANTable(json.RawMessage(`[
		 {"ifname":"br0","vlans":[{"vlan":1,"flags":["PVID","Egress Untagged"]},{"vlan":10}]},
		 {"ifname":"e1","vlans":[{"vlan":1,"flags":["PVID","Egress Untagged"]},{"vlan":10}]},
		 {"ifname":"e2","vlans":[{"vlan":10,"flags":["PVID"]}]},
		 {"ifname":"br1","vlans":[{"vlan":1,"flags":["PVID","Egress Untagged"]}]},
		 {"ifname":"e9","vlans":[{"vlan":1,"flags":["PVID","Egress Untagged"]}]}]`)),
		vlanGlobals: map[string][]iface.VLANGlobal{
			"br0": iface.ParseVLANGlobals(json.RawMessage(`[{"ifname":"br0","vlans":[{"vlan":1,"mcast_snooping":1},{"vlan":10,"mcast_snooping":1}]}]`)),
		},
		mdb: map[string]json.RawMessage{
			"br0": json.RawMessage(`[{"dev":"br0","port":"e1","grp":"224.1.1.1","vid":10,"state":"temp"},{"dev":"br0","port":"e2","grp":"224.1.1.1","vid":10,"state":"temp"},{"dev":"br0","port":"e1","grp":"ff02::6a","vid":1,"state":"temp"}]`),
			"br1": json.RawMessage(`[{"dev":"br1","port":"e9","grp":"224.2.2.2","state":"permanent"}]`),
		},
		rtrPorts: map[string][]string{"br1": {"e9"}},
	}
}

// A VLAN filtering bridge gets its VLANs with members and per-VLAN
// filters, and nothing at the bridge level (the YANG choice); it and
// its ports get their PVID.  A plain bridge keeps the bridge level
// multicast state and filters, and neither it nor its ports a PVID.
func TestMergeAugmentsBridgeVLANs(t *testing.T) {
	doc := iface.Transform(json.RawMessage(vlanBridgeLinks), nil, nil, noFiles{})
	got := mergeAugments(doc, vlanAugments(t))

	var root struct {
		Interface []map[string]json.RawMessage `json:"interface"`
	}
	if err := json.Unmarshal(got, &root); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	byName := make(map[string]map[string]json.RawMessage)
	for _, entry := range root.Interface {
		var name string
		json.Unmarshal(entry["name"], &name)
		byName[name] = entry
	}

	var br0 map[string]json.RawMessage
	if err := json.Unmarshal(byName["br0"]["infix-interfaces:bridge"], &br0); err != nil {
		t.Fatalf("br0 bridge augment: %v", err)
	}
	for _, key := range []string{"multicast", "multicast-filters"} {
		if _, ok := br0[key]; ok {
			t.Fatalf("VLAN filtering bridge must not carry bridge level %s: %s", key, br0[key])
		}
	}
	want := `{"proto":"ieee802-dot1q-types:c-vlan","vlan":[` +
		`{"multicast":{"snooping":true},"multicast-filters":{"multicast-filter":[{"group":"ff02::6a","ports":[{"port":"e1","state":"temporary"}]}]},"untagged":["br0","e1"],"vid":1},` +
		`{"multicast":{"snooping":true},"multicast-filters":{"multicast-filter":[{"group":"224.1.1.1","ports":[{"port":"e1","state":"temporary"},{"port":"e2","state":"temporary"}]}]},"tagged":["br0","e1","e2"],"vid":10}]}`
	if string(br0["vlans"]) != want {
		t.Fatalf("br0 vlans =\n%s\nwant\n%s", br0["vlans"], want)
	}

	var br1 map[string]json.RawMessage
	if err := json.Unmarshal(byName["br1"]["infix-interfaces:bridge"], &br1); err != nil {
		t.Fatalf("br1 bridge augment: %v", err)
	}
	if _, ok := br1["vlans"]; ok {
		t.Fatal("plain bridge must not carry vlans")
	}
	if string(br1["multicast"]) != `{"router-ports":["e9"],"snooping":false}` {
		t.Fatalf("br1 multicast = %s", br1["multicast"])
	}
	if !strings.Contains(string(br1["multicast-filters"]), `"224.2.2.2"`) {
		t.Fatalf("br1 multicast-filters = %s", br1["multicast-filters"])
	}

	bridgePort := func(name string) map[string]json.RawMessage {
		var port map[string]json.RawMessage
		if err := json.Unmarshal(byName[name]["infix-interfaces:bridge-port"], &port); err != nil {
			t.Fatalf("%s bridge-port: %v", name, err)
		}
		return port
	}
	if port := bridgePort("e2"); string(port["pvid"]) != "10" || string(port["bridge"]) != `"br0"` {
		t.Fatalf("e2 bridge-port = %s, want pvid 10 with the kernel fields kept", byName["e2"]["infix-interfaces:bridge-port"])
	}
	if port := bridgePort("e1"); string(port["pvid"]) != "1" {
		t.Fatalf("e1 pvid = %s, want 1", port["pvid"])
	}
	if _, ok := bridgePort("e9")["pvid"]; ok {
		t.Fatal("port of a plain bridge must not get a pvid")
	}
	if port := bridgePort("br0"); string(port["pvid"]) != "1" {
		t.Fatalf("br0 pvid = %s, want 1", port["pvid"])
	}
	if _, ok := byName["br1"]["infix-interfaces:bridge-port"]; ok {
		t.Fatal("plain bridge must not get a pvid")
	}
}

func TestRouterPorts(t *testing.T) {
	// `bridge -json -d mdb show`, iproute2 6.14 (mdb.c print_rtrs)
	raw := json.RawMessage(`[{"mdb":[{"index":5,"dev":"br0","port":"e1","grp":"224.1.1.1","state":"temp","flags":[],"vid":10}],` +
		`"router":{"br1":[{"port":"e9"},{"port":"e8"}],"br0":[]}}]`)
	want := map[string][]string{"br1": {"e9", "e8"}}
	if got := routerPorts(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("routerPorts = %v, want %v", got, want)
	}
	if got := routerPorts(json.RawMessage(`[{"mdb":[],"router":{}}]`)); len(got) != 0 {
		t.Fatalf("no router ports, got %v", got)
	}
}

func TestIsRouterMsg(t *testing.T) {
	brPortMsg := make([]byte, sizeofBrPortMsg)
	msg := func(attr uint16) syscall.NetlinkMessage {
		return syscall.NetlinkMessage{Data: append(brPortMsg, nl.NewRtAttr(int(attr), nil).Serialize()...)}
	}
	if !isRouterMsg(msg(mdbaRouter)) {
		t.Error("MDBA_ROUTER must be a router message")
	}
	if isRouterMsg(msg(1)) {
		t.Error("MDBA_MDB must not be a router message")
	}
	if isRouterMsg(syscall.NetlinkMessage{Data: []byte{0}}) {
		t.Error("a short message must not be a router message")
	}
}

func TestTransformMDBVID(t *testing.T) {
	raw := json.RawMessage(`[{"dev":"br0","port":"e1","grp":"224.1.1.1","vid":10,"state":"temp"},{"dev":"br0","port":"e2","grp":"ff02::6a","vid":20,"state":"temp"},{"dev":"br0","port":"e3","grp":"224.3.3.3","state":"permanent"}]`)

	got := transformMDBVID(raw, 10)
	filters := got["multicast-filter"].([]map[string]any)
	if len(filters) != 1 || filters[0]["group"] != "224.1.1.1" {
		t.Fatalf("vid 10 filters = %v", filters)
	}
	if transformMDBVID(raw, 30) != nil {
		t.Fatal("no entry for vid 30, want nil")
	}
	if all := transformMDB(raw)["multicast-filter"].([]map[string]any); len(all) != 3 {
		t.Fatalf("unfiltered got %d groups, want 3", len(all))
	}
}

func TestAppendInterfaces(t *testing.T) {
	doc := json.RawMessage(`{"interface":[{"name":"lo","if-index":1},{"name":"eth0","if-index":2}]}`)
	extra := map[string]json.RawMessage{
		"net1": json.RawMessage(`{"name":"net1","if-index":9,"statistics":{"in-octets":"18446744073709551615"}}`),
		"eth0": json.RawMessage(`{"name":"eth0","if-index":3}`),
		"net0": json.RawMessage(`{"name":"net0","if-index":8}`),
	}

	got := appendInterfaces(doc, extra)
	want := `{"interface":[{"name":"lo","if-index":1},{"name":"eth0","if-index":2},{"name":"net0","if-index":8},{"name":"net1","if-index":9,"statistics":{"in-octets":"18446744073709551615"}}]}`
	if string(got) != want {
		t.Fatalf("appendInterfaces =\n%s\nwant\n%s", got, want)
	}

	if got := appendInterfaces(doc, nil); string(got) != string(doc) {
		t.Fatalf("no extra must be a no-op, got %s", got)
	}
	if got := appendInterfaces(json.RawMessage(`{}`), map[string]json.RawMessage{"net0": json.RawMessage(`{"name":"net0"}`)}); string(got) != `{"interface":[{"name":"net0"}]}` {
		t.Fatalf("empty document got %s", got)
	}
}

func TestLinkCarrier(t *testing.T) {
	for _, tc := range []struct {
		row                        string
		eligible, adminUp, carrier bool
	}{
		{`{"ifname":"e1","link_type":"ether","flags":["BROADCAST","MULTICAST","UP","LOWER_UP"]}`, true, true, true},
		{`{"ifname":"e1","link_type":"ether","flags":["NO-CARRIER","BROADCAST","MULTICAST","UP"]}`, true, true, false},
		{`{"ifname":"e1","link_type":"ether","flags":["BROADCAST","MULTICAST"]}`, true, false, false},
		{`{"ifname":"sw1","link_type":"ether","flags":["UP","LOWER_UP"],"linkinfo":{"info_kind":"dsa"}}`, true, true, true},
		{`{"ifname":"lan1","link":"eth0","link_type":"ether","flags":["NO-CARRIER","UP"],"linkinfo":{"info_kind":"dsa"}}`, true, true, false},
		{`{"ifname":"veth0a","link":"veth0b","link_type":"ether","flags":["NO-CARRIER","UP"],"linkinfo":{"info_kind":"veth"}}`, true, true, false},
		{`{"ifname":"vlan10","link":"e1","link_type":"ether","flags":["UP","LOWER_UP"],"linkinfo":{"info_kind":"vlan"}}`, false, false, false},
		{`{"ifname":"br0","link_type":"ether","flags":["NO-CARRIER","UP"],"linkinfo":{"info_kind":"bridge"}}`, false, false, false},
		{`{"ifname":"lo","link_type":"loopback","flags":["LOOPBACK","UP","LOWER_UP"]}`, false, false, false},
	} {
		var row map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.row), &row); err != nil {
			t.Fatal(err)
		}
		e, a, c := linkCarrier(row)
		if e != tc.eligible || a != tc.adminUp || c != tc.carrier {
			t.Errorf("%s: got %v %v %v, want %v %v %v", tc.row, e, a, c, tc.eligible, tc.adminUp, tc.carrier)
		}
	}
}

// An interface up without carrier alarms after the hold-off, once;
// carrier within the hold-off cancels it, carrier or admin down clears
// it, and the first carrier after a restart clears whatever was left.
func TestTrackCarrier(t *testing.T) {
	linkDownHoldOff = 20 * time.Millisecond
	defer func() { linkDownHoldOff = 10 * time.Second }()

	m := New(nil, nil, nil, nil, tree.New(), nil, slog.Default())
	var mu sync.Mutex
	var log []string
	m.SetLinkAlarm(func(name string, down bool) {
		mu.Lock()
		defer mu.Unlock()
		log = append(log, fmt.Sprintf("%s=%v", name, down))
	})
	row := func(flags string) map[string]json.RawMessage {
		var r map[string]json.RawMessage
		json.Unmarshal([]byte(`{"ifname":"e1","link_type":"ether","flags":[`+flags+`]}`), &r)
		return r
	}
	up, noCarrier, adminDown := row(`"UP","LOWER_UP"`), row(`"NO-CARRIER","UP"`), row(`"BROADCAST"`)
	track := func(r map[string]json.RawMessage) {
		m.mu.Lock()
		m.trackCarrier("e1", r)
		m.mu.Unlock()
	}
	settle := func() { time.Sleep(3 * linkDownHoldOff) }

	track(noCarrier) // up, no cable at start: raise after the hold-off
	settle()
	track(noCarrier) // still: once
	settle()
	track(up) // cable in: clear
	track(noCarrier)
	track(up) // back within the hold-off: nothing
	settle()
	track(noCarrier) // lost for good: raise
	settle()
	track(adminDown) // taken down: clear
	settle()
	m.mu.Lock()
	m.forgetName("e1")
	m.mu.Unlock()

	mu.Lock()
	defer mu.Unlock()
	want := []string{"e1=true", "e1=false", "e1=true", "e1=false"}
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", log, want)
	}
}

func TestTrackCarrierRestartClearsLeftover(t *testing.T) {
	m := New(nil, nil, nil, nil, tree.New(), nil, slog.Default())
	var log []string
	m.SetLinkAlarm(func(name string, down bool) { log = append(log, fmt.Sprintf("%s=%v", name, down)) })
	var up map[string]json.RawMessage
	json.Unmarshal([]byte(`{"ifname":"e1","link_type":"ether","flags":["UP","LOWER_UP"]}`), &up)
	m.mu.Lock()
	m.trackCarrier("e1", up)
	m.trackCarrier("e1", up)
	m.mu.Unlock()
	if fmt.Sprint(log) != "[e1=false]" {
		t.Fatalf("calls = %v", log)
	}
}

func TestBatchSafe(t *testing.T) {
	for name, want := range map[string]bool{
		"eth0":    true,
		"br0.100": true,
		"":        false,
		"a#b":     false,
		`a"b`:     false,
		"a'b":     false,
		`eth0\`:   false,
		"a b":     false,
	} {
		if got := batchSafe(name); got != want {
			t.Errorf("batchSafe(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestOverlayRefreshesWifiStations(t *testing.T) {
	doc := json.RawMessage(`{"interface":[
		{"name":"wifi0","infix-interfaces:wifi":{"access-point":{"ssid":"a","stations":{"station":[
			{"mac-address":"02:00:00:00:00:02","signal-strength":-70,"rx-bytes":"1","standard":"11ax"},
			{"mac-address":"02:00:00:00:00:03","signal-strength":-60}]}}}},
		{"name":"wifi1","infix-interfaces:wifi":{"station":{"ssid":"a","bssid":"02:00:00:00:00:01","signal-strength":-80}}},
		{"name":"wifi2","infix-interfaces:wifi":{"station":{}}}]}`)
	asked := map[string]int{}
	calls := 0
	source := func(ifnames []string) map[string]map[string]map[string]any {
		calls++
		for _, ifname := range ifnames {
			asked[ifname]++
		}
		return map[string]map[string]map[string]any{
			"wifi0": {"02:00:00:00:00:02": {
				"signal-strength": -45, "rx-bytes": "900", "tx-retries": 7, "tx-failed": 1}},
			"wifi1": {"02:00:00:00:00:01": {
				"signal-strength": -50, "tx-speed": 8667, "rx-bytes": "5"}},
		}
	}

	var root struct {
		Interface []struct {
			Name string `json:"name"`
			Wifi struct {
				AP struct {
					Stations struct {
						Station []map[string]any `json:"station"`
					} `json:"stations"`
				} `json:"access-point"`
				Station map[string]any `json:"station"`
			} `json:"infix-interfaces:wifi"`
		} `json:"interface"`
	}
	if err := json.Unmarshal(overlay(doc, nil, time.Now(), nil, nil, nil, source, nil), &root); err != nil {
		t.Fatal(err)
	}

	stas := root.Interface[0].Wifi.AP.Stations.Station
	if stas[0]["signal-strength"] != float64(-45) || stas[0]["rx-bytes"] != "900" ||
		stas[0]["tx-retries"] != float64(7) || stas[0]["tx-failed"] != float64(1) {
		t.Errorf("station not refreshed from the kernel: %v", stas[0])
	}
	if stas[0]["standard"] != "11ax" {
		t.Errorf("standard lost: %v", stas[0])
	}
	if stas[1]["signal-strength"] != float64(-60) {
		t.Errorf("a station the kernel does not list must keep its values: %v", stas[1])
	}

	link := root.Interface[1].Wifi.Station
	if link["signal-strength"] != float64(-50) || link["tx-speed"] != float64(8667) {
		t.Errorf("station link not refreshed: %v", link)
	}
	if _, ok := link["rx-bytes"]; ok {
		t.Errorf("station link got a leaf it does not have: %v", link)
	}
	if asked["wifi2"] != 0 {
		t.Error("an unconnected station has no link to ask the kernel about")
	}
	if calls != 1 || asked["wifi0"] != 1 || asked["wifi1"] != 1 {
		t.Errorf("the kernel is asked once for all interfaces, got %d calls for %v", calls, asked)
	}
}

func TestPending(t *testing.T) {
	link := func(index int32, flags uint32) netlink.LinkUpdate {
		u := netlink.LinkUpdate{}
		u.Index = index
		u.Flags = flags
		u.Header.Type = syscall.RTM_NEWLINK
		return u
	}
	gone := func(index int32) netlink.LinkUpdate {
		u := link(index, 0)
		u.Header.Type = syscall.RTM_DELLINK
		return u
	}
	type want struct {
		index int32
		flags uint32
	}

	tests := []struct {
		name   string
		queued []netlink.LinkUpdate
		want   []want
	}{
		{"nothing queued", nil, []want{{4, 1}}},
		{"repeats of one interface", []netlink.LinkUpdate{link(4, 2), link(4, 3)}, []want{{4, 3}}},
		{"keeps the order of first arrival", []netlink.LinkUpdate{link(5, 1), link(4, 2), link(38, 1), link(5, 2)},
			[]want{{4, 2}, {5, 2}, {38, 1}}},
		{"a removal is not merged", []netlink.LinkUpdate{gone(4), link(4, 2), link(4, 3)},
			[]want{{4, 1}, {4, 0}, {4, 3}}},
		{"a removal ends the merging of every interface", []netlink.LinkUpdate{link(5, 1), gone(4), link(5, 2)},
			[]want{{4, 1}, {5, 1}, {4, 0}, {5, 2}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ch := make(chan netlink.LinkUpdate, 8)
			for _, u := range tc.queued {
				ch <- u
			}
			got := pending(link(4, 1), ch, linkKey)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d updates, want %d", len(got), len(tc.want))
			}
			for i, u := range got {
				if u.Index != tc.want[i].index || u.Flags != tc.want[i].flags {
					t.Errorf("update %d: index %d flags %d, want %v", i, u.Index, u.Flags, tc.want[i])
				}
			}
			if len(ch) != 0 {
				t.Errorf("%d updates left queued", len(ch))
			}
		})
	}
}

func TestPendingNeighsMergeFDB(t *testing.T) {
	fdb := func(index int) netlink.NeighUpdate {
		u := netlink.NeighUpdate{}
		u.Family = syscall.AF_BRIDGE
		u.LinkIndex = index
		return u
	}
	arp := func(index int) netlink.NeighUpdate {
		u := netlink.NeighUpdate{}
		u.Family = syscall.AF_INET
		u.LinkIndex = index
		return u
	}

	ch := make(chan netlink.NeighUpdate, 8)
	for _, u := range []netlink.NeighUpdate{fdb(5), arp(7), fdb(6), arp(7)} {
		ch <- u
	}
	got := pending(fdb(4), ch, neighKey)
	if len(got) != 2 || !isBridgeFDB(got[0]) || got[1].LinkIndex != 7 {
		t.Errorf("got %d updates, want one FDB update and one for index 7", len(got))
	}
}
