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

const meshIfaceFixture = `{"ietf-interfaces:interfaces":{"interface":[
{"name":"wifi0","type":"infix-if-type:wifi","oper-status":"up",
 "infix-interfaces:wifi":{"radio":"radio0","mesh-point":{"mesh-id":"backhaul"}}},
{"name":"wifi1","type":"infix-if-type:wifi","oper-status":"up",
 "infix-interfaces:wifi":{"radio":"radio1","access-point":{"ssid":"campus"}}}]}}`

// The detail page of a mesh point reads its paths with the
// get-mesh-paths action, an access point has none to read.
func TestInterfaceDetailMeshPaths(t *testing.T) {
	var actions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		switch {
		case r.Method == http.MethodPost:
			actions = append(actions, r.URL.Path)
			w.Write([]byte(`{"infix-interfaces:output":{"path":[` +
				`{"destination":"02:00:00:00:03:00","next-hop":"02:00:00:00:02:00",` +
				`"hop-count":2,"metric":7072,"active":true,"expires":4500},` +
				`{"destination":"02:00:00:00:02:00","next-hop":"02:00:00:00:02:00",` +
				`"hop-count":1,"metric":2215,"active":false,"expires":0}]}}`))
		case strings.HasSuffix(r.URL.Path, "ietf-interfaces:interfaces"):
			w.Write([]byte(meshIfaceFixture))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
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

	body := detail("wifi0")
	want := "/restconf/data/ietf-interfaces:interfaces/interface=wifi0" +
		"/infix-interfaces:wifi/mesh-point/get-mesh-paths"
	if len(actions) != 1 || actions[0] != want {
		t.Fatalf("wifi0 called %v", actions)
	}
	for _, s := range []string{"Mesh Paths", "02:00:00:00:03:00", "7072", "4.5 s", "<td>no</td>"} {
		if !strings.Contains(body, s) {
			t.Errorf("wifi0 detail lacks %q", s)
		}
	}
	if strings.Index(body, "02:00:00:00:02:00</td>") > strings.Index(body, "02:00:00:00:03:00</td>") {
		t.Error("wifi0 paths are not sorted by destination")
	}

	body = detail("wifi1")
	if len(actions) != 1 {
		t.Errorf("wifi1 called %v", actions[1:])
	}
	if strings.Contains(body, "Mesh Paths") {
		t.Error("wifi1 detail shows mesh paths")
	}
}
