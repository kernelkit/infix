// SPDX-License-Identifier: MIT

package handlers

import (
	"bytes"
	"context"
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

// The check list as the device models it: a union with a word for the
// targets, a port that only exists with one method, typedef'd numbers.
var checkSchemaYang = map[string]string{
	"ietf-system.yang": `module ietf-system {
  yang-version 1.1; namespace "urn:test:system"; prefix sys;
  container system { leaf hostname { type string; } }
}`,
	"infix-system.yang": `module infix-system {
  yang-version 1.1; namespace "urn:test:infix-system"; prefix infix-sys;
  import ietf-system { prefix sys; }
  typedef ms { type int32; units "milliseconds"; }
  augment "/sys:system" {
    list connectivity-check { key name; description "Regular probe.";
      leaf name { type string { pattern '[a-z0-9-]+'; } description "Name of the check."; }
      leaf-list target { description "Address to probe.";
        type union { type string; type enumeration { enum default-gateway { description "The gateway of the default route."; } } } }
      leaf interface { type string; description "Interface to probe from."; }
      leaf method { description "How a target is probed.";
        type enumeration { enum icmp { description "Ping."; } enum tcp { description "TCP connection."; } } default icmp; }
      leaf port { when "../method = 'tcp'"; type uint16 { range "1..max"; } default 443; description "TCP port."; }
      leaf interval { type ms { range "100..3600000"; } default 10000; description "Time between probes."; }
      leaf timeout { type ms { range "10..60000"; } default 2000; description "Time to wait."; }
      leaf down-count { type uint8 { range "1..100"; } default 3; description "Failed probes."; }
      leaf up-count { type uint8 { range "1..100"; } default 3; description "Successful probes."; }
    }
  }
}`,
}

func checkSchemaCache(t *testing.T) *schema.Cache {
	t.Helper()
	dir := routingSchemaDir(t)
	for name, text := range checkSchemaYang {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := schema.NewCache(nil, dir, "")
	if err := c.LoadFromCache(); err != nil {
		t.Fatal(err)
	}
	return c
}

const checkSystemFixture = `{"ietf-system:system":{"infix-system:connectivity-check":[
 {"name":"web","target":["192.0.2.1"],"method":"tcp","port":8080},
 {"name":"internet","target":["192.0.2.1","default-gateway"],"interface":"wan","interval":1000}]}}`

const checkRoutesFixture = `{"ietf-routing:routing":{"control-plane-protocols":{"control-plane-protocol":[
 {"type":"infix-routing:static","name":"static","static-routes":{"ietf-ipv4-unicast-routing:ipv4":{"route":[
  {"destination-prefix":"10.0.0.0/8","next-hop":{"next-hop-address":"192.0.2.1"},"infix-routing:connectivity-check":"internet"}]}}}]}}}`

func checkHandler(t *testing.T) (*ConfigureConnectivityHandler, *testutil.MockFetcher) {
	t.Helper()
	rc := testutil.NewMockFetcher()
	for path, fixture := range map[string]string{
		"/ietf-system:system":         checkSystemFixture,
		cppConfigPath:                 checkRoutesFixture,
		"/ietf-interfaces:interfaces": routingIfacesFixture,
	} {
		var v any
		if err := json.Unmarshal([]byte(fixture), &v); err != nil {
			t.Fatal(err)
		}
		rc.SetResponse(candidatePath+path, v)
	}
	return &ConfigureConnectivityHandler{RC: rc, Schema: checkSchemaCache(t)}, rc
}

func checkSend(h func(http.ResponseWriter, *http.Request), method, name string, form url.Values) *httptest.ResponseRecorder {
	req := relayRequest(method, "/configure/connectivity", form)
	req.SetPathValue("name", name)
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

func lastPatch(t *testing.T, rc *testutil.MockFetcher) string {
	t.Helper()
	if len(rc.Patches) == 0 {
		t.Fatal("no patch sent")
	}
	got, _ := json.Marshal(rc.Patches[len(rc.Patches)-1].Body())
	return string(got)
}

func TestCheckRow(t *testing.T) {
	h, rc := checkHandler(t)
	mgr := h.Schema.Manager()
	checks, err := fetchChecks(context.Background(), rc)
	if err != nil || len(checks) != 2 || checks[0].Name != "internet" {
		t.Fatalf("checks %+v, %v", checks, err)
	}

	row := checkRow(mgr, checks[0], []string{"br0", "wan"}, checkDesc(mgr))
	if row.Addresses != "192.0.2.1" || len(row.Words) != 1 || !row.Words[0].Checked ||
		row.Words[0].Description != "The gateway of the default route." {
		t.Errorf("targets %q, words %+v", row.Addresses, row.Words)
	}
	if row.Method != "icmp" || !row.MethodDefault || row.ShowPort || row.PortMethods != "tcp" {
		t.Errorf("method %q default %v, port shown %v for %q", row.Method, row.MethodDefault, row.ShowPort, row.PortMethods)
	}
	if n := row.Nums[0]; n.Value != "1000" || n.Default || n.Lo != "100" || n.Hi != "3600000" {
		t.Errorf("interval %+v", n)
	}
	if n := row.Nums[1]; n.Value != "2000" || !n.Default {
		t.Errorf("timeout %+v", n)
	}

	row = checkRow(mgr, checks[1], nil, checkDesc(mgr))
	if !row.ShowPort || row.Port.Value != "8080" || row.Port.Default || row.Words[0].Checked {
		t.Errorf("tcp check %+v", row)
	}
}

func TestCheckPageRenders(t *testing.T) {
	h, _ := checkHandler(t)
	h.Template = realTemplates(t, nil, "layouts/*.html", "pages/configure-connectivity.html")
	req := httptest.NewRequest(http.MethodGet, "/configure/connectivity", nil)
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.Overview(w, req)
	body := w.Body.String()
	for _, want := range []string{
		`id="connectivity-checks"`,
		`hx-put="/configure/connectivity/internet"`,
		`name="word" value="default-gateway" checked`,
		`name="interval" value="1000"`,
		`id="check-add-dialog"`,
		`10.0.0.0/8`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if w.Code != http.StatusOK || bytes.Contains(w.Body.Bytes(), []byte("Could not read")) {
		t.Errorf("status %d", w.Code)
	}
}

func TestRoutePageOffersChecks(t *testing.T) {
	sys, rc := checkHandler(t)
	h := &ConfigureRoutesHandler{RC: rc, Schema: sys.Schema}
	h.Template = realTemplates(t, nil, "layouts/*.html", "pages/configure-routes.html")
	req := httptest.NewRequest(http.MethodGet, "/configure/routes", nil)
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.Overview(w, req)
	body := w.Body.String()
	if !strings.Contains(body, `<option value="internet" selected>internet</option>`) {
		t.Errorf("route does not show its check")
	}
	if strings.Contains(body, `id="connectivity-checks"`) {
		t.Errorf("checks card on the routing page")
	}
}

// A setting at its default is not written, and the entry is replaced
// so a target that was removed goes away.
func TestCheckSave(t *testing.T) {
	h, rc := checkHandler(t)
	w := checkSend(h.SaveCheck, http.MethodPut, "internet", url.Values{
		"addresses": {"198.51.100.1, 2001:db8::1"}, "word": {"default-gateway"},
		"method": {"icmp"}, "port": {"8080"},
		"interval": {"10000"}, "timeout": {"500"}, "down-count": {"3"}, "up-count": {"5"},
	})
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	got := lastPatch(t, rc)
	want := `"operation":"replace","target":"/ietf-system:system/infix-system:connectivity-check=internet",` +
		`"value":{"infix-system:connectivity-check":[{"name":"internet",` +
		`"target":["198.51.100.1","2001:db8::1","default-gateway"],"timeout":500,"up-count":5}]}`
	if !strings.Contains(got, want) {
		t.Errorf("patch\n got %s\nwant %s", got, want)
	}

	checkSend(h.SaveCheck, http.MethodPut, "web", url.Values{"addresses": {"192.0.2.1"}, "method": {"tcp"}, "port": {"8080"}})
	if got := lastPatch(t, rc); !strings.Contains(got, `"method":"tcp","name":"web","port":8080,"target":["192.0.2.1"]`) {
		t.Errorf("tcp patch %s", got)
	}

	for _, bad := range []url.Values{
		{},
		{"addresses": {"example.com"}},
		{"addresses": {"fe80::1%eth0"}},
		{"addresses": {"192.0.2.1"}, "interval": {"50"}},
		{"addresses": {"192.0.2.1"}, "timeout": {"soon"}},
	} {
		n := len(rc.Patches)
		if w := checkSend(h.SaveCheck, http.MethodPut, "web", bad); w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != n {
			t.Errorf("%v: status %d", bad, w.Code)
		}
	}
}

func TestCheckAdd(t *testing.T) {
	h, rc := checkHandler(t)
	w := checkSend(h.AddCheck, http.MethodPost, "", url.Values{"name": {"lan"}, "word": {"default-gateway"}})
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if got := lastPatch(t, rc); !strings.Contains(got, `"operation":"merge"`) ||
		!strings.Contains(got, `[{"name":"lan","target":["default-gateway"]}]`) {
		t.Errorf("patch %s", got)
	}
	for _, bad := range []url.Values{
		{"addresses": {"192.0.2.1"}},
		{"name": {"Not OK"}, "addresses": {"192.0.2.1"}},
		{"name": {"web"}, "addresses": {"192.0.2.1"}},
	} {
		if w := checkSend(h.AddCheck, http.MethodPost, "", bad); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%v: status %d", bad, w.Code)
		}
	}
}

func TestCheckDelete(t *testing.T) {
	h, rc := checkHandler(t)
	w := checkSend(h.DeleteCheck, http.MethodDelete, "internet", nil)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "10.0.0.0/8") || len(rc.Patches) != 0 {
		t.Errorf("check a route follows: status %d, %s", w.Code, w.Body)
	}
	if w := checkSend(h.DeleteCheck, http.MethodDelete, "web", nil); w.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if got := lastPatch(t, rc); !strings.Contains(got, `"operation":"remove","target":"/ietf-system:system/infix-system:connectivity-check=web"`) {
		t.Errorf("patch %s", got)
	}
}
