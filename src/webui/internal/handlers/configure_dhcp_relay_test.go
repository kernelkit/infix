// SPDX-License-Identifier: MIT

package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infix/webui/internal/schema"
	"infix/webui/internal/testutil"
)

// A plain bridge br0 with e1 and e2, a VLAN filtering bridge br1 with
// e3 (PVID 10), e4 (PVID 20) and the trunk e5, VLAN interfaces on it,
// and the routed port e6.
const relayIfacesFixture = `{"ietf-interfaces:interfaces":{"interface":[
 {"name":"br0","type":"infix-if-type:bridge"},
 {"name":"br1","type":"infix-if-type:bridge","infix-interfaces:bridge":{"vlans":{"vlan":[
   {"vid":10,"untagged":["e3"],"tagged":["br1","e5"]},
   {"vid":20,"untagged":["e4"],"tagged":["br1","e5"]}]}}},
 {"name":"e1","type":"infix-if-type:ethernet","infix-interfaces:bridge-port":{"bridge":"br0"}},
 {"name":"e2","type":"infix-if-type:ethernet","infix-interfaces:bridge-port":{"bridge":"br0"}},
 {"name":"e3","type":"infix-if-type:ethernet","infix-interfaces:bridge-port":{"bridge":"br1","pvid":10}},
 {"name":"e4","type":"infix-if-type:ethernet","infix-interfaces:bridge-port":{"bridge":"br1","pvid":20}},
 {"name":"e5","type":"infix-if-type:ethernet","infix-interfaces:bridge-port":{"bridge":"br1"}},
 {"name":"e6","type":"infix-if-type:ethernet"},
 {"name":"lo","type":"infix-if-type:loopback"},
 {"name":"vlan10","type":"infix-if-type:vlan","infix-interfaces:vlan":{"id":10,"lower-layer-if":"br1"}},
 {"name":"vlan20","type":"infix-if-type:vlan","infix-interfaces:vlan":{"id":20,"lower-layer-if":"br1"}}]}}`

const relayFixture = `{"infix-dhcp-relay:dhcp-relay":{
 "server":[{"address":"192.168.2.2"},{"address":"10.0.0.1","port":1067}],
 "option82":{"remote-id":{"str":"switch-17"}},
 "interface":[
  {"name":"br0","port":[{"name":"e1","circuit-id":{"hex":"c0:ff:ee"}},{"name":"e2","enabled":false}]},
  {"name":"vlan10","port":[{"name":"e5","trusted":true}]},
  {"name":"e6","option82":false,"server":[{"address":"192.168.3.3"}]}]}}`

const relaySchemaYang = `module infix-dhcp-relay {
  yang-version 1.1; namespace "urn:test:relay"; prefix relay;
  container dhcp-relay {
    leaf enabled { type boolean; default true; description "Globally enable."; }
    list server { key address; leaf address { type string; } description "DHCP servers."; }
    container option82 { presence "on";
      leaf policy { type enumeration { enum keep; enum replace; enum drop; } default replace; description "Policy."; }
      container remote-id { choice id { default type;
        case type { leaf type { type enumeration { enum mac; enum gateway-address; enum hostname; } default mac; } }
        case str { leaf str { type string; } }
        case hex { leaf hex { type string; } } } } }
    list interface { key name; leaf name { type string; }
      list port { key name; leaf name { type string; }
        leaf trusted { type boolean; description "Trusted port."; } } }
  }
}`

func relayIfaces(t *testing.T) []ifaceJSON {
	t.Helper()
	var w interfacesWrapper
	if err := json.Unmarshal([]byte(relayIfacesFixture), &w); err != nil {
		t.Fatal(err)
	}
	return w.Interfaces.Interface
}

func relayConfig(t *testing.T) relayJSON {
	t.Helper()
	var w relayWrapper
	if err := json.Unmarshal([]byte(relayFixture), &w); err != nil {
		t.Fatal(err)
	}
	return *w.Relay
}

func relayManager(t *testing.T) *schema.Manager {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "infix-dhcp-relay.yang"), []byte(relaySchemaYang), 0o644); err != nil {
		t.Fatal(err)
	}
	mgr, err := schema.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func portNames(ports []relayPort) string {
	var out []string
	for _, p := range ports {
		n := p.Name
		if p.Tagged {
			n += "(t)"
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

// The ports follow the bridge and VLAN setup, as on the device.
func TestRelayBridgePorts(t *testing.T) {
	ifaces := relayIfaces(t)
	for _, tc := range []struct {
		name, ports, kind string
		bridged           bool
	}{
		{"br0", "e1 e2", "Bridge", true},
		{"vlan10", "e3 e5(t)", "VLAN 10 on br1", true},
		{"vlan20", "e4 e5(t)", "VLAN 20 on br1", true},
		{"br1", "", "Bridge", true}, // VLAN filtering, no PVID of its own
		{"e6", "", "Interface", false},
		{"gone", "", "Interface", false},
	} {
		ports, kind, bridged := relayBridgePorts(tc.name, ifaces)
		if got := portNames(ports); got != tc.ports || kind != tc.kind || bridged != tc.bridged {
			t.Errorf("%s: ports %q kind %q bridged %v", tc.name, got, kind, bridged)
		}
	}
}

func TestRelayPageRender(t *testing.T) {
	data := cfgRelayData{}
	buildRelayPage(relayManager(t), relayConfig(t), relayIfaces(t), &data)

	if len(data.Servers) != 2 || data.Servers[1].Port != 1067 || !data.Option82 || !data.Enabled {
		t.Errorf("settings %+v", data)
	}
	if data.RemoteID != "str" || data.RemoteIDValue != "switch-17" || data.Policy != "replace" {
		t.Errorf("option 82: remote-id %q %q policy %q", data.RemoteID, data.RemoteIDValue, data.Policy)
	}
	if got := strings.Join(data.Addable, " "); got != "br1 vlan20" {
		t.Errorf("addable %q", got)
	}
	if len(data.Interfaces) != 3 {
		t.Fatalf("interfaces %+v", data.Interfaces)
	}
	br0, vlan10, e6 := data.Interfaces[0], data.Interfaces[1], data.Interfaces[2]
	if br0.Summary() != "1 of 2" || br0.Ports[0].IDFmt != "hex" || br0.Ports[0].ID != "c0:ff:ee" || br0.Ports[1].Enabled {
		t.Errorf("br0 %+v", br0)
	}
	if vlan10.Summary() != "2 of 2, 1 trusted" || !vlan10.Ports[1].Tagged {
		t.Errorf("vlan10 %+v", vlan10)
	}
	if e6.Bridged || e6.Option82 || e6.ServerList() != "192.168.3.3" {
		t.Errorf("e6 %+v", e6)
	}

	tmpl := realTemplates(t, IfaceTemplateFuncs(), "layouts/*.html", "fragments/dhcp-relay.html", "fragments/dhcp-wizard.html")
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "dhcp-relay", data); err != nil {
		t.Fatalf("render: %v", err)
	}
	html := buf.String()
	for _, want := range []string{
		`name="cid-e1" value="c0:ff:ee"`,
		`name="trusted-e5" value="on" aria-label="e5 is trusted" checked`,
		`<option value="hostname" >hostname</option>`,
		`<option value="str" selected>str</option>`,
		`data-tip="Trusted port."`,
		`<option value="vlan20">vlan20</option>`,
		`hx-delete="/configure/dhcp/relay/servers/10.0.0.1"`,
		`hx-delete="/configure/dhcp/relay/interfaces/e6/servers/192.168.3.3"`,
		`hx-post="/configure/dhcp/relay/interfaces/br0/servers"`,
		`data-show="relay-server-add-vlan10"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

func relayRequest(method, target string, form url.Values) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// Only ports that differ from the defaults are written, and the entry
// replaces the one there but keeps its servers.
func TestRelaySaveInterface(t *testing.T) {
	rc := testutil.NewMockFetcher()
	rc.SetResponse(candidatePath+relayPath, map[string]any{"infix-dhcp-relay:dhcp-relay": map[string]any{
		"interface": []map[string]any{{"name": "br0", "server": []map[string]any{{"address": "192.168.3.3"}},
			"port": []map[string]any{{"name": "e9", "trusted": true}}}}}})
	h := &ConfigureDHCPRelayHandler{RC: rc}
	save := func(form url.Values) *httptest.ResponseRecorder {
		req := relayRequest(http.MethodPut, "/configure/dhcp/relay/interfaces/br0", form)
		req.SetPathValue("name", "br0")
		w := httptest.NewRecorder()
		h.SaveInterface(w, req)
		return w
	}

	w := save(url.Values{"port": {"e1"}, "cid-e1": {"zz"}, "cidfmt-e1": {"hex"}})
	if w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 || !strings.Contains(w.Body.String(), "circuit-id of e1") {
		t.Fatalf("bad hex: status %d, patches %d, %s", w.Code, len(rc.Patches), w.Body)
	}
	w = save(url.Values{
		"option82": {"on"},
		"port":     {"e1", "e2", "e3"},
		"relay-e1": {"on"}, "cid-e1": {" camera-18 "},
		"trusted-e2": {"on"}, "cid-e2": {"c0:ff:ee"}, "cidfmt-e2": {"hex"},
		"relay-e3": {"on"},
	})
	if w.Code != http.StatusNoContent || len(rc.Patches) != 1 {
		t.Fatalf("status %d, patches %d", w.Code, len(rc.Patches))
	}
	edit := rc.Patches[0].Edits[0]
	if edit.Op != "replace" || edit.Target != relayPath+"/interface=br0" {
		t.Errorf("edit %s %s", edit.Op, edit.Target)
	}
	got, _ := json.Marshal(edit.Value)
	want := `{"infix-dhcp-relay:interface":[{"name":"br0","port":[` +
		`{"circuit-id":{"str":"camera-18"},"name":"e1"},` +
		`{"circuit-id":{"hex":"c0:ff:ee"},"enabled":false,"name":"e2","trusted":true}],` +
		`"server":[{"address":"192.168.3.3"}]}]}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Option 82 is replaced, not merged, and the servers are left alone.
func TestRelaySaveSettings(t *testing.T) {
	rc := testutil.NewMockFetcher()
	var cur relayWrapper
	json.Unmarshal([]byte(relayFixture), &cur) //nolint:errcheck
	rc.SetResponse(candidatePath+relayPath, cur)
	h := &ConfigureDHCPRelayHandler{RC: rc}
	save := func(form url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.SaveSettings(w, relayRequest(http.MethodPost, "/configure/dhcp/relay/settings", form))
		return w
	}

	for _, bad := range []url.Values{
		{"option82": {"on"}, "remote-id": {"str"}},
		{"option82": {"on"}, "remote-id": {"hex"}, "remote-id-value": {"switch"}},
	} {
		if w := save(bad); w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
			t.Fatalf("%v: status %d, patches %d", bad, w.Code, len(rc.Patches))
		}
	}

	w := save(url.Values{"enabled": {"on"}, "option82": {"on"},
		"policy": {"keep"}, "remote-id": {"gateway-address"}, "remote-id-value": {"left over"}})
	if w.Code != http.StatusNoContent || len(rc.Patches) != 1 {
		t.Fatalf("status %d, patches %d", w.Code, len(rc.Patches))
	}
	var ops []string
	for _, e := range rc.Patches[0].Edits {
		ops = append(ops, e.Op+" "+e.Target)
	}
	wantOps := "remove " + relayPath + "/option82, merge " + relayPath
	if got := strings.Join(ops, ", "); got != wantOps {
		t.Errorf("edits %s", got)
	}
	got, _ := json.Marshal(rc.Patches[0].Edits[1].Value)
	want := `{"infix-dhcp-relay:dhcp-relay":{"enabled":true,"force-server-identity":false,` +
		`"option82":{"policy":"keep","remote-id":{"type":"gateway-address"}}}}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A server goes to the global list or to that of an interface.
func TestRelayServers(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureDHCPRelayHandler{RC: rc}
	add := func(iface string, form url.Values) *httptest.ResponseRecorder {
		req := relayRequest(http.MethodPost, "/configure/dhcp/relay/servers", form)
		req.SetPathValue("name", iface)
		w := httptest.NewRecorder()
		h.AddServer(w, req)
		return w
	}
	for _, bad := range []url.Values{
		{"address": {"example.com"}},
		{"address": {"2001:db8::1"}},
		{"address": {"192.168.2.2"}, "port": {"0"}},
	} {
		if w := add("", bad); w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
			t.Fatalf("%v: status %d, patches %d", bad, w.Code, len(rc.Patches))
		}
	}
	add("", url.Values{"address": {" 192.168.2.2 "}})
	add("br0", url.Values{"address": {"10.0.0.1"}, "port": {"1067"}})

	req := relayRequest(http.MethodDelete, "/configure/dhcp/relay/interfaces/br0/servers/10.0.0.1", nil)
	req.SetPathValue("name", "br0")
	req.SetPathValue("address", "10.0.0.1")
	h.DeleteServer(httptest.NewRecorder(), req)

	var got []string
	for _, p := range rc.Patches {
		v, _ := json.Marshal(p.Edits[0].Value)
		got = append(got, p.Edits[0].Op+" "+p.Edits[0].Target+" "+string(v))
	}
	want := []string{
		`merge ` + relayPath + `/server=192.168.2.2 {"infix-dhcp-relay:server":[{"address":"192.168.2.2"}]}`,
		`merge ` + relayPath + `/interface=br0/server=10.0.0.1 {"infix-dhcp-relay:server":[{"address":"10.0.0.1","port":1067}]}`,
		`remove ` + relayPath + `/interface=br0/server=10.0.0.1 null`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
