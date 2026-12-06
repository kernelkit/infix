// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPortCandidatesSkipPlainStations(t *testing.T) {
	var ifaces []ifaceJSON
	if err := json.Unmarshal([]byte(`[
 {"name":"e1","type":"infix-if-type:ethernet"},
 {"name":"wifi0","type":"infix-if-type:wifi","infix-interfaces:wifi":{"station":{"ssid":"x"}}},
 {"name":"wifi1","type":"infix-if-type:wifi","infix-interfaces:wifi":{"station":{"ssid":"x","wds":true}}},
 {"name":"wifi2","type":"infix-if-type:wifi","infix-interfaces:wifi":{"access-point":{"ssid":"x"}}},
 {"name":"br0","type":"infix-if-type:bridge"}
]`), &ifaces); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(portCandidatesFor("br0", ifaces, map[string]membership{}), " ")
	if got != "e1 wifi1 wifi2" {
		t.Errorf("candidates %q", got)
	}
	got = strings.Join(portCandidatesFor("br0", ifaces, map[string]membership{"wifi0": {master: "br0"}}), " ")
	if got != "e1 wifi0 wifi1 wifi2" {
		t.Errorf("a member stays listed: %q", got)
	}
}
