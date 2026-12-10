// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
	"infix/webui/internal/testutil"
)

func postBridgeForm(t *testing.T, h http.HandlerFunc, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("name", "br0")
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

func TestSaveBridgeSTPMergesFromBridge(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureInterfacesHandler{RC: rc}
	postBridgeForm(t, h.SaveBridgeSTP, "/configure/interfaces/br0/bridge/stp", url.Values{
		"stp-enabled":    {"on"},
		"stp-hello-time": {"3"},
	})
	// the merge, then a remove for each of the five settings left out
	if len(rc.Patches) != 1 || len(rc.Patches[0].Edits) != 6 {
		t.Fatalf("patches: %+v", rc.Patches)
	}
	for _, e := range rc.Patches[0].Edits[1:] {
		if e.Op != "remove" || !strings.Contains(e.Target, "/infix-interfaces:bridge/stp/") {
			t.Errorf("edit: %s %s", e.Op, e.Target)
		}
	}
	e := rc.Patches[0].Edits[0]
	if e.Op != "merge" || !strings.HasSuffix(e.Target, "/interface=br0/infix-interfaces:bridge") {
		t.Errorf("edit: %s %s", e.Op, e.Target)
	}
	if got, _ := json.Marshal(e.Value); string(got) != `{"infix-interfaces:bridge":{"stp":{"hello-time":3}}}` {
		t.Errorf("value: %s", got)
	}
}

func TestSaveBridgeSTPDisableRemoves(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureInterfacesHandler{RC: rc}
	postBridgeForm(t, h.SaveBridgeSTP, "/configure/interfaces/br0/bridge/stp", url.Values{"stp-hello-time": {"3"}})
	if len(rc.Patches) != 1 || len(rc.Patches[0].Edits) != 1 {
		t.Fatalf("patches: %+v", rc.Patches)
	}
	if e := rc.Patches[0].Edits[0]; e.Op != "remove" || !strings.HasSuffix(e.Target, "/infix-interfaces:bridge/stp") {
		t.Errorf("edit: %s %s", e.Op, e.Target)
	}
}

func TestSaveBridgeMulticastOffRemoves(t *testing.T) {
	rc := testutil.NewMockFetcher()
	rc.SetError("/ds/ietf-datastores:candidate/ietf-interfaces:interfaces/interface=br0/infix-interfaces:bridge/vlans",
		&restconf.Error{StatusCode: http.StatusNotFound})
	h := &ConfigureInterfacesHandler{RC: rc}
	postBridgeForm(t, h.SaveBridgeMulticast, "/configure/interfaces/br0/bridge/multicast", url.Values{})
	if len(rc.Patches) != 1 || len(rc.Patches[0].Edits) != 1 {
		t.Fatalf("patches: %+v", rc.Patches)
	}
	if e := rc.Patches[0].Edits[0]; e.Op != "remove" || !strings.HasSuffix(e.Target, "/infix-interfaces:bridge/multicast") {
		t.Errorf("edit: %s %s", e.Op, e.Target)
	}
}

func TestSaveBridgeMulticast(t *testing.T) {
	vlans := "/ds/ietf-datastores:candidate/ietf-interfaces:interfaces/interface=br0/infix-interfaces:bridge/vlans"
	form := url.Values{"snooping": {"on"}, "query-interval": {"130"}}

	rc := testutil.NewMockFetcher()
	rc.SetError(vlans, &restconf.Error{StatusCode: http.StatusNotFound})
	h := &ConfigureInterfacesHandler{RC: rc}
	postBridgeForm(t, h.SaveBridgeMulticast, "/configure/interfaces/br0/bridge/multicast", form)
	if len(rc.Patches) != 1 || len(rc.Patches[0].Edits) != 2 {
		t.Fatalf("802.1D patches: %+v", rc.Patches)
	}
	// the querier the form left out goes back to its default
	if e := rc.Patches[0].Edits[1]; e.Op != "remove" || !strings.HasSuffix(e.Target, "/infix-interfaces:bridge/multicast/querier") {
		t.Errorf("edit: %s %s", e.Op, e.Target)
	}
	e := rc.Patches[0].Edits[0]
	if e.Op != "merge" || !strings.HasSuffix(e.Target, "/interface=br0/infix-interfaces:bridge") {
		t.Errorf("edit: %s %s", e.Op, e.Target)
	}
	if got, _ := json.Marshal(e.Value); string(got) != `{"infix-interfaces:bridge":{"multicast":{"query-interval":130,"snooping":true}}}` {
		t.Errorf("value: %s", got)
	}

	rc = testutil.NewMockFetcher()
	rc.SetResponse(vlans, map[string]any{"infix-interfaces:vlans": map[string]any{}})
	h = &ConfigureInterfacesHandler{RC: rc}
	postBridgeForm(t, h.SaveBridgeMulticast, "/configure/interfaces/br0/bridge/multicast", form)
	if len(rc.Patches) != 0 {
		t.Errorf("802.1Q bridge patched: %+v", rc.Patches)
	}
}
