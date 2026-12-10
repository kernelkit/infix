// SPDX-License-Identifier: MIT

package handlers

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"infix/webui/internal/testutil"
)

func TestSLAACIsModuleQualified(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureInterfacesHandler{RC: rc}
	form := url.Values{"slaac": {"true"}}
	req := httptest.NewRequest("POST", "/configure/interfaces/e1/ipv6/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("name", "e1")
	h.SaveIPv6Settings(httptest.NewRecorder(), req)

	if len(rc.Patches) != 1 {
		t.Fatalf("patches %+v", rc.Patches)
	}
	for _, e := range rc.Patches[0].Edits {
		if !strings.HasSuffix(e.Target, "autoconf") {
			continue
		}
		v, ok := e.Value.(map[string]any)
		if _, qualified := v["ietf-ip:autoconf"]; !ok || !qualified {
			t.Errorf("autoconf edit %+v", e)
		}
		return
	}
	t.Error("no autoconf edit")
}
