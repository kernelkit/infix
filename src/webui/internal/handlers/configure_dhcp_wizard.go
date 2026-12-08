// SPDX-License-Identifier: MIT

package handlers

import (
	"cmp"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"infix/webui/internal/restconf"
)

// wizIface is an interface the wizard can set DHCP up on.
type wizIface struct {
	Name    string
	Subnets []string // of its IPv4 addresses
	Ports   []string // the bridge ports it relays from, none when not on a bridge
}

// cfgDHCPWizard is what the setup wizard of the Configure > DHCP Services page
// offers.  Each list is the interfaces one of its goals can use.
type cfgDHCPWizard struct {
	Server  []wizIface // with the subnets the server does not have
	Bridged []wizIface // not relayed from, with bridge ports
	Relay   []wizIface // not relayed from
	Desc    map[string]string
}

// ifaceSubnets returns the IPv4 addresses of the interface and the
// subnet each is in.
func ifaceSubnets(i ifaceJSON) (addrs []netip.Addr, subnets []netip.Prefix) {
	if i.IPv4 == nil {
		return nil, nil
	}
	for _, a := range i.IPv4.Address {
		ip, err := netip.ParseAddr(a.IP)
		if err != nil || !ip.Is4() {
			continue
		}
		if pfx, err := ip.Prefix(int(a.PrefixLength)); err == nil {
			addrs, subnets = append(addrs, ip), append(subnets, pfx)
		}
	}
	return addrs, subnets
}

func buildDHCPWizard(srv dhcpSrvJSON, relay relayJSON, ifaces []ifaceJSON) cfgDHCPWizard {
	var wiz cfgDHCPWizard
	for _, i := range ifaces {
		_, subnets := ifaceSubnets(i)
		if len(subnets) == 0 || !relayable(i) {
			continue
		}
		row, free := wizIface{Name: i.Name}, wizIface{Name: i.Name}
		for _, s := range subnets {
			name := s.String()
			row.Subnets = append(row.Subnets, name)
			if !slices.ContainsFunc(srv.Subnets, func(have dhcpSubnetJSON) bool { return have.Subnet == name }) {
				free.Subnets = append(free.Subnets, name)
			}
		}
		if len(free.Subnets) > 0 {
			wiz.Server = append(wiz.Server, free)
		}
		if slices.ContainsFunc(relay.Interfaces, func(r relayIfJSON) bool { return r.Name == i.Name }) {
			continue
		}
		wiz.Relay = append(wiz.Relay, row)
		ports, _, _ := relayBridgePorts(i.Name, ifaces)
		for _, p := range ports {
			row.Ports = append(row.Ports, p.Name)
		}
		if len(row.Ports) > 0 {
			wiz.Bridged = append(wiz.Bridged, row)
		}
	}
	return wiz
}

// dhcpHostIn reports whether a host can have the address in the subnet,
// which its network and broadcast addresses cannot.
func dhcpHostIn(subnet netip.Prefix, addr netip.Addr) bool {
	return subnet.Contains(addr) && addr != subnet.Addr() && subnet.Contains(addr.Next())
}

// wizEnable turns on a service that is set up while it is disabled.
func wizEnable(body map[string]any, enabled *bool) map[string]any {
	if enabled != nil && !*enabled {
		body["enabled"] = true
	}
	return body
}

// wizRelay is the relay agent part of what the wizard writes.
func wizRelay(cur relayJSON, ifaces []map[string]any, server string, option82 bool) map[string]any {
	relay := wizEnable(map[string]any{"interface": ifaces}, cur.Enabled)
	if server != "" {
		relay["server"] = []map[string]any{{"address": server}}
	}
	if option82 {
		relay["option82"] = map[string]any{}
	}
	return map[string]any{"infix-dhcp-relay:dhcp-relay": relay}
}

// Wizard sets DHCP up for one of the goals of the setup wizard.
// POST /configure/dhcp/wizard
func (h *ConfigureDHCPHandler) Wizard(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	var (
		srv        dhcpSrvJSON
		relay      relayJSON
		ifaces     []ifaceJSON
		serr, rerr error
		wg         sync.WaitGroup
	)
	wg.Add(3)
	go func() { defer wg.Done(); srv, serr = candidateDHCPServer(ctx, h.RC) }()
	go func() { defer wg.Done(); relay, rerr = candidateDHCPRelay(ctx, h.RC) }()
	go func() { defer wg.Done(); ifaces = candidateIfaces(ctx, h.RC) }()
	wg.Wait()
	if err := cmp.Or(serr, rerr); err != nil {
		renderSaveError(w, err)
		return
	}
	// The subnet a goal adds to the DHCP server
	serve := func(subnet map[string]any) map[string]any {
		return map[string]any{"infix-dhcp-server:dhcp-server": wizEnable(map[string]any{
			"subnet": []map[string]any{subnet},
		}, srv.Enabled)}
	}
	field := func(name string) string { return strings.TrimSpace(r.FormValue(name)) }
	// The interface a goal is set up on, and of its subnets the one selected
	pick := func(goal string) (*ifaceJSON, error) {
		if i := findIface(ifaces, field(goal+"-iface")); i != nil {
			return i, nil
		}
		return nil, fmt.Errorf("select an interface")
	}
	subnetOf := func(i *ifaceJSON, goal string) (netip.Prefix, error) {
		_, subnets := ifaceSubnets(*i)
		for _, s := range subnets {
			if s.String() == field(goal+"-subnet") {
				return s, nil
			}
		}
		return netip.Prefix{}, fmt.Errorf("select a subnet of %s", i.Name)
	}
	server := func(name string) (string, error) {
		addr := field(name)
		_, err := dhcpIPv4("DHCP server", addr)
		return addr, err
	}

	p := restconf.NewYangPatch(candidatePath)
	var saved, noPool string
	switch goal := r.FormValue("goal"); goal {
	case "server":
		iface, err := pick("server")
		if err != nil {
			renderSaveError(w, err)
			return
		}
		subnet, err := subnetOf(iface, "server")
		if err != nil {
			renderSaveError(w, err)
			return
		}
		p.Merge(dhcpSrvPath, serve(map[string]any{"subnet": subnet.String()}))
		if r.FormValue("static-only") == "on" {
			noPool = subnet.String()
		}
		saved = "Handing out addresses in " + subnet.String()

	case "ports":
		iface, err := pick("ports")
		if err != nil {
			renderSaveError(w, err)
			return
		}
		subnet, err := subnetOf(iface, "ports")
		if err != nil {
			renderSaveError(w, err)
			return
		}
		self, _ := ifaceSubnets(*iface)
		ports, _, _ := relayBridgePorts(iface.Name, ifaces)
		if len(ports) == 0 {
			renderSaveError(w, fmt.Errorf("%s has no bridge ports", iface.Name))
			return
		}
		addr, err := dhcpIPv4("first address", field("first"))
		if err != nil {
			renderSaveError(w, err)
			return
		}
		var hosts []map[string]any
		for _, port := range ports {
			if !dhcpHostIn(subnet, addr) || slices.Contains(self, addr) {
				renderSaveError(w, fmt.Errorf("first address: %s for port %s is not a free address in %s", addr, port.Name, subnet))
				return
			}
			hosts = append(hosts, map[string]any{
				"address": addr.String(),
				"match":   map[string]any{"option82": map[string]any{"circuit-id": map[string]any{"str": port.Name}}},
				"preempt": true,
			})
			addr = addr.Next()
		}
		// Servers of its own when the global ones are elsewhere
		entry, global := map[string]any{"name": iface.Name}, dhcpLocalServer
		if len(relay.Servers) > 0 {
			global = ""
			if !slices.ContainsFunc(relay.Servers, func(s relayServerJSON) bool { return s.Address == dhcpLocalServer }) {
				entry["server"] = []map[string]any{{"address": dhcpLocalServer}}
			}
		}
		p.Merge(dhcpSrvPath, serve(map[string]any{"subnet": subnet.String(), "host": hosts}))
		p.Merge(relayPath, wizRelay(relay, []map[string]any{entry}, global, true))
		saved = fmt.Sprintf("An address for each of the %d ports of %s", len(ports), iface.Name)

	case "relay":
		var entries []map[string]any
		for _, name := range r.Form["relay-iface"] {
			if findIface(ifaces, name) != nil {
				entries = append(entries, map[string]any{"name": name})
			}
		}
		if len(entries) == 0 {
			renderSaveError(w, fmt.Errorf("select at least one interface"))
			return
		}
		addr, err := server("relay-server")
		if err != nil {
			renderSaveError(w, err)
			return
		}
		p.Merge(relayPath, wizRelay(relay, entries, addr, r.FormValue("relay-option82") == "on"))
		saved = "Passing DHCP requests on to " + addr

	case "chain":
		iface, err := pick("chain")
		if err != nil {
			renderSaveError(w, err)
			return
		}
		addr, err := server("chain-server")
		if err != nil {
			renderSaveError(w, err)
			return
		}
		entry := map[string]any{"name": iface.Name}
		ports, _, _ := relayBridgePorts(iface.Name, ifaces)
		var trusted []map[string]any
		for _, port := range ports {
			if slices.Contains(r.Form["chain-trusted"], port.Name) {
				trusted = append(trusted, map[string]any{"name": port.Name, "trusted": true})
			}
		}
		if len(trusted) > 0 {
			entry["port"] = trusted
		}
		p.Merge(relayPath, wizRelay(relay, []map[string]any{entry}, addr, true))
		saved = "Passing DHCP requests on to " + addr

	default:
		renderSaveError(w, fmt.Errorf("select what to set up"))
		return
	}

	if err := h.RC.YangPatch(ctx, p); err != nil {
		log.Printf("configure dhcp wizard: %v", err)
		renderSaveError(w, err)
		return
	}
	if noPool != "" {
		if err := h.RC.YangPatch(ctx, dhcpDropPool(noPool)); err != nil {
			log.Printf("configure dhcp wizard: %v", err)
			renderSaveError(w, err)
			return
		}
	}
	renderSavedRedirect(w, saved, dhcpPage)
}
