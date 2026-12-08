// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestGroupDHCPLeases(t *testing.T) {
	subnets := []DHCPSubnet{
		{Subnet: "192.168.10.0/24", Description: "guest"},
		{Subnet: "192.168.2.0/24"},
		{Subnet: "10.0.0.0/24"},
	}
	leases := []DHCPLease{
		{Address: "192.168.2.100"},
		{Address: "192.168.10.5"},
		{Address: "172.16.0.1"},
		{Address: "192.168.2.20"},
		{Address: "192.168.2.3"},
	}

	got := groupDHCPLeases(subnets, leases)

	var order []string
	for _, g := range got {
		order = append(order, g.Subnet+":")
		for _, l := range g.Leases {
			order = append(order, l.Address)
		}
	}
	want := []string{
		"192.168.2.0/24:", "192.168.2.3", "192.168.2.20", "192.168.2.100",
		"192.168.10.0/24:", "192.168.10.5",
		":", "172.16.0.1",
	}
	if !reflect.DeepEqual(order, want) {
		t.Errorf("want %v, got %v", want, order)
	}
}

func TestParseDHCPRelay(t *testing.T) {
	const oper = `{"infix-dhcp-relay:dhcp-relay": {
	  "server": [{"address": "192.168.2.2", "statistics": {"requests-sent": 4, "replies-received": 3}}],
	  "interface": [
	    {"name": "br0", "gateway-address": "192.168.1.1",
	     "statistics": {"requests-received": 5},
	     "port": [
	       {"name": "e1", "statistics": {"requests-received": 3, "requests-relayed": 2, "requests-dropped": 1, "replies-relayed": 2},
	        "client": {"phys-address": "02:00:00:00:00:aa", "address": "192.168.1.42"}},
	       {"name": "e8", "enabled": false}
	     ]},
	    {"name": "e5", "statistics": {"requests-received": 1},
	     "client": {"phys-address": "02:00:00:00:00:cc"},
	     "server": [{"address": "10.0.9.9"}]}
	  ]}}`

	var raw dhcpRelayRaw
	if err := json.Unmarshal([]byte(oper), &raw); err != nil {
		t.Fatal(err)
	}
	got := parseDHCPRelay(raw)

	want := &DHCPRelayData{
		Enabled: true,
		Interfaces: []DHCPRelayInterface{
			// The configured but disabled port e8 has no state
			{Name: "br0", Gateway: "192.168.1.1", Ports: []DHCPRelayPort{
				{Name: "e1", Requests: 3, Relayed: 2, Dropped: 1, Replies: 2,
					Client: "02:00:00:00:00:aa", Address: "192.168.1.42"},
			}},
			// Not a bridge, and no address yet
			{Name: "e5", Ports: []DHCPRelayPort{
				{Requests: 1, Client: "02:00:00:00:00:cc"},
			}},
		},
		Servers: []DHCPRelayServer{
			{Address: "192.168.2.2", Requests: 4, Replies: 3},
			{Address: "10.0.9.9", Interface: "e5"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("want %+v, got %+v", want, got)
	}

	if parseDHCPRelay(dhcpRelayRaw{}) != nil {
		t.Error("relay state without an interface")
	}
}
