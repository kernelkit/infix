// SPDX-License-Identifier: MIT

package handlers

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"infix/webui/internal/testutil"
)

func TestDHCPSettingsClearFields(t *testing.T) {
	base := "/ietf-interfaces:interfaces/interface=e1/ietf-ip:"
	for _, tc := range []struct {
		name, text, flag, node, module string
	}{
		{"ipv4", "client-id", "arping", "ipv4/infix-dhcp-client:dhcp", "infix-dhcp-client:dhcp"},
		{"ipv6", "duid", "information-only", "ipv6/infix-dhcpv6-client:dhcp", "infix-dhcpv6-client:dhcp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rc := testutil.NewMockFetcher()
			h := &ConfigureInterfacesHandler{RC: rc}
			form := url.Values{tc.text: {""}, "route-preference": {""}}
			req := httptest.NewRequest("POST", "/configure/interfaces/e1/dhcp/settings", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetPathValue("name", "e1")
			if tc.name == "ipv4" {
				h.SaveIPv4DHCPSettings(httptest.NewRecorder(), req)
			} else {
				h.SaveIPv6DHCPSettings(httptest.NewRecorder(), req)
			}

			if len(rc.Patches) != 1 {
				t.Fatalf("patches %+v", rc.Patches)
			}
			var ops []string
			for _, e := range rc.Patches[0].Edits {
				ops = append(ops, e.Op+" "+e.Target)
				if e.Op == "merge" {
					v, _ := e.Value.(map[string]any)[tc.module].(map[string]any)
					if v[tc.flag] != false {
						t.Errorf("unticked %s: %+v", tc.flag, e.Value)
					}
				}
			}
			want := []string{
				"remove " + base + tc.node + "/" + tc.text,
				"remove " + base + tc.node + "/route-preference",
				"merge " + base + tc.node,
			}
			if strings.Join(ops, "\n") != strings.Join(want, "\n") {
				t.Errorf("edits:\n%s\nwant:\n%s", strings.Join(ops, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}
