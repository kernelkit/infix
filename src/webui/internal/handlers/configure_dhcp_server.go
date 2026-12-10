// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"fmt"
	"html/template"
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

const dhcpSrvPath = "/infix-dhcp-server:dhcp-server" // in the datastore and in the schema

// ─── RESTCONF JSON types ──────────────────────────────────────────────────────

// The pointer tells an empty container from a reply of another shape.
type dhcpSrvWrapper struct {
	Server *dhcpSrvJSON `json:"infix-dhcp-server:dhcp-server"`
}

type dhcpSrvJSON struct {
	Enabled *bool            `json:"enabled"`
	Options []dhcpOptJSON    `json:"option"`
	Subnets []dhcpSubnetJSON `json:"subnet"`
}

// dhcpOptJSON is an entry of an option list.  The id is a name or a
// number, and one of the value leaves is set.
type dhcpOptJSON struct {
	ID      any    `json:"id"`
	Address string `json:"address"`
	Name    string `json:"name"`
	Hex     string `json:"hex"`
	String  string `json:"string"`
	Routes  []any  `json:"static-route"`
}

type dhcpSubnetJSON struct {
	Subnet      string         `json:"subnet"`
	Description string         `json:"description"`
	Enabled     *bool          `json:"enabled"`
	Options     []dhcpOptJSON  `json:"option"`
	Pool        *dhcpPoolJSON  `json:"pool"`
	Hosts       []dhcpHostJSON `json:"host"`
}

type dhcpPoolJSON struct {
	Start     string `json:"start-address"`
	End       string `json:"end-address"`
	LeaseTime any    `json:"lease-time"` // seconds, or "infinite"
}

type dhcpHostJSON struct {
	Address  string         `json:"address"`
	Match    *dhcpMatchJSON `json:"match"`
	Preempt  bool           `json:"preempt"`
	Hostname string         `json:"hostname"`
}

type dhcpMatchJSON struct {
	MAC      string       `json:"mac-address"`
	Hostname string       `json:"hostname"`
	ClientID *relayIDJSON `json:"client-id"`
	Option82 *struct {
		CircuitID *relayIDJSON `json:"circuit-id"`
		RemoteID  *relayIDJSON `json:"remote-id"`
	} `json:"option82"`
}

// ─── Template data ────────────────────────────────────────────────────────────

// dhcpOptRow is an entry of an option list.
type dhcpOptRow struct {
	ID    string
	Value string
}

// dhcpOptKinds tells, from the model, what value each option takes.
type dhcpOptKinds struct {
	IDs     []string                // the options the add form offers
	Leaf    map[string]string       // option to its value leaf, when the model names one
	Address []string                // those that take an address
	Words   []schema.IdentityOption // what the model takes in place of an address
	Free    []string                // those that take a string or hex
}

// AddressList and FreeList are the lists as the page wants them.
func (k *dhcpOptKinds) AddressList() string { return strings.Join(k.Address, " ") }
func (k *dhcpOptKinds) FreeList() string    { return strings.Join(k.Free, " ") }

// isWord reports whether the model takes v in place of an address.
func (k *dhcpOptKinds) isWord(v string) bool {
	return slices.ContainsFunc(k.Words, func(w schema.IdentityOption) bool { return w.Value == v })
}

// dhcpScope is the options of one level: global, or a subnet.
type dhcpScope struct {
	Key     string // in ids: "g", or "s" and the index of the subnet
	Subnet  string // empty for the global options
	Options []dhcpOptRow
	Kinds   *dhcpOptKinds
	Desc    map[string]string
}

// Query is the query string that names the scope in a request.
func (s dhcpScope) Query() template.URL {
	if s.Subnet == "" {
		return ""
	}
	return template.URL("subnet=" + template.URLQueryEscaper(s.Subnet))
}

// dhcpHostRow is a static host, in the table and in its form.  The row
// of the add form has no address.
type dhcpHostRow struct {
	Key        string // in ids: the subnet and host index, or "new"
	Subnet     string
	Address    string
	Match      string // for the table, e.g. "circuit-id e2"
	Kind       string // the case of the match choice
	Value      string // of a mac-address, hostname or client-id match
	ValueFmt   string // "str" or "hex", of a client-id
	CircuitID  string
	CircuitFmt string
	RemoteID   string
	RemoteFmt  string
	Hostname   string
	Preempt    bool
	Kinds      []string // the cases of the match choice
	Desc       map[string]string
}

type dhcpSubnetRow struct {
	Index         int // in ids, the subnet itself has a slash
	Subnet        string
	Description   string
	Enabled       bool
	PoolStart     string
	PoolEnd       string
	LeaseTime     string // seconds, empty for the default
	LeaseInfinite bool
	Iface         string // the interface with an address in the subnet
	Scope         dhcpScope
	Hosts         []dhcpHostRow
	NewHost       dhcpHostRow
	TreeNode      string // advanced editor node of the subnet
	Desc          map[string]string
}

// Pool is the address pool for the table row.
func (s dhcpSubnetRow) Pool() string {
	if s.PoolStart == "" {
		return ""
	}
	return s.PoolStart + " – " + s.PoolEnd
}

// cfgDHCPSrvData is the server section of the Configure > DHCP Services page.
type cfgDHCPSrvData struct {
	Folded  bool // show one card that opens the wizard, not the cards
	Enabled bool
	Scope   dhcpScope
	Subnets []dhcpSubnetRow
	Desc    map[string]string
	Error   string
}

// New tells the row of the add dialog from a subnet.
func (s dhcpSubnetRow) New() bool { return s.Index < 0 }

// StaticOnly tells if the subnet is without a pool, which a new one is not.
func (s dhcpSubnetRow) StaticOnly() bool { return !s.New() && s.PoolStart == "" }

// NewSubnet is what the add dialog starts from.
func (d cfgDHCPSrvData) NewSubnet() dhcpSubnetRow {
	return dhcpSubnetRow{Index: -1, Desc: d.Desc}
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// ConfigureDHCPServerHandler serves the server section of the
// Configure > DHCP Services page.
type ConfigureDHCPServerHandler struct {
	RC     restconf.Fetcher
	Schema *schema.Cache
}

// candidateDHCPServer reads the DHCP server from the candidate.
func candidateDHCPServer(ctx context.Context, rc restconf.Fetcher) (dhcpSrvJSON, error) {
	var w dhcpSrvWrapper
	err := rc.Get(ctx, candidatePath+dhcpSrvPath, &w)
	if restconf.IsNotFound(err) {
		err = nil
	}
	if w.Server == nil {
		return dhcpSrvJSON{}, err
	}
	return *w.Server, err
}

var dhcpWhenIDRe = regexp.MustCompile(`id = '([^']+)'`)

// dhcpOptionKinds reads from the model which options there are and what
// value each takes: the cases of the value choice name their options in
// a when expression, and the rest take a string or hex.
func dhcpOptionKinds(mgr *schema.Manager) *dhcpOptKinds {
	opt := dhcpSrvPath + "/option"
	k := &dhcpOptKinds{Leaf: map[string]string{}}
	k.Words = schema.OptionsFor(mgr, opt+"/address")
	for _, c := range schema.CasesOf(mgr, opt, "value") {
		if c.When == "" || len(c.Nodes) != 1 {
			continue
		}
		for _, m := range dhcpWhenIDRe.FindAllStringSubmatch(c.When, -1) {
			k.Leaf[m[1]] = c.Nodes[0]
		}
	}
	for _, o := range schema.OptionsFor(mgr, opt+"/id") {
		id := o.Value
		switch leaf := k.Leaf[id]; {
		case leaf == "address":
			k.Address = append(k.Address, id)
		case leaf == "":
			k.Free = append(k.Free, id)
		case leaf != "name":
			continue // a list of its own, for the advanced editor
		}
		k.IDs = append(k.IDs, id)
	}
	return k
}

func dhcpScopeOf(key, subnet string, opts []dhcpOptJSON, kinds *dhcpOptKinds, desc map[string]string) dhcpScope {
	s := dhcpScope{Key: key, Subnet: subnet, Kinds: kinds, Desc: desc}
	for _, o := range opts {
		id := fmt.Sprint(o.ID)
		if n, ok := o.ID.(float64); ok {
			id = strconv.FormatFloat(n, 'f', 0, 64)
		}
		switch {
		case o.Hex != "":
			s.Options = append(s.Options, dhcpOptRow{id, "hex " + o.Hex})
		case len(o.Routes) > 0:
			s.Options = append(s.Options, dhcpOptRow{id, fmt.Sprintf("%d routes", len(o.Routes))})
		default:
			s.Options = append(s.Options, dhcpOptRow{id, o.Address + o.Name + o.String})
		}
	}
	return s
}

// dhcpIfaceIn returns the interface with an address in subnet, or "".
func dhcpIfaceIn(subnet string, ifaces []ifaceJSON) string {
	pfx, err := netip.ParsePrefix(subnet)
	if err != nil {
		return ""
	}
	for _, i := range ifaces {
		if i.IPv4 == nil {
			continue
		}
		for _, a := range i.IPv4.Address {
			if ip, err := netip.ParseAddr(a.IP); err == nil && pfx.Contains(ip) {
				return i.Name
			}
		}
	}
	return ""
}

func buildDHCPSrvPage(mgr *schema.Manager, srv dhcpSrvJSON, ifaces []ifaceJSON, data *cfgDHCPSrvData) {
	sub := dhcpSrvPath + "/subnet"
	host := sub + "/host"
	data.Desc = map[string]string{
		"enabled":        schema.DescriptionOf(mgr, dhcpSrvPath+"/enabled"),
		"global-option":  schema.DescriptionOf(mgr, dhcpSrvPath+"/option"),
		"subnet":         schema.DescriptionOf(mgr, sub+"/subnet"),
		"description":    schema.DescriptionOf(mgr, sub+"/description"),
		"subnet-enabled": schema.DescriptionOf(mgr, sub+"/enabled"),
		"pool":           schema.DescriptionOf(mgr, sub+"/pool"),
		"lease-time":     schema.DescriptionOf(mgr, sub+"/pool/lease-time"),
		"option":         schema.DescriptionOf(mgr, sub+"/option"),
		"option-id":      schema.DescriptionOf(mgr, sub+"/option/id"),
		"host":           schema.DescriptionOf(mgr, host),
		"host-address":   schema.DescriptionOf(mgr, host+"/address"),
		"match":          schema.DescriptionOf(mgr, host+"/match"),
		"hostname":       schema.DescriptionOf(mgr, host+"/hostname"),
		"preempt":        schema.DescriptionOf(mgr, host+"/preempt"),
		"circuit-id":     schema.DescriptionOf(mgr, host+"/match/option82/circuit-id"),
		"remote-id":      schema.DescriptionOf(mgr, host+"/match/option82/remote-id"),
	}
	data.Enabled = srv.Enabled == nil || *srv.Enabled

	kinds := dhcpOptionKinds(mgr)
	var matchKinds []string
	for _, c := range schema.CasesOf(mgr, host+"/match", "match") {
		matchKinds = append(matchKinds, c.Name)
	}
	data.Scope = dhcpScopeOf("g", "", srv.Options, kinds, data.Desc)

	for i, s := range srv.Subnets {
		row := dhcpSubnetRow{
			Index:       i,
			Subnet:      s.Subnet,
			Description: s.Description,
			Enabled:     s.Enabled == nil || *s.Enabled,
			Iface:       dhcpIfaceIn(s.Subnet, ifaces),
			Scope:       dhcpScopeOf("s"+strconv.Itoa(i), s.Subnet, s.Options, kinds, data.Desc),
			TreeNode:    dhcpSubnetPath(s.Subnet),
			Desc:        data.Desc,
		}
		if p := s.Pool; p != nil {
			row.PoolStart, row.PoolEnd = p.Start, p.End
			switch lt := p.LeaseTime.(type) {
			case string:
				row.LeaseInfinite = lt == "infinite"
			case float64:
				row.LeaseTime = strconv.FormatFloat(lt, 'f', 0, 64)
			}
		}
		for j, h := range s.Hosts {
			hr := dhcpHostRowOf(h)
			hr.Key = fmt.Sprintf("s%d-h%d", i, j)
			hr.Subnet, hr.Kinds, hr.Desc = s.Subnet, matchKinds, data.Desc
			row.Hosts = append(row.Hosts, hr)
		}
		row.NewHost = dhcpHostRow{Key: fmt.Sprintf("s%d-new", i), Subnet: s.Subnet, Kind: "mac-address",
			ValueFmt: "str", CircuitFmt: "str", RemoteFmt: "str", Kinds: matchKinds, Desc: data.Desc}
		data.Subnets = append(data.Subnets, row)
	}
}

func dhcpIDOf(id *relayIDJSON) (value, format string) {
	if id != nil && id.Hex != "" {
		return id.Hex, "hex"
	}
	if id != nil {
		return id.Str, "str"
	}
	return "", "str"
}

func dhcpIDString(value, format string) string {
	if format == "hex" {
		return "hex " + value
	}
	return value
}

func dhcpHostRowOf(h dhcpHostJSON) dhcpHostRow {
	r := dhcpHostRow{Address: h.Address, Hostname: h.Hostname, Preempt: h.Preempt,
		ValueFmt: "str", CircuitFmt: "str", RemoteFmt: "str"}
	switch m := h.Match; {
	case m == nil:
	case m.MAC != "":
		r.Kind, r.Value = "mac-address", m.MAC
		r.Match = r.Kind + " " + r.Value
	case m.Hostname != "":
		r.Kind, r.Value = "hostname", m.Hostname
		r.Match = r.Kind + " " + r.Value
	case m.ClientID != nil:
		r.Kind = "client-id"
		r.Value, r.ValueFmt = dhcpIDOf(m.ClientID)
		r.Match = r.Kind + " " + dhcpIDString(r.Value, r.ValueFmt)
	case m.Option82 != nil:
		r.Kind = "option82"
		r.CircuitID, r.CircuitFmt = dhcpIDOf(m.Option82.CircuitID)
		r.RemoteID, r.RemoteFmt = dhcpIDOf(m.Option82.RemoteID)
		var parts []string
		if r.CircuitID != "" {
			parts = append(parts, "circuit-id "+dhcpIDString(r.CircuitID, r.CircuitFmt))
		}
		if r.RemoteID != "" {
			parts = append(parts, "remote-id "+dhcpIDString(r.RemoteID, r.RemoteFmt))
		}
		r.Match = strings.Join(parts, ", ")
	}
	return r
}

// ─── Writing ──────────────────────────────────────────────────────────────────

// dhcpDropPool removes the pool the device gives a new subnet that is
// added without one.
func dhcpDropPool(subnet string) *restconf.YangPatch {
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(dhcpSubnetPath(subnet) + "/pool")
	return p
}

func dhcpSubnetPath(subnet string) string {
	return dhcpSrvPath + "/subnet=" + restconf.EscapeKey(subnet)
}

// dhcpScopePath is where the option list of the request lives: under
// the subnet of the query, or at the top.
func dhcpScopePath(r *http.Request) string {
	if subnet := r.URL.Query().Get("subnet"); subnet != "" {
		return dhcpSubnetPath(subnet)
	}
	return dhcpSrvPath
}

func dhcpIPv4(field, value string) (netip.Addr, error) {
	ip, err := netip.ParseAddr(value)
	if err != nil || !ip.Is4() {
		return ip, fmt.Errorf("%s: %q is not an IPv4 address", field, value)
	}
	return ip, nil
}

// dhcpPoolFromForm reads the pool of a subnet.  ok is false for a subnet
// with static hosts only.
func dhcpPoolFromForm(r *http.Request, subnet netip.Prefix) (pool map[string]any, ok bool, err error) {
	if r.FormValue("static-only") == "on" {
		return nil, false, nil
	}
	start := strings.TrimSpace(r.FormValue("pool-start"))
	end := strings.TrimSpace(r.FormValue("pool-end"))
	var ips [2]netip.Addr
	for i, f := range [][2]string{{"pool-start", start}, {"pool-end", end}} {
		if ips[i], err = dhcpIPv4(f[0], f[1]); err != nil {
			return nil, false, err
		}
		if !subnet.Contains(ips[i]) {
			return nil, false, fmt.Errorf("%s: %s is not in %s", f[0], f[1], subnet)
		}
	}
	if ips[1].Less(ips[0]) {
		return nil, false, fmt.Errorf("pool-end: %s is before the first address, %s", end, start)
	}
	pool = map[string]any{"start-address": start, "end-address": end}
	if r.FormValue("lease-infinite") == "on" {
		pool["lease-time"] = "infinite"
	} else if lt := strings.TrimSpace(r.FormValue("lease-time")); lt != "" {
		n, err := strconv.ParseUint(lt, 10, 32)
		if err != nil {
			return nil, false, fmt.Errorf("lease-time: %q is not a number of seconds", lt)
		}
		pool["lease-time"] = n
	}
	return pool, true, nil
}

func dhcpSubnetFromForm(name string) (netip.Prefix, error) {
	subnet, err := netip.ParsePrefix(name)
	if err != nil || !subnet.Addr().Is4() || subnet != subnet.Masked() {
		return subnet, fmt.Errorf("subnet: %q is not an IPv4 subnet, e.g. 192.168.2.0/24", name)
	}
	return subnet, nil
}

func (h *ConfigureDHCPServerHandler) patch(w http.ResponseWriter, r *http.Request, p *restconf.YangPatch, what, saved string) {
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure dhcp-server %s: %v", what, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, saved, dhcpPage)
}

// SaveSettings writes the global settings.
// POST /configure/dhcp/server/settings
func (h *ConfigureDHCPServerHandler) SaveSettings(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Merge(dhcpSrvPath, map[string]any{"infix-dhcp-server:dhcp-server": map[string]any{
		"enabled": r.FormValue("enabled") == "on",
	}})
	h.patch(w, r, p, "settings", "DHCP server settings staged")
}

// AddSubnet adds a subnet, with a pool or for static hosts only.
// POST /configure/dhcp/server/subnets
func (h *ConfigureDHCPServerHandler) AddSubnet(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("subnet"))
	subnet, err := dhcpSubnetFromForm(name)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	pool, hasPool, err := dhcpPoolFromForm(r, subnet)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	entry := map[string]any{"subnet": name}
	if hasPool {
		entry["pool"] = pool
	}

	p := restconf.NewYangPatch(candidatePath)
	p.Merge(dhcpSrvPath, map[string]any{"infix-dhcp-server:dhcp-server": map[string]any{
		"subnet": []map[string]any{entry},
	}})
	if !hasPool {
		if err := h.RC.YangPatch(r.Context(), p); err != nil {
			log.Printf("configure dhcp-server add %s: %v", name, err)
			renderSaveError(w, err)
			return
		}
		p = dhcpDropPool(name)
	}
	h.patch(w, r, p, "add "+name, "Subnet "+name+" added")
}

// SaveSubnet writes the settings of a subnet that its form shows, and
// leaves the rest of it, the static hosts and the options, alone.
// PUT /configure/dhcp/server/subnets?subnet=192.168.2.0/24
func (h *ConfigureDHCPServerHandler) SaveSubnet(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.URL.Query().Get("subnet")
	subnet, err := dhcpSubnetFromForm(name)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	pool, hasPool, err := dhcpPoolFromForm(r, subnet)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	base := dhcpSubnetPath(name)
	entry := map[string]any{"subnet": name, "enabled": r.FormValue("enabled") == "on"}
	// The lease time lives in the pool, so the pool is written whole
	removes := []string{base + "/pool"}
	if d := strings.TrimSpace(r.FormValue("description")); d != "" {
		entry["description"] = d
	} else {
		removes = append(removes, base+"/description")
	}
	if hasPool {
		entry["pool"] = pool
	}

	p := restconf.NewYangPatch(candidatePath)
	for _, path := range removes {
		p.Remove(path)
	}
	p.Merge(base, map[string]any{"infix-dhcp-server:subnet": []map[string]any{entry}})
	h.patch(w, r, p, "save "+name, "Subnet "+name+" staged")
}

// DeleteSubnet removes a subnet and its static hosts.
// DELETE /configure/dhcp/server/subnets?subnet=192.168.2.0/24
func (h *ConfigureDHCPServerHandler) DeleteSubnet(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("subnet")
	if name == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(dhcpSubnetPath(name))
	h.patch(w, r, p, "delete "+name, "Subnet "+name+" deleted")
}

// AddOption adds an option to the global list or to that of a subnet.
// The model tells which leaf holds the value of the option.
// POST /configure/dhcp/server/options[?subnet=192.168.2.0/24]
func (h *ConfigureDHCPServerHandler) AddOption(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	kinds := dhcpOptionKinds(h.Schema.Manager())
	id := r.FormValue("id")
	if !slices.Contains(kinds.IDs, id) {
		renderSaveError(w, fmt.Errorf("id: select an option"))
		return
	}
	value := strings.TrimSpace(r.FormValue("value"))
	opt := map[string]any{"id": id}
	switch leaf := kinds.Leaf[id]; {
	case leaf == "address":
		if word := r.FormValue("word"); kinds.isWord(word) {
			value = word
		} else if _, err := dhcpIPv4("value", value); err != nil {
			renderSaveError(w, err)
			return
		}
		opt["address"] = value
	case value == "":
		renderSaveError(w, fmt.Errorf("value: a value is required"))
		return
	case leaf != "":
		opt[leaf] = value
	case r.FormValue("format") == "hex":
		if !relayHexRe.MatchString(value) {
			renderSaveError(w, fmt.Errorf("value: %q is not hex, write it as c0:ff:ee", value))
			return
		}
		opt["hex"] = value
	default:
		opt["string"] = value
	}

	target := dhcpScopePath(r) + "/option=" + restconf.EscapeKey(id)
	p := restconf.NewYangPatch(candidatePath)
	// The value leaves are the cases of a choice, so none is left behind
	p.Remove(target)
	p.Merge(target, map[string]any{"infix-dhcp-server:option": []map[string]any{opt}})
	h.patch(w, r, p, "add option "+id, "Option "+id+" added")
}

// DeleteOption removes an option.
// DELETE /configure/dhcp/server/options?id=ntp-server[&subnet=192.168.2.0/24]
func (h *ConfigureDHCPServerHandler) DeleteOption(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(dhcpScopePath(r) + "/option=" + restconf.EscapeKey(id))
	h.patch(w, r, p, "delete option "+id, "Option "+id+" deleted")
}

const dhcpHostMACPath = "/infix-dhcp-server:dhcp-server/subnet/host/match/mac-address"

// dhcpMatchFromForm reads what a static host is matched on.
func dhcpMatchFromForm(r *http.Request) (map[string]any, error) {
	value := strings.TrimSpace(r.FormValue("match-value"))
	id := func(field string) (map[string]any, error) {
		v := strings.TrimSpace(r.FormValue(field))
		if v == "" {
			return nil, nil
		}
		format := "str"
		if r.FormValue(field+"-fmt") == "hex" {
			format = "hex"
		}
		body, err := relayID(format, v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
		return body, nil
	}

	switch kind := r.FormValue("match"); kind {
	case "mac-address", "hostname":
		if value == "" {
			return nil, fmt.Errorf("match-value: a %s is required", kind)
		}
		return map[string]any{kind: value}, nil
	case "client-id":
		cid, err := id("match-value")
		if err != nil || cid == nil {
			if err == nil {
				err = fmt.Errorf("match-value: a client-id is required")
			}
			return nil, err
		}
		return map[string]any{"client-id": cid}, nil
	case "option82":
		opt := map[string]any{}
		for _, f := range []string{"circuit-id", "remote-id"} {
			body, err := id(f)
			if err != nil {
				return nil, err
			}
			if body != nil {
				opt[f] = body
			}
		}
		if len(opt) == 0 {
			return nil, fmt.Errorf("circuit-id: set the circuit-id, the remote-id, or both")
		}
		return map[string]any{"option82": opt}, nil
	}
	return nil, fmt.Errorf("match: select what to match the host on")
}

// saveHost writes a static host: a new one, or an existing one whose
// match is replaced while its other settings, the options and the lease
// time, are left alone.
func (h *ConfigureDHCPServerHandler) saveHost(w http.ResponseWriter, r *http.Request, addr, saved string) {
	name := r.URL.Query().Get("subnet")
	subnet, err := dhcpSubnetFromForm(name)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ip, err := dhcpIPv4("address", addr)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	if !subnet.Contains(ip) {
		renderSaveError(w, fmt.Errorf("address: %s is not in %s", addr, subnet))
		return
	}
	match, err := dhcpMatchFromForm(r)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	// refused late, the device keeps the host without its match
	if mac, ok := match["mac-address"].(string); ok && !leafPatternOK(h.Schema.Manager(), dhcpHostMACPath, mac) {
		renderSaveError(w, fmt.Errorf("match-value: %q is not a MAC address", mac))
		return
	}
	host := map[string]any{"address": addr, "match": match, "preempt": r.FormValue("preempt") == "on"}
	base := dhcpSubnetPath(name) + "/host=" + restconf.EscapeKey(addr)
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(base + "/match")
	if hn := strings.TrimSpace(r.FormValue("hostname")); hn != "" {
		host["hostname"] = hn
	} else {
		p.Remove(base + "/hostname")
	}
	p.Merge(dhcpSubnetPath(name), map[string]any{"infix-dhcp-server:subnet": []map[string]any{{
		"subnet": name,
		"host":   []map[string]any{host},
	}}})
	h.patch(w, r, p, "save host "+addr, "Static host "+addr+" "+saved)
}

// AddHost adds a static host to a subnet.
// POST /configure/dhcp/server/hosts?subnet=192.168.2.0/24
func (h *ConfigureDHCPServerHandler) AddHost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	h.saveHost(w, r, strings.TrimSpace(r.FormValue("address")), "added")
}

// SaveHost changes a static host.
// PUT /configure/dhcp/server/hosts?subnet=192.168.2.0/24&host=192.168.2.10
func (h *ConfigureDHCPServerHandler) SaveHost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.URL.Query().Get("host") == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	h.saveHost(w, r, r.URL.Query().Get("host"), "staged")
}

// DeleteHost removes a static host.
// DELETE /configure/dhcp/server/hosts?subnet=192.168.2.0/24&host=192.168.2.10
func (h *ConfigureDHCPServerHandler) DeleteHost(w http.ResponseWriter, r *http.Request) {
	name, addr := r.URL.Query().Get("subnet"), r.URL.Query().Get("host")
	if name == "" || addr == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(dhcpSubnetPath(name) + "/host=" + restconf.EscapeKey(addr))
	h.patch(w, r, p, "delete host "+addr, "Static host "+addr+" deleted")
}
