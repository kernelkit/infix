// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infix/webui/internal/schema"
)

// The shape of the real port choice: the bridge-port and lag-port cases
// augment it from their own modules, each with a when on the type.
var portSchemaYang = map[string]string{
	"iana-if-type.yang": `module iana-if-type {
  yang-version 1.1; namespace "urn:test:ianaift"; prefix ianaift;
  import ietf-interfaces { prefix if; }
  identity iana-interface-type { base if:interface-type; }
  identity ethernetCsmacd { base iana-interface-type; }
  identity ilan { base iana-interface-type; }
  identity l2vlan { base iana-interface-type; }
  identity bridge { base iana-interface-type; }
  identity ieee8023adLag { base iana-interface-type; }
  identity softwareLoopback { base iana-interface-type; }
  identity other { base iana-interface-type; }
}`,
	"infix-if-type.yang": `module infix-if-type {
  yang-version 1.1; namespace "urn:test:infix-ift"; prefix infix-ift;
  import iana-if-type { prefix ianaift; }
  identity infix-interface-type;
  identity ethernet { base infix-interface-type; base ianaift:ethernetCsmacd; }
  identity veth { base infix-interface-type; base ianaift:ilan; }
  identity vlan { base infix-interface-type; base ianaift:l2vlan; }
  identity bridge { base infix-interface-type; base ianaift:bridge; }
  identity lag { base infix-interface-type; base ianaift:ieee8023adLag; }
  identity loopback { base infix-interface-type; base ianaift:softwareLoopback; }
  identity dummy { base infix-interface-type; base ianaift:other; }
  identity wifi { base infix-interface-type; base ianaift:other; }
}`,
	"ietf-interfaces.yang": `module ietf-interfaces {
  yang-version 1.1; namespace "urn:test:if"; prefix if;
  identity interface-type;
  typedef interface-ref { type leafref { path "/if:interfaces/if:interface/if:name"; } }
  container interfaces { list interface { key name; leaf name { type string; }
    leaf type { type identityref { base interface-type; } } } }
}`,
	"infix-interfaces.yang": `module infix-interfaces {
  yang-version 1.1; namespace "urn:test:infix-if"; prefix infix-if;
  import ietf-interfaces { prefix if; }
  augment "/if:interfaces/if:interface" {
    choice port { }
    container vlan { leaf lower-layer-if { type if:interface-ref; } leaf id { type uint16; } }
  }
}`,
	"infix-if-bridge.yang": `module infix-if-bridge {
  yang-version 1.1; namespace "urn:test:infix-if-bridge"; prefix infix-br;
  import ietf-interfaces { prefix if; }
  import iana-if-type { prefix ianaift; }
  import infix-interfaces { prefix infix-if; }
  augment "/if:interfaces/if:interface/infix-if:port" {
    when "derived-from-or-self(if:type,'ianaift:bridge') or "+
         "derived-from-or-self(if:type,'ianaift:ethernetCsmacd') or "+
         "derived-from-or-self(if:type,'ianaift:ieee8023adLag') or "+
         "derived-from-or-self(if:type,'ianaift:l2vlan') or "+
         "derived-from-or-self(if:type,'ianaift:ilan')";
    case bridge-port { container bridge-port { leaf bridge { type if:interface-ref; } } }
  }
}`,
	"infix-if-lag.yang": `module infix-if-lag {
  yang-version 1.1; namespace "urn:test:infix-if-lag"; prefix infix-lag;
  import ietf-interfaces { prefix if; }
  import iana-if-type { prefix ianaift; }
  import infix-interfaces { prefix infix-if; }
  augment "/if:interfaces/if:interface/infix-if:port" {
    when "derived-from-or-self(if:type,'ianaift:ethernetCsmacd') or "+
         "derived-from-or-self(if:type,'ianaift:ilan')";
    case lag-port { container lag-port { leaf lag { type if:interface-ref; } } }
  }
}`,
}

func portSchema(t *testing.T) *schema.Manager {
	t.Helper()
	dir := t.TempDir()
	for name, text := range portSchemaYang {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := schema.NewCache(nil, dir, "")
	if err := c.LoadFromCache(); err != nil {
		t.Fatal(err)
	}
	if c.Manager() == nil {
		t.Fatal("schema not loaded")
	}
	return c.Manager()
}

func portIfaces(t *testing.T) []ifaceJSON {
	t.Helper()
	var ifaces []ifaceJSON
	if err := json.Unmarshal([]byte(`[
 {"name":"br0","type":"infix-if-type:bridge"},
 {"name":"br0.1","type":"infix-if-type:vlan","infix-interfaces:vlan":{"lower-layer-if":"br0","id":1}},
 {"name":"br0.1.5","type":"infix-if-type:vlan","infix-interfaces:vlan":{"lower-layer-if":"br0.1","id":5}},
 {"name":"e1","type":"infix-if-type:ethernet"},
 {"name":"e1.10","type":"infix-if-type:vlan","infix-interfaces:vlan":{"lower-layer-if":"e1","id":10}},
 {"name":"dummy0","type":"infix-if-type:dummy"},
 {"name":"lag0","type":"infix-if-type:lag"},
 {"name":"lo","type":"infix-if-type:loopback"},
 {"name":"veth0","type":"infix-if-type:veth"}
]`), &ifaces); err != nil {
		t.Fatal(err)
	}
	return ifaces
}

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
	got := strings.Join(portCandidatesFor(nil, "bridge", "br0", ifaces, map[string]membership{}), " ")
	if got != "e1 wifi1 wifi2" {
		t.Errorf("candidates %q", got)
	}
	got = strings.Join(portCandidatesFor(nil, "bridge", "br0", ifaces, map[string]membership{"wifi0": {master: "br0"}}), " ")
	if got != "e1 wifi0 wifi1 wifi2" {
		t.Errorf("a member stays listed: %q", got)
	}
}

func TestBridgePortsSkipVLANsOnTheBridge(t *testing.T) {
	got := strings.Join(portCandidatesFor(portSchema(t), "bridge", "br0", portIfaces(t), map[string]membership{}), " ")
	if got != "e1 e1.10 lag0 veth0" {
		t.Errorf("candidates %q", got)
	}
}

func TestLAGPortsFollowTheModel(t *testing.T) {
	got := strings.Join(portCandidatesFor(portSchema(t), "lag", "lag0", portIfaces(t), map[string]membership{}), " ")
	if got != "e1 veth0" {
		t.Errorf("candidates %q", got)
	}
}

func TestRowsShowOperationalStatus(t *testing.T) {
	h := &ConfigureInterfacesHandler{}
	cand := []ifaceJSON{{Name: "e1", Type: "infix-if-type:ethernet"}, {Name: "new0", Type: "infix-if-type:dummy"}}
	oper := []ifaceJSON{{Name: "e1", Type: "infix-if-type:ethernet", OperStatus: "up"}}
	rows := h.buildRows(cand, oper, nil)
	if rows[0].OperStatus != "up" || rows[1].OperStatus != "" {
		t.Errorf("status %q %q", rows[0].OperStatus, rows[1].OperStatus)
	}
}
