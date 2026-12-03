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

const dhcpSrvFixture = `{"infix-dhcp-server:dhcp-server":{
 "option":[{"id":"dns-server","address":"auto"},{"id":"ntp-server","address":"auto"},{"id":"domain","name":"example.com"}],
 "subnet":[
 {"subnet":"192.168.1.0/24","description":"Cameras",
  "option":[{"id":"router","address":"auto"},{"id":43,"hex":"c0:a8:01:01"},{"id":"dns-server","address":"192.168.1.53"}],
  "pool":{"start-address":"192.168.1.100","end-address":"192.168.1.200","lease-time":600},
  "host":[
   {"address":"192.168.1.10","match":{"mac-address":"00:11:22:33:44:55"},"hostname":"printer"},
   {"address":"192.168.1.11","match":{"client-id":{"hex":"c0:ff:ee"}}},
   {"address":"192.168.1.42","match":{"option82":{"circuit-id":{"str":"e2"},"remote-id":{"hex":"00:a0:85:00:01:00"}}},"preempt":true}]},
 {"subnet":"10.0.0.0/8","enabled":false,"pool":{"start-address":"10.0.0.10","end-address":"10.0.0.20","lease-time":"infinite"}}]}}`

const dhcpSrvIfacesFixture = `{"ietf-interfaces:interfaces":{"interface":[
 {"name":"br0","type":"infix-if-type:bridge","ietf-ip:ipv4":{"address":[{"ip":"192.168.1.1","prefix-length":24}]}}]}}`

// The option list and the match choice as the model has them.
const dhcpSrvSchemaYang = `module infix-dhcp-server {
  yang-version 1.1; namespace "urn:test:dhcp-server"; prefix dhcp-server;
  grouping options {
    list option { key id;
      leaf id { type union { type uint8; type enumeration {
        enum router; enum dns-server; enum ntp-server; enum domain; enum vendor-class; enum classless-static-route; } }
        description "DHCP option ID or number."; }
      choice value {
        case address-opt { when "id = 'router' or id = 'dns-server' or id = 'ntp-server'"; leaf address { type union { type string; type enumeration { enum auto; } } } }
        case name-opt { when "id = 'domain'"; leaf name { type string; } }
        case classless-route-opt { when "id = 'classless-static-route' or id = 121";
          list static-route { key destination; leaf destination { type string; } } }
        case hex-opt { leaf hex { type string; } }
        case default-opt { leaf string { type string; } } } } }
  container dhcp-server {
    uses options;
    list subnet { key subnet; leaf subnet { type string; }
      uses options;
      list host { key address; leaf address { type string; }
        container match { choice match { mandatory true;
          case mac-address { leaf mac-address { type string; } }
          case hostname { leaf hostname { type string; } }
          case client-id { container client-id { leaf str { type string; } } }
          case option82 { container option82 { leaf x { type string; } } } } } } } }
}`

func dhcpSrvCache(t *testing.T) *schema.Cache {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "infix-dhcp-server.yang"), []byte(dhcpSrvSchemaYang), 0o644); err != nil {
		t.Fatal(err)
	}
	c := schema.NewCache(nil, dir, "")
	if err := c.LoadFromCache(); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDHCPServerPageRender(t *testing.T) {
	var w dhcpSrvWrapper
	var ifs interfacesWrapper
	if err := json.Unmarshal([]byte(dhcpSrvFixture), &w); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(dhcpSrvIfacesFixture), &ifs); err != nil {
		t.Fatal(err)
	}
	data := cfgDHCPSrvData{}
	buildDHCPSrvPage(dhcpSrvCache(t).Manager(), *w.Server, ifs.Interfaces.Interface, &data)

	// What each option takes comes from the when expressions of the model
	k := data.Scope.Kinds
	if got := strings.Join(k.IDs, " "); got != "dns-server domain ntp-server router vendor-class" {
		t.Errorf("options offered %q", got)
	}
	if k.AddressList() != "dns-server ntp-server router" || k.FreeList() != "vendor-class" || k.Leaf["domain"] != "name" {
		t.Errorf("kinds %+v", k)
	}

	g := data.Scope
	if len(g.Options) != 3 || g.Options[0] != (dhcpOptRow{"dns-server", "auto"}) ||
		g.Options[1] != (dhcpOptRow{"ntp-server", "auto"}) || g.Options[2] != (dhcpOptRow{"domain", "example.com"}) {
		t.Errorf("global options %+v", g)
	}
	if len(data.Subnets) != 2 || !data.Enabled {
		t.Fatalf("page %+v", data)
	}
	cam, big := data.Subnets[0], data.Subnets[1]
	if cam.Pool() != "192.168.1.100 – 192.168.1.200" || cam.LeaseTime != "600" || cam.LeaseInfinite || cam.Iface != "br0" ||
		cam.Scope.Options[0] != (dhcpOptRow{"router", "auto"}) || cam.Scope.Options[1] != (dhcpOptRow{"43", "hex c0:a8:01:01"}) ||
		cam.Scope.Options[2] != (dhcpOptRow{"dns-server", "192.168.1.53"}) {
		t.Errorf("cameras %+v", cam)
	}
	var matches []string
	for _, h := range cam.Hosts {
		matches = append(matches, h.Match)
	}
	want := "mac-address 00:11:22:33:44:55; client-id hex c0:ff:ee; circuit-id e2, remote-id hex 00:a0:85:00:01:00"
	if got := strings.Join(matches, "; "); got != want || !cam.Hosts[2].Preempt {
		t.Errorf("hosts %q", got)
	}
	if h := cam.Hosts[2]; h.Kind != "option82" || h.CircuitID != "e2" || h.RemoteFmt != "hex" ||
		strings.Join(h.Kinds, " ") != "client-id hostname mac-address option82" {
		t.Errorf("host form %+v", h)
	}
	if big.Enabled || !big.LeaseInfinite || big.LeaseTime != "" || big.Iface != "" {
		t.Errorf("10/8 %+v", big)
	}

	tmpl := realTemplates(t, IfaceTemplateFuncs(), "layouts/*.html", "fragments/dhcp-server.html", "fragments/dhcp-wizard.html")
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "dhcp-server", data); err != nil {
		t.Fatalf("render: %v", err)
	}
	html := buf.String()
	for _, want := range []string{
		`hx-put="/configure/dhcp/server/subnets?subnet=192.168.1.0%2F24"`,
		`hx-put="/configure/dhcp/server/hosts?subnet=192.168.1.0%2F24&host=192.168.1.42"`,
		`hx-delete="/configure/dhcp/server/options?id=43&subnet=192.168.1.0%2F24"`,
		`hx-delete="/configure/dhcp/server/options?id=ntp-server"`,
		`hx-post="/configure/dhcp/server/options"`,
		`id="dhcp-lease-inf-1" checked`,
		`id="dhcp-static--1" >`, // the add dialog
		`hx-delete="/configure/dhcp/server/options?id=dns-server&subnet=192.168.1.0%2F24"`,
		`name="circuit-id" value="e2"`,
		`<option value="option82" selected>option82</option>`,
		`data-shown-values="dns-server ntp-server router"`,
		`name="word" value="auto" id="dhcp-opt-word-g" checked`,
		`No interface has an address in 10.0.0.0/8`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

func dhcpSrvRequest(method, target string, form url.Values) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// edits is the operations of the one patch a request made.
func dhcpSrvEdits(t *testing.T, rc *testutil.MockFetcher, w *httptest.ResponseRecorder, base string) (ops, value string) {
	t.Helper()
	if w.Code != http.StatusNoContent || len(rc.Patches) != 1 {
		t.Fatalf("status %d, patches %d: %s", w.Code, len(rc.Patches), w.Body)
	}
	var list []string
	edits := rc.Patches[0].Edits
	for _, e := range edits {
		list = append(list, e.Op+" "+strings.TrimPrefix(e.Target, base))
	}
	v, _ := json.Marshal(edits[len(edits)-1].Value)
	rc.Patches = nil
	return strings.Join(list, ", "), string(v)
}

// A save writes what the form shows and removes what it leaves empty,
// without touching the hosts and the other options.
func TestDHCPServerSaveSubnet(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureDHCPServerHandler{RC: rc, Schema: &schema.Cache{}}
	save := func(form url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.SaveSubnet(w, dhcpSrvRequest(http.MethodPut, "/configure/dhcp/server/subnets?subnet=192.168.1.0%2F24", form))
		return w
	}
	for _, bad := range []url.Values{
		{"pool-start": {"192.168.1.100"}},
		{"pool-start": {"192.168.2.100"}, "pool-end": {"192.168.1.200"}},
		{"pool-start": {"192.168.1.200"}, "pool-end": {"192.168.1.100"}},
		{"pool-start": {"192.168.1.100"}, "pool-end": {"192.168.1.200"}, "lease-time": {"soon"}},
	} {
		if w := save(bad); w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
			t.Fatalf("%v: status %d, patches %d", bad, w.Code, len(rc.Patches))
		}
	}

	base := dhcpSrvPath + "/subnet=192.168.1.0%2F24"
	ops, got := dhcpSrvEdits(t, rc, save(url.Values{"enabled": {"on"}, "pool-start": {"192.168.1.100"}, "pool-end": {"192.168.1.200"},
		"lease-time": {"600"}, "lease-infinite": {"on"}}), base)
	if ops != "remove /pool, remove /description, merge " {
		t.Errorf("edits %s", ops)
	}
	want := `{"infix-dhcp-server:subnet":[{"enabled":true,` +
		`"pool":{"end-address":"192.168.1.200","lease-time":"infinite","start-address":"192.168.1.100"},"subnet":"192.168.1.0/24"}]}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	ops, got = dhcpSrvEdits(t, rc, save(url.Values{"description": {"Cameras"}, "static-only": {"on"},
		"pool-start": {"192.168.1.100"}}), base)
	if ops != "remove /pool, merge " {
		t.Errorf("edits %s", ops)
	}
	want = `{"infix-dhcp-server:subnet":[{"description":"Cameras","enabled":false,"subnet":"192.168.1.0/24"}]}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Without a pool, the one the device gives a new subnet is removed again.
func TestDHCPServerAddSubnet(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureDHCPServerHandler{RC: rc, Schema: &schema.Cache{}}
	add := func(form url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.AddSubnet(w, dhcpSrvRequest(http.MethodPost, "/configure/dhcp/server/subnets", form))
		return w
	}
	if w := add(url.Values{"subnet": {"192.168.1.1/24"}}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("host bits set: status %d", w.Code)
	}
	_, got := dhcpSrvEdits(t, rc, add(url.Values{"subnet": {"192.168.1.0/24"},
		"pool-start": {"192.168.1.100"}, "pool-end": {"192.168.1.250"}}), "")
	want := `{"infix-dhcp-server:dhcp-server":{"subnet":[{"pool":{"end-address":"192.168.1.250",` +
		`"start-address":"192.168.1.100"},"subnet":"192.168.1.0/24"}]}}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	if w := add(url.Values{"subnet": {"192.168.1.0/24"}, "static-only": {"on"}}); w.Code != http.StatusNoContent || len(rc.Patches) != 2 {
		t.Fatalf("static hosts only: status %d, patches %d", w.Code, len(rc.Patches))
	}
	if e := rc.Patches[1].Edits; len(e) != 1 || e[0].Op != "remove" || e[0].Target != dhcpSrvPath+"/subnet=192.168.1.0%2F24/pool" {
		t.Errorf("second patch %+v", e)
	}
}

// The model decides which leaf an option value goes in.
func TestDHCPServerOptions(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureDHCPServerHandler{RC: rc, Schema: dhcpSrvCache(t)}
	add := func(query string, form url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.AddOption(w, dhcpSrvRequest(http.MethodPost, "/configure/dhcp/server/options"+query, form))
		return w
	}
	for _, bad := range []url.Values{
		{"id": {"classless-static-route"}, "value": {"x"}},
		{"id": {"ntp-server"}, "value": {"pool.ntp.org"}},
		{"id": {"domain"}},
		{"id": {"vendor-class"}, "value": {"infix"}, "format": {"hex"}},
	} {
		if w := add("", bad); w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
			t.Fatalf("%v: status %d, patches %d", bad, w.Code, len(rc.Patches))
		}
	}
	for _, tc := range []struct {
		query string
		form  url.Values
		ops   string
		want  string
	}{
		{"", url.Values{"id": {"ntp-server"}, "word": {"auto"}},
			"remove /option=ntp-server, merge /option=ntp-server", `{"address":"auto","id":"ntp-server"}`},
		{"", url.Values{"id": {"router"}, "value": {"192.168.1.1"}},
			"remove /option=router, merge /option=router", `{"address":"192.168.1.1","id":"router"}`},
		{"", url.Values{"id": {"domain"}, "value": {"example.com"}},
			"remove /option=domain, merge /option=domain", `{"id":"domain","name":"example.com"}`},
		{"?subnet=192.168.1.0%2F24", url.Values{"id": {"vendor-class"}, "value": {"c0:ff:ee"}, "format": {"hex"}},
			"remove /subnet=192.168.1.0%2F24/option=vendor-class, merge /subnet=192.168.1.0%2F24/option=vendor-class",
			`{"hex":"c0:ff:ee","id":"vendor-class"}`},
		{"", url.Values{"id": {"vendor-class"}, "value": {"infix"}},
			"remove /option=vendor-class, merge /option=vendor-class", `{"id":"vendor-class","string":"infix"}`},
	} {
		ops, got := dhcpSrvEdits(t, rc, add(tc.query, tc.form), dhcpSrvPath)
		if ops != tc.ops || got != `{"infix-dhcp-server:option":[`+tc.want+`]}` {
			t.Errorf("%v:\n%s\n%s", tc.form, ops, got)
		}
	}
}

func TestDHCPServerHosts(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureDHCPServerHandler{RC: rc, Schema: &schema.Cache{}}
	add := func(form url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.AddHost(w, dhcpSrvRequest(http.MethodPost, "/configure/dhcp/server/hosts?subnet=192.168.1.0%2F24", form))
		return w
	}
	for _, bad := range []url.Values{
		{"address": {"192.168.2.42"}, "match": {"mac-address"}, "match-value": {"00:11:22:33:44:55"}},
		{"address": {"192.168.1.42"}, "match": {"mac-address"}},
		{"address": {"192.168.1.42"}, "match": {"option82"}},
		{"address": {"192.168.1.42"}, "match": {"option82"}, "circuit-id": {"port2"}, "circuit-id-fmt": {"hex"}},
		{"address": {"192.168.1.42"}},
	} {
		if w := add(bad); w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
			t.Fatalf("%v: status %d, patches %d", bad, w.Code, len(rc.Patches))
		}
	}

	base := dhcpSrvPath + "/subnet=192.168.1.0%2F24"
	for _, tc := range []struct {
		form url.Values
		want string
	}{
		{url.Values{"address": {"192.168.1.42"}, "match": {"option82"}, "circuit-id": {"e2"}, "preempt": {"on"},
			"remote-id": {"00:a0:85:00:01:00"}, "remote-id-fmt": {"hex"}},
			`{"address":"192.168.1.42","match":{"option82":{"circuit-id":{"str":"e2"},"remote-id":{"hex":"00:a0:85:00:01:00"}}},"preempt":true}`},
		{url.Values{"address": {"192.168.1.11"}, "match": {"client-id"}, "match-value": {"c0:ff:ee"}, "match-value-fmt": {"hex"}},
			`{"address":"192.168.1.11","match":{"client-id":{"hex":"c0:ff:ee"}},"preempt":false}`},
	} {
		_, got := dhcpSrvEdits(t, rc, add(tc.form), base)
		if want := `{"infix-dhcp-server:subnet":[{"host":[` + tc.want + `],"subnet":"192.168.1.0/24"}]}`; got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}

	// An edit replaces the match, and takes the hostname away when emptied
	w := httptest.NewRecorder()
	h.SaveHost(w, dhcpSrvRequest(http.MethodPut, "/configure/dhcp/server/hosts?subnet=192.168.1.0%2F24&host=192.168.1.10",
		url.Values{"match": {"hostname"}, "match-value": {"printer"}}))
	ops, got := dhcpSrvEdits(t, rc, w, base)
	if ops != "remove /host=192.168.1.10/match, remove /host=192.168.1.10/hostname, merge " {
		t.Errorf("edits %s", ops)
	}
	if want := `{"infix-dhcp-server:subnet":[{"host":[{"address":"192.168.1.10","match":{"hostname":"printer"},"preempt":false}],"subnet":"192.168.1.0/24"}]}`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
