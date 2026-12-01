// SPDX-License-Identifier: MIT

package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"infix/webui/internal/schema"
	"infix/webui/internal/testutil"
)

// br0 has two subnets and the ports e1 and e2, e6 is routed, and e7 has
// no address.
const wizIfacesFixture = `{"ietf-interfaces:interfaces":{"interface":[
 {"name":"br0","type":"infix-if-type:bridge","ietf-ip:ipv4":{"address":[
   {"ip":"192.168.1.1","prefix-length":24},{"ip":"10.1.0.1","prefix-length":16}]}},
 {"name":"e1","type":"infix-if-type:ethernet","infix-interfaces:bridge-port":{"bridge":"br0"}},
 {"name":"e2","type":"infix-if-type:ethernet","infix-interfaces:bridge-port":{"bridge":"br0"}},
 {"name":"e6","type":"infix-if-type:ethernet","ietf-ip:ipv4":{"address":[{"ip":"192.168.6.1","prefix-length":24}]}},
 {"name":"e7","type":"infix-if-type:ethernet"},
 {"name":"lo","type":"infix-if-type:loopback","ietf-ip:ipv4":{"address":[{"ip":"127.0.0.1","prefix-length":8}]}}]}}`

func wizIfaces(t *testing.T) []ifaceJSON {
	t.Helper()
	var w interfacesWrapper
	if err := json.Unmarshal([]byte(wizIfacesFixture), &w); err != nil {
		t.Fatal(err)
	}
	return w.Interfaces.Interface
}

// wizHandler has the interfaces of the fixture, and the DHCP server and
// relay agent given as JSON, "" for none.
func wizHandler(t *testing.T, srv, relay string) (*ConfigureDHCPHandler, *testutil.MockFetcher) {
	t.Helper()
	rc := testutil.NewMockFetcher()
	set := func(path, body string) {
		if body == "" {
			return
		}
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		rc.SetResponse(candidatePath+path, v)
	}
	set("/ietf-interfaces:interfaces", wizIfacesFixture)
	set(dhcpSrvPath, srv)
	set(relayPath, relay)
	return &ConfigureDHCPHandler{RC: rc, Schema: &schema.Cache{}}, rc
}

func wizPost(h *ConfigureDHCPHandler, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/configure/dhcp/wizard", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.Wizard(w, req)
	return w
}

// The wizard offers the interfaces a goal can use, and of their subnets
// those the server does not have.
func TestDHCPWizardOffers(t *testing.T) {
	var srv dhcpSrvWrapper
	var relay relayWrapper
	json.Unmarshal([]byte(`{"infix-dhcp-server:dhcp-server":{"subnet":[{"subnet":"192.168.1.0/24"}]}}`), &srv) //nolint:errcheck
	json.Unmarshal([]byte(`{"infix-dhcp-relay:dhcp-relay":{"interface":[{"name":"e6"}]}}`), &relay)            //nolint:errcheck
	wiz := buildDHCPWizard(*srv.Server, *relay.Relay, wizIfaces(t))

	names := func(list []wizIface) string {
		var out []string
		for _, i := range list {
			out = append(out, i.Name+" "+strings.Join(i.Subnets, ",")+" "+strings.Join(i.Ports, ","))
		}
		return strings.Join(out, "; ")
	}
	if got := names(wiz.Server); got != "br0 10.1.0.0/16 ; e6 192.168.6.0/24 " {
		t.Errorf("server: %q", got)
	}
	if got := names(wiz.Relay); got != "br0 192.168.1.0/24,10.1.0.0/16 " {
		t.Errorf("relay: %q", got)
	}
	if got := names(wiz.Bridged); got != "br0 192.168.1.0/24,10.1.0.0/16 e1,e2" {
		t.Errorf("bridged: %q", got)
	}

	tmpl := realTemplates(t, IfaceTemplateFuncs(), "layouts/*.html", "fragments/dhcp-wizard.html")
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "dhcp-wizard-dialog", wiz); err != nil {
		t.Fatalf("render: %v", err)
	}
	html := buf.String()
	for _, want := range []string{
		`name="server-iface" id="wiz-server-iface"`,
		`name="server-subnet" aria-label="Subnet of e6"`,
		`data-shown-by="wiz-ports-iface" data-shown-values="br0" >e1, e2</span>`,
		`name="chain-trusted" value="e2" disabled`,
		`name="relay-iface" value="br0" disabled`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("dialog lacks %s", want)
		}
	}
	if strings.Contains(html, `name="relay-iface" value="e6"`) {
		t.Errorf("dialog offers to relay from e6 again")
	}
}

// Each goal stages what its section of the manual describes, in one
// patch.
func TestDHCPWizardGoals(t *testing.T) {
	host := func(addr, port string) string {
		return `{"address":"` + addr + `","match":{"option82":{"circuit-id":{"str":"` + port + `"}}},"preempt":true}`
	}
	for _, tc := range []struct {
		name       string
		srv, relay string
		form       url.Values
		want       []string // the value of each edit
	}{
		{name: "server",
			form: url.Values{"goal": {"server"}, "server-iface": {"br0"}, "server-subnet": {"10.1.0.0/16"}},
			want: []string{`{"infix-dhcp-server:dhcp-server":{"subnet":[{"subnet":"10.1.0.0/16"}]}}`}},
		{name: "server that is disabled",
			srv:  `{"infix-dhcp-server:dhcp-server":{"enabled":false}}`,
			form: url.Values{"goal": {"server"}, "server-iface": {"e6"}, "server-subnet": {"192.168.6.0/24"}},
			want: []string{`{"infix-dhcp-server:dhcp-server":{"enabled":true,"subnet":[{"subnet":"192.168.6.0/24"}]}}`}},
		{name: "address per port",
			form: url.Values{"goal": {"ports"}, "ports-iface": {"br0"}, "ports-subnet": {"192.168.1.0/24"}, "first": {"192.168.1.11"}},
			want: []string{
				`{"infix-dhcp-server:dhcp-server":{"subnet":[{"host":[` + host("192.168.1.11", "e1") + `,` + host("192.168.1.12", "e2") + `],"subnet":"192.168.1.0/24"}]}}`,
				`{"infix-dhcp-relay:dhcp-relay":{"interface":[{"name":"br0"}],"option82":{},"server":[{"address":"127.0.0.1"}]}}`}},
		{name: "address per port, with other relay servers",
			relay: `{"infix-dhcp-relay:dhcp-relay":{"enabled":false,"server":[{"address":"192.168.2.2"}]}}`,
			form:  url.Values{"goal": {"ports"}, "ports-iface": {"br0"}, "ports-subnet": {"10.1.0.0/16"}, "first": {"10.1.0.11"}},
			want: []string{
				`{"infix-dhcp-server:dhcp-server":{"subnet":[{"host":[` + host("10.1.0.11", "e1") + `,` + host("10.1.0.12", "e2") + `],"subnet":"10.1.0.0/16"}]}}`,
				`{"infix-dhcp-relay:dhcp-relay":{"enabled":true,"interface":[{"name":"br0","server":[{"address":"127.0.0.1"}]}],"option82":{}}}`}},
		{name: "relay",
			form: url.Values{"goal": {"relay"}, "relay-iface": {"br0", "e6"}, "relay-server": {"192.168.2.2"}},
			want: []string{`{"infix-dhcp-relay:dhcp-relay":{"interface":[{"name":"br0"},{"name":"e6"}],"server":[{"address":"192.168.2.2"}]}}`}},
		{name: "relay with option 82",
			form: url.Values{"goal": {"relay"}, "relay-iface": {"e6"}, "relay-server": {"192.168.2.2"}, "relay-option82": {"on"}},
			want: []string{`{"infix-dhcp-relay:dhcp-relay":{"interface":[{"name":"e6"}],"option82":{},"server":[{"address":"192.168.2.2"}]}}`}},
		{name: "chain",
			form: url.Values{"goal": {"chain"}, "chain-iface": {"br0"}, "chain-server": {"192.168.2.2"}, "chain-trusted": {"e2", "e9"}},
			want: []string{`{"infix-dhcp-relay:dhcp-relay":{"interface":[{"name":"br0","port":[{"name":"e2","trusted":true}]}],"option82":{},"server":[{"address":"192.168.2.2"}]}}`}},
	} {
		h, rc := wizHandler(t, tc.srv, tc.relay)
		w := wizPost(h, tc.form)
		if w.Code != http.StatusNoContent || len(rc.Patches) != 1 {
			t.Errorf("%s: status %d, patches %d: %s", tc.name, w.Code, len(rc.Patches), w.Body)
			continue
		}
		var got []string
		for _, e := range rc.Patches[0].Edits {
			v, _ := json.Marshal(e.Value)
			got = append(got, e.Op+" "+string(v))
		}
		for i := range tc.want {
			tc.want[i] = "merge " + tc.want[i]
		}
		if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%s:\ngot  %s\nwant %s", tc.name, strings.Join(got, "\n     "), strings.Join(tc.want, "\n     "))
		}
	}
}

// With static hosts only, the pool the device gives a new subnet is
// removed in a second patch.
func TestDHCPWizardStaticOnly(t *testing.T) {
	h, rc := wizHandler(t, "", "")
	w := wizPost(h, url.Values{"goal": {"server"}, "server-iface": {"e6"}, "server-subnet": {"192.168.6.0/24"}, "static-only": {"on"}})
	if w.Code != http.StatusNoContent || len(rc.Patches) != 2 {
		t.Fatalf("status %d, patches %d: %s", w.Code, len(rc.Patches), w.Body)
	}
	if e := rc.Patches[1].Edits; len(e) != 1 || e[0].Op != "remove" || e[0].Target != dhcpSrvPath+"/subnet=192.168.6.0%2F24/pool" {
		t.Errorf("second patch %+v", e)
	}
}

// Nothing is written for a form that does not hold together.
func TestDHCPWizardRefuses(t *testing.T) {
	for _, tc := range []struct {
		form url.Values
		want string
	}{
		{url.Values{}, "select what to set up"},
		{url.Values{"goal": {"server"}, "server-iface": {"e7"}, "server-subnet": {"192.168.7.0/24"}}, "select a subnet of e7"},
		{url.Values{"goal": {"server"}, "server-iface": {"br0"}, "server-subnet": {"192.168.6.0/24"}}, "select a subnet of br0"},
		{url.Values{"goal": {"ports"}, "ports-iface": {"e6"}, "ports-subnet": {"192.168.6.0/24"}, "first": {"192.168.6.11"}}, "e6 has no bridge ports"},
		{url.Values{"goal": {"ports"}, "ports-iface": {"br0"}, "ports-subnet": {"192.168.1.0/24"}, "first": {"192.168.1.254"}}, "192.168.1.255 for port e2"},
		{url.Values{"goal": {"ports"}, "ports-iface": {"br0"}, "ports-subnet": {"192.168.1.0/24"}, "first": {"192.168.1.1"}}, "192.168.1.1 for port e1"},
		{url.Values{"goal": {"relay"}, "relay-iface": {"gone"}, "relay-server": {"192.168.2.2"}}, "select at least one interface"},
		{url.Values{"goal": {"relay"}, "relay-iface": {"e6"}, "relay-server": {"server.example.com"}}, "is not an IPv4 address"},
		{url.Values{"goal": {"chain"}, "chain-iface": {"gone"}, "chain-server": {"192.168.2.2"}}, "select an interface"},
	} {
		h, rc := wizHandler(t, "", "")
		w := wizPost(h, tc.form)
		if w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%v: status %d, patches %d: %s", tc.form, w.Code, len(rc.Patches), w.Body)
		}
	}
}

// A section that is not set up is one card that opens the wizard, and
// with neither set up the page is one such card.
func TestDHCPPageFolds(t *testing.T) {
	render := func(srv, relay string) string {
		h, _ := wizHandler(t, srv, relay)
		h.Template = realTemplates(t, IfaceTemplateFuncs(), "layouts/*.html", "fragments/dhcp-server.html",
			"fragments/dhcp-relay.html", "fragments/dhcp-wizard.html", "pages/configure-dhcp.html")
		var data cfgDHCPPageData
		h.load(httptest.NewRequest(http.MethodGet, "/configure/dhcp", nil).Context(), dhcpSrvCache(t).Manager(), &data)
		var buf bytes.Buffer
		if err := h.Template.ExecuteTemplate(&buf, "content", data); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	const subnet = `{"infix-dhcp-server:dhcp-server":{"subnet":[{"subnet":"192.168.1.0/24"}]}}`
	for _, tc := range []struct {
		name, srv, relay          string
		intro, srvFold, relayFold bool
	}{
		{name: "nothing", intro: true},
		{name: "both disabled", intro: true,
			srv:   `{"infix-dhcp-server:dhcp-server":{"enabled":false,"option":[{"id":"router","address":"auto"}]}}`,
			relay: `{"infix-dhcp-relay:dhcp-relay":{"enabled":false}}`},
		{name: "server only", srv: subnet, relayFold: true},
		{name: "relay only", relay: `{"infix-dhcp-relay:dhcp-relay":{"server":[{"address":"192.168.2.2"}]}}`, srvFold: true},
		{name: "both", srv: subnet, relay: `{"infix-dhcp-relay:dhcp-relay":{"interface":[{"name":"br0"}]}}`},
	} {
		html := render(tc.srv, tc.relay)
		for id, want := range map[string]bool{
			`id="dhcp-intro"`:                tc.intro,
			`<div id="dhcp-setup" hidden>`:   tc.intro,
			`id="relay-intro"`:               tc.relayFold,
			`<div id="relay-setup" hidden>`:  tc.relayFold,
			`id="server-intro"`:              tc.srvFold,
			`<div id="server-setup" hidden>`: tc.srvFold,
		} {
			if strings.Contains(html, id) != want {
				t.Errorf("%s: %s present is %v, want %v", tc.name, id, !want, want)
			}
		}
		if !strings.Contains(html, `<dialog id="dhcp-wizard"`) {
			t.Errorf("%s: no wizard", tc.name)
		}
	}
}
