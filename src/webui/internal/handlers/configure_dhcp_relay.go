// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

const (
	relayPath = "/infix-dhcp-relay:dhcp-relay" // in the datastore and in the schema
	// Where a relay agent reaches the DHCP server of its own device
	dhcpLocalServer = "127.0.0.1"
)

// ─── RESTCONF JSON types ──────────────────────────────────────────────────────

// The pointer tells an empty container from a reply of another shape.
type relayWrapper struct {
	Relay *relayJSON `json:"infix-dhcp-relay:dhcp-relay"`
}

type relayJSON struct {
	Enabled       *bool             `json:"enabled,omitempty"`
	Servers       []relayServerJSON `json:"server,omitempty"`
	ForceIdentity bool              `json:"force-server-identity,omitempty"`
	Option82      *relayOpt82JSON   `json:"option82,omitempty"`
	Interfaces    []relayIfJSON     `json:"interface,omitempty"`
}

type relayServerJSON struct {
	Address string `json:"address"`
	Port    int    `json:"port,omitempty"`
}

type relayOpt82JSON struct {
	Policy   string       `json:"policy,omitempty"`
	RemoteID *relayIDJSON `json:"remote-id,omitempty"`
}

// relayIDJSON is a remote-id or a circuit-id: one of its leaves is set.
type relayIDJSON struct {
	Type string `json:"type,omitempty"`
	Str  string `json:"str,omitempty"`
	Hex  string `json:"hex,omitempty"`
}

type relayIfJSON struct {
	Name     string            `json:"name"`
	Option82 *bool             `json:"option82,omitempty"`
	Servers  []relayServerJSON `json:"server,omitempty"`
	Ports    []relayPortJSON   `json:"port,omitempty"`
}

type relayPortJSON struct {
	Name      string       `json:"name"`
	Enabled   *bool        `json:"enabled,omitempty"`
	Trusted   bool         `json:"trusted,omitempty"`
	CircuitID *relayIDJSON `json:"circuit-id,omitempty"`
}

// ─── Template data ────────────────────────────────────────────────────────────

// relayPort is one bridge port an interface relays from, with the
// settings it has in the port list, or the defaults.
type relayPort struct {
	Name    string
	Tagged  bool // a trunk port, relayed from in the VLAN of the interface
	Enabled bool
	Trusted bool
	IDFmt   string // "str" or "hex"
	ID      string
}

type relayIface struct {
	Name          string
	Kind          string // "Bridge", "VLAN 10 on br0", or "Interface"
	Bridged       bool   // has ports
	Option82      bool
	Servers       []relayServerJSON // its own, replacing the global ones
	Ports         []relayPort
	Global82      bool // option 82 is on in the settings
	GlobalServers bool // there are DHCP servers for all interfaces
	Desc          map[string]string
}

// Summary tells which ports relay, for the table row.
func (i relayIface) Summary() string {
	if !i.Bridged {
		return ""
	}
	var on, trusted int
	for _, p := range i.Ports {
		if p.Enabled {
			on++
		}
		if p.Enabled && p.Trusted {
			trusted++
		}
	}
	s := fmt.Sprintf("%d of %d", on, len(i.Ports))
	if trusted > 0 {
		s += fmt.Sprintf(", %d trusted", trusted)
	}
	return s
}

// cfgRelayData is the relay agent section of the Configure > DHCP Services page.
type cfgRelayData struct {
	Folded        bool // show one card that opens the wizard, not the cards
	Enabled       bool
	Servers       []relayServerJSON
	ForceIdentity bool
	Option82      bool
	Policy        string
	Policies      []schema.IdentityOption
	RemoteID      string // an enum of remote-id/type, "str" or "hex"
	RemoteIDValue string
	RemoteIDTypes []schema.IdentityOption
	Interfaces    []relayIface
	Addable       []string // interfaces not relayed from yet
	LocalServer   bool     // the DHCP server of this device has a subnet
	Desc          map[string]string
	Error         string
}

// relayServerList is what the server table template takes.
type relayServerList struct {
	Iface   string // empty for the global list
	Servers []relayServerJSON
	Suggest string // address the add form starts with
	Desc    map[string]string
}

// ServerTable is the global server list.  With no server yet, it
// suggests the DHCP server of this device when that has a subnet.
func (d cfgRelayData) ServerTable() relayServerList {
	l := relayServerList{Servers: d.Servers, Desc: d.Desc}
	if d.LocalServer && len(d.Servers) == 0 {
		l.Suggest = dhcpLocalServer
	}
	return l
}

// ServerTable is the server list of the interface.
func (i relayIface) ServerTable() relayServerList {
	return relayServerList{Iface: i.Name, Servers: i.Servers, Desc: i.Desc}
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// ConfigureDHCPRelayHandler serves the relay agent section of the
// Configure > DHCP Services page.
type ConfigureDHCPRelayHandler struct {
	RC restconf.Fetcher
}

// candidateDHCPRelay reads the relay agent from the candidate.
func candidateDHCPRelay(ctx context.Context, rc restconf.Fetcher) (relayJSON, error) {
	var w relayWrapper
	err := rc.Get(ctx, candidatePath+relayPath, &w)
	if restconf.IsNotFound(err) {
		err = nil
	}
	if w.Relay == nil {
		return relayJSON{}, err
	}
	return *w.Relay, err
}

func buildRelayPage(mgr *schema.Manager, relay relayJSON, ifaces []ifaceJSON, data *cfgRelayData) {
	opt82 := relayPath + "/option82"
	rif := relayPath + "/interface"
	data.Desc = map[string]string{
		"enabled":        schema.DescriptionOf(mgr, relayPath+"/enabled"),
		"server":         schema.DescriptionOf(mgr, relayPath+"/server"),
		"server-address": schema.DescriptionOf(mgr, relayPath+"/server/address"),
		"server-port":    schema.DescriptionOf(mgr, relayPath+"/server/port"),
		"force-identity": schema.DescriptionOf(mgr, relayPath+"/force-server-identity"),
		"option82":       schema.DescriptionOf(mgr, opt82),
		"policy":         schema.DescriptionOf(mgr, opt82+"/policy"),
		"remote-id":      schema.DescriptionOf(mgr, opt82+"/remote-id"),
		"interface":      schema.DescriptionOf(mgr, rif),
		"if-option82":    schema.DescriptionOf(mgr, rif+"/option82"),
		"if-server":      schema.DescriptionOf(mgr, rif+"/server"),
		"port":           schema.DescriptionOf(mgr, rif+"/port"),
		"port-enabled":   schema.DescriptionOf(mgr, rif+"/port/enabled"),
		"port-trusted":   schema.DescriptionOf(mgr, rif+"/port/trusted"),
		"circuit-id":     schema.DescriptionOf(mgr, rif+"/port/circuit-id"),
	}
	data.Policies = schema.OptionsFor(mgr, opt82+"/policy")
	data.RemoteIDTypes = schema.OptionsFor(mgr, opt82+"/remote-id/type")

	data.Enabled = relay.Enabled == nil || *relay.Enabled
	data.Servers = relay.Servers
	data.ForceIdentity = relay.ForceIdentity
	data.Option82 = relay.Option82 != nil
	for _, o := range data.Policies {
		if o.IsDefault {
			data.Policy = o.Value
		}
	}
	for _, o := range data.RemoteIDTypes {
		if o.IsDefault {
			data.RemoteID = o.Value
		}
	}
	if o := relay.Option82; o != nil {
		if o.Policy != "" {
			data.Policy = o.Policy
		}
		if id := o.RemoteID; id != nil {
			switch {
			case id.Str != "":
				data.RemoteID, data.RemoteIDValue = "str", id.Str
			case id.Hex != "":
				data.RemoteID, data.RemoteIDValue = "hex", id.Hex
			case id.Type != "":
				data.RemoteID = id.Type
			}
		}
	}

	var used []string
	for _, ri := range relay.Interfaces {
		used = append(used, ri.Name)
		row := relayIfaceOf(ri, ifaces)
		row.Global82, row.Desc = data.Option82, data.Desc
		row.GlobalServers = len(data.Servers) > 0
		data.Interfaces = append(data.Interfaces, row)
	}
	for _, i := range ifaces {
		if relayable(i) && !slices.Contains(used, i.Name) {
			data.Addable = append(data.Addable, i.Name)
		}
	}
}

// relayable reports whether requests can be relayed from the interface.
func relayable(i ifaceJSON) bool {
	return routable(i) && typeSlug(i.Type) != "loopback"
}

// ServerList is the servers of the interface for the table row.
func (i relayIface) ServerList() string {
	var out []string
	for _, s := range i.Servers {
		if s.Port != 0 && s.Port != 67 {
			out = append(out, s.Address+":"+strconv.Itoa(s.Port))
		} else {
			out = append(out, s.Address)
		}
	}
	return strings.Join(out, ", ")
}

func isBridge(i *ifaceJSON) bool {
	return i != nil && strings.HasSuffix(i.Type, ":bridge")
}

func findIface(ifaces []ifaceJSON, name string) *ifaceJSON {
	for i := range ifaces {
		if ifaces[i].Name == name {
			return &ifaces[i]
		}
	}
	return nil
}

func pvidOf(i *ifaceJSON) int {
	if i == nil || i.BridgePort == nil || i.BridgePort.PVID == nil {
		return 0
	}
	return *i.BridgePort.PVID
}

// relayBridgePorts lists the bridge ports the interface name relays from,
// by the same rules as the device: all ports of a plain bridge, and for a
// VLAN the ports with it as PVID followed by its tagged members.  A VLAN
// filtering bridge itself only gets the untagged requests of its own PVID.
// ok is false for an interface that is not on a bridge.
func relayBridgePorts(name string, ifaces []ifaceJSON) (ports []relayPort, kind string, ok bool) {
	self := findIface(ifaces, name)
	if self == nil {
		return nil, "Interface", false
	}

	var bridge *ifaceJSON
	vid, vlanif := 0, false
	switch {
	case isBridge(self):
		bridge, kind = self, "Bridge"
		if self.Bridge != nil && self.Bridge.VLANs != nil {
			if vid = pvidOf(self); vid == 0 {
				return nil, kind, true
			}
		}
	case self.Vlan != nil:
		bridge = findIface(ifaces, self.Vlan.LowerLayerIf)
		if !isBridge(bridge) {
			return nil, "Interface", false
		}
		vid, vlanif = self.Vlan.ID, true
		kind = fmt.Sprintf("VLAN %d on %s", vid, bridge.Name)
	default:
		return nil, "Interface", false
	}

	for i := range ifaces {
		p := &ifaces[i]
		if p.BridgePort == nil || p.BridgePort.Bridge != bridge.Name || p.Name == bridge.Name {
			continue
		}
		if vid != 0 && pvidOf(p) != vid {
			continue
		}
		ports = append(ports, relayPort{Name: p.Name})
	}
	if vlanif && bridge.Bridge != nil && bridge.Bridge.VLANs != nil {
		for _, v := range bridge.Bridge.VLANs.VLANs {
			if v.VID != vid {
				continue
			}
			for _, m := range v.Tagged {
				if m == bridge.Name || pvidOf(findIface(ifaces, m)) == vid {
					continue
				}
				ports = append(ports, relayPort{Name: m, Tagged: true})
			}
		}
	}
	return ports, kind, true
}

func relayIfaceOf(ri relayIfJSON, ifaces []ifaceJSON) relayIface {
	out := relayIface{
		Name:     ri.Name,
		Option82: ri.Option82 == nil || *ri.Option82,
		Servers:  ri.Servers,
	}
	out.Ports, out.Kind, out.Bridged = relayBridgePorts(ri.Name, ifaces)
	for i := range out.Ports {
		p := &out.Ports[i]
		p.Enabled, p.IDFmt = true, "str"
		for _, c := range ri.Ports {
			if c.Name != p.Name {
				continue
			}
			p.Enabled = c.Enabled == nil || *c.Enabled
			p.Trusted = c.Trusted
			if id := c.CircuitID; id != nil && id.Hex != "" {
				p.IDFmt, p.ID = "hex", id.Hex
			} else if id != nil {
				p.ID = id.Str
			}
		}
	}
	return out
}

// ─── Writing ──────────────────────────────────────────────────────────────────

// relayServerFromForm reads the address and the optional port of a server.
func relayServerFromForm(r *http.Request) (map[string]any, error) {
	addr := strings.TrimSpace(r.FormValue("address"))
	if ip, err := netip.ParseAddr(addr); err != nil || !ip.Is4() {
		return nil, fmt.Errorf("address: %q is not an IPv4 address", addr)
	}
	srv := map[string]any{"address": addr}
	if p := strings.TrimSpace(r.FormValue("port")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("port: %q is not a port number", p)
		}
		srv["port"] = n
	}
	return srv, nil
}

var relayHexRe = regexp.MustCompile(`^[0-9a-fA-F]{2}(:[0-9a-fA-F]{2})*$`)

// relayID is the body of a remote-id or circuit-id from its form fields.
// The device reports a malformed hex value as a broken path, so it is
// caught here.
func relayID(format, value string) (map[string]any, error) {
	switch format {
	case "hex":
		if !relayHexRe.MatchString(value) {
			return nil, fmt.Errorf("%q is not hex, write it as c0:ff:ee", value)
		}
		fallthrough
	case "str":
		if value == "" {
			return nil, fmt.Errorf("a value is required")
		}
		return map[string]any{format: value}, nil
	}
	return map[string]any{"type": format}, nil
}

// SaveSettings writes the global settings.
// POST /configure/dhcp/relay/settings
func (h *ConfigureDHCPRelayHandler) SaveSettings(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	body := map[string]any{
		"enabled":               r.FormValue("enabled") == "on",
		"force-server-identity": r.FormValue("force-identity") == "on",
	}
	if r.FormValue("option82") == "on" {
		opt := map[string]any{}
		if v := r.FormValue("policy"); v != "" {
			opt["policy"] = v
		}
		if f := r.FormValue("remote-id"); f != "" {
			id, err := relayID(f, strings.TrimSpace(r.FormValue("remote-id-value")))
			if err != nil {
				renderSaveError(w, fmt.Errorf("remote-id: %w", err))
				return
			}
			opt["remote-id"] = id
		}
		body["option82"] = opt
	}

	cur, err := candidateDHCPRelay(r.Context(), h.RC)
	if err != nil {
		log.Printf("configure dhcp-relay settings: %v", err)
		renderSaveError(w, err)
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	if cur.Option82 != nil {
		p.Remove(relayPath + "/option82")
	}
	p.Merge(relayPath, map[string]any{"infix-dhcp-relay:dhcp-relay": body})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure dhcp-relay settings: %v", err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "DHCP relay settings staged", dhcpPage)
}

// AddInterface starts relaying from an interface, with the defaults.
// POST /configure/dhcp/relay/interfaces
func (h *ConfigureDHCPRelayHandler) AddInterface(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.FormValue("name")
	if name == "" {
		renderSaveError(w, fmt.Errorf("an interface is required"))
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Merge(relayPath, map[string]any{"infix-dhcp-relay:dhcp-relay": map[string]any{
		"interface": []map[string]any{{"name": name}},
	}})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure dhcp-relay add %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Relaying from "+name, dhcpPage)
}

// relayServerBase is where a server list lives: under the interface of the
// request path, or at the top for the global list.
func relayServerBase(r *http.Request) string {
	if name := r.PathValue("name"); name != "" {
		return relayPath + "/interface=" + restconf.EscapeKey(name)
	}
	return relayPath
}

// AddServer adds a DHCP server, to the global list or to an interface.
// POST /configure/dhcp/relay/servers
// POST /configure/dhcp/relay/interfaces/{name}/servers
func (h *ConfigureDHCPRelayHandler) AddServer(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	srv, err := relayServerFromForm(r)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	addr := srv["address"].(string)
	p := restconf.NewYangPatch(candidatePath)
	p.Merge(relayServerBase(r)+"/server="+restconf.EscapeKey(addr),
		map[string]any{"infix-dhcp-relay:server": []map[string]any{srv}})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure dhcp-relay add server %q: %v", addr, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "DHCP server "+addr+" added", dhcpPage)
}

// DeleteServer removes a DHCP server.
// DELETE /configure/dhcp/relay/servers/{address}
// DELETE /configure/dhcp/relay/interfaces/{name}/servers/{address}
func (h *ConfigureDHCPRelayHandler) DeleteServer(w http.ResponseWriter, r *http.Request) {
	addr := r.PathValue("address")
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(relayServerBase(r) + "/server=" + restconf.EscapeKey(addr))
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure dhcp-relay delete server %q: %v", addr, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "DHCP server "+addr+" removed", dhcpPage)
}

// SaveInterface replaces the settings of an interface and its port list,
// which only holds the ports that differ from the defaults.
// PUT /configure/dhcp/relay/interfaces/{name}
func (h *ConfigureDHCPRelayHandler) SaveInterface(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := r.ParseForm(); err != nil || name == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	entry := map[string]any{"name": name}
	if r.FormValue("option82") != "on" {
		entry["option82"] = false
	}
	var ports []map[string]any
	for _, port := range r.Form["port"] {
		p := map[string]any{"name": port}
		if r.FormValue("relay-"+port) != "on" {
			p["enabled"] = false
		}
		if r.FormValue("trusted-"+port) == "on" {
			p["trusted"] = true
		}
		if id := strings.TrimSpace(r.FormValue("cid-" + port)); id != "" {
			format := "str"
			if r.FormValue("cidfmt-"+port) == "hex" {
				format = "hex"
			}
			cid, err := relayID(format, id)
			if err != nil {
				renderSaveError(w, fmt.Errorf("circuit-id of %s: %w", port, err))
				return
			}
			p["circuit-id"] = cid
		}
		if len(p) > 1 {
			ports = append(ports, p)
		}
	}
	if len(ports) > 0 {
		entry["port"] = ports
	}

	// The entry is replaced, its servers are not in the form
	cur, err := candidateDHCPRelay(r.Context(), h.RC)
	if err != nil {
		log.Printf("configure dhcp-relay save %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	for _, ri := range cur.Interfaces {
		if ri.Name == name && len(ri.Servers) > 0 {
			entry["server"] = ri.Servers
		}
	}

	p := restconf.NewYangPatch(candidatePath)
	p.Replace(relayPath+"/interface="+restconf.EscapeKey(name),
		map[string]any{"infix-dhcp-relay:interface": []map[string]any{entry}})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure dhcp-relay save %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "DHCP relay on "+name+" staged", dhcpPage)
}

// DeleteInterface stops relaying from an interface.
// DELETE /configure/dhcp/relay/interfaces/{name}
func (h *ConfigureDHCPRelayHandler) DeleteInterface(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(relayPath + "/interface=" + restconf.EscapeKey(name))
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure dhcp-relay delete %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "No longer relaying from "+name, dhcpPage)
}
