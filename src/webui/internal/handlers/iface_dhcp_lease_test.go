// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

const leaseIfaceFixture = `{"ietf-interfaces:interfaces":{"interface":[
{"name":"e1","type":"infix-if-type:ethernet","oper-status":"up",
 "ietf-ip:ipv4":{"address":[{"ip":"192.168.1.42","prefix-length":24,"origin":"dhcp"}],
  "infix-dhcp-client:dhcp":{"lease":{"state":"bound","server":"192.168.1.1","lease-time":86400,
   "acquired":"2026-12-10T09:14:02+00:00","expires":"2026-12-11T09:14:02+00:00",
   "router":["192.168.1.1"],"dns-server":["192.168.1.1","192.168.1.2"],"search":["example.com"]}}},
 "ietf-ip:ipv6":{"infix-dhcpv6-client:dhcp":{"lease":{"state":"bound","server":"fe80::1",
   "delegated-prefix":[{"prefix":"2001:db8:100::/56","valid-until":"2026-12-12T09:14:00+00:00"}]}}}},
{"name":"e2","type":"infix-if-type:ethernet","oper-status":"up",
 "ietf-ip:ipv4":{"infix-dhcp-client:dhcp":{"lease":{"state":"no-lease"}}}},
{"name":"e3","type":"infix-if-type:ethernet","oper-status":"up"}]}}`

func TestInterfaceDetailDHCPLease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		if strings.HasSuffix(r.URL.Path, "ietf-interfaces:interfaces") {
			w.Write([]byte(leaseIfaceFixture))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	tmpl := realTemplates(t, nil, "layouts/*.html", "pages/iface-detail.html",
		"fragments/iface-counters.html", "fragments/hw-detail.html")
	h := &InterfacesHandler{DetailTemplate: tmpl, CountersTemplate: tmpl, Schema: &schema.Cache{},
		RC: restconf.NewClient(srv.URL+"/restconf", false)}
	ctx := restconf.ContextWithCredentials(context.Background(),
		restconf.Credentials{Username: "admin", Password: "admin"})

	detail := func(name string) string {
		req := httptest.NewRequest(http.MethodGet, "/interfaces/"+name, nil).WithContext(ctx)
		req.SetPathValue("name", name)
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		h.Detail(w, req)
		return w.Body.String()
	}

	body := detail("e1")
	for _, s := range []string{"<h3>DHCP Client</h3>", "<td>bound</td>", "<td>192.168.1.1</td>",
		"<td>24h 0m</td>", "<td>192.168.1.1, 192.168.1.2</td>", "<td>example.com</td>",
		"<h3>DHCPv6 Client</h3>", "<td>fe80::1</td>", "2001:db8:100::/56, valid until "} {
		if !strings.Contains(body, s) {
			t.Errorf("e1 detail lacks %q", s)
		}
	}
	for _, s := range []string{"NTP server", "Hostname", "Renewed"} {
		if strings.Contains(body, s) {
			t.Errorf("e1 detail shows empty row %q", s)
		}
	}

	body = detail("e2")
	if !strings.Contains(body, "<td>no-lease</td>") || strings.Contains(body, "Server") {
		t.Error("e2 detail does not show a lone no-lease state")
	}

	if strings.Contains(detail("e3"), "DHCP") {
		t.Error("e3 detail shows a lease without a client")
	}
}
