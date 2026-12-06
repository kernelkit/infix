// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"infix/webui/internal/testutil"
)

func TestSaveLAGLeavesLACPModeToTheModel(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureInterfacesHandler{RC: rc}
	req := httptest.NewRequest(http.MethodPost, "/configure/interfaces/lag0/lag", strings.NewReader(url.Values{
		"mode": {"lacp"}, "lacp-mode": {""}, "lacp-rate": {"slow"},
	}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("name", "lag0")
	h.SaveLAG(httptest.NewRecorder(), req)
	if len(rc.Patches) != 1 || len(rc.Patches[0].Edits) != 2 {
		t.Fatalf("patches: %+v", rc.Patches)
	}
	e := rc.Patches[0].Edits
	if got, _ := json.Marshal(e[0].Value); string(got) != `{"infix-interfaces:lag":{"lacp":{"rate":"slow"},"mode":"lacp"}}` {
		t.Errorf("merge: %s", got)
	}
	if e[1].Op != "remove" || !strings.HasSuffix(e[1].Target, "/interface=lag0/infix-interfaces:lag/lacp/mode") {
		t.Errorf("edit: %s %s", e[1].Op, e[1].Target)
	}
}
