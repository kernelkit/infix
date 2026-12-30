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
	"sort"
	"strconv"
	"strings"
	"sync"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

// In the datastore and in the schema
const checkPath = "/ietf-system:system/infix-system:connectivity-check"

// ─── RESTCONF JSON types ──────────────────────────────────────────────────────

// checkSystemWrapper is the shape a GET of system returns, the checks
// nest in the system container.
type checkSystemWrapper struct {
	System struct {
		Checks []checkJSON `json:"infix-system:connectivity-check"`
	} `json:"ietf-system:system"`
}

type checkJSON struct {
	Name      string   `json:"name"`
	Targets   []string `json:"target"`
	Interface string   `json:"interface,omitempty"`
	Method    string   `json:"method,omitempty"`
	Port      *int     `json:"port,omitempty"`
	Interval  *int     `json:"interval,omitempty"`
	Timeout   *int     `json:"timeout,omitempty"`
	DownCount *int     `json:"down-count,omitempty"`
	UpCount   *int     `json:"up-count,omitempty"`
}

// ─── Template data ────────────────────────────────────────────────────────────

// cfgCheckWord is a word the model takes in place of an address.
type cfgCheckWord struct {
	schema.IdentityOption
	Checked bool
}

// cfgCheckNum is a number setting: the stored value or the default.
type cfgCheckNum struct {
	Leaf    string
	Label   string
	Desc    string
	Value   string
	Default bool
	Lo, Hi  string
}

type cfgCheckOption struct {
	schema.IdentityOption
	Selected bool
}

type cfgCheck struct {
	Name          string
	Targets       string // every target, for the table
	Addresses     string // the targets that are addresses, for the form
	Words         []cfgCheckWord
	Interface     string
	Ifaces        []string
	Methods       []cfgCheckOption
	Method        string
	MethodDefault bool
	PortMethods   string // the methods that take a port, space separated
	ShowPort      bool
	Port          cfgCheckNum
	Nums          []cfgCheckNum // interval, timeout and the counts
	Routes        []string      // static routes that follow the check
	Desc          map[string]string
}

// ─── Page ────────────────────────────────────────────────────────────────────

// fetchChecks reads the connectivity checks of the candidate, by name.
func fetchChecks(ctx context.Context, rc restconf.Fetcher) ([]checkJSON, error) {
	var raw checkSystemWrapper
	// RESTCONF reads a list only by key, so the checks come with system
	err := rc.Get(ctx, candidatePath+"/ietf-system:system", &raw)
	if err != nil && restconf.IsNotFound(err) {
		err = rc.Get(ctx, "/ds/ietf-datastores:running/ietf-system:system", &raw)
	}
	if err != nil && !restconf.IsNotFound(err) {
		return nil, err
	}
	checks := raw.System.Checks
	sort.Slice(checks, func(i, j int) bool { return checks[i].Name < checks[j].Name })
	return checks, nil
}

var checkWhenMethodRe = regexp.MustCompile(`method = '([^']+)'`)

// checkPortMethods reads from the model which methods take a port, they
// are named in the when expression of the leaf.
func checkPortMethods(mgr *schema.Manager) []string {
	var methods []string
	if node := leafAt(mgr, checkPath+"/port"); node != nil {
		for _, m := range checkWhenMethodRe.FindAllStringSubmatch(node.When, -1) {
			methods = append(methods, m[1])
		}
	}
	return methods
}

func checkDesc(mgr *schema.Manager) map[string]string {
	desc := map[string]string{"check": schema.DescriptionOf(mgr, checkPath)}
	for _, leaf := range []string{"name", "target", "interface", "method", "port", "interval", "timeout", "down-count", "up-count"} {
		desc[leaf] = schema.DescriptionOf(mgr, checkPath+"/"+leaf)
	}
	return desc
}

func checkNum(mgr *schema.Manager, desc map[string]string, leaf, label string, stored *int) cfgCheckNum {
	s := ""
	if stored != nil {
		s = strconv.Itoa(*stored)
	}
	n := cfgCheckNum{Leaf: leaf, Label: label, Desc: desc[leaf]}
	n.Value, n.Default = shownLeaf(mgr, checkPath+"/"+leaf, s)
	n.Lo, n.Hi = schema.RangeBounds(schemaRange(mgr, checkPath+"/"+leaf))
	return n
}

// checkRow is what the page shows of a check.  An empty check is the
// one the add dialog starts from.
func checkRow(mgr *schema.Manager, c checkJSON, ifaces []string, desc map[string]string) cfgCheck {
	row := cfgCheck{
		Name:      c.Name,
		Targets:   strings.Join(c.Targets, ", "),
		Interface: c.Interface,
		Ifaces:    ifaces,
		Desc:      desc,
		Port:      checkNum(mgr, desc, "port", "Port", c.Port),
		Nums: []cfgCheckNum{
			checkNum(mgr, desc, "interval", "Interval", c.Interval),
			checkNum(mgr, desc, "timeout", "Timeout", c.Timeout),
			checkNum(mgr, desc, "down-count", "Down count", c.DownCount),
			checkNum(mgr, desc, "up-count", "Up count", c.UpCount),
		},
	}
	if c.Interface != "" && !slices.Contains(ifaces, c.Interface) {
		row.Ifaces = append([]string{c.Interface}, ifaces...)
	}

	words := schema.OptionsFor(mgr, checkPath+"/target")
	var addrs []string
	for _, t := range c.Targets {
		if !slices.ContainsFunc(words, func(w schema.IdentityOption) bool { return w.Value == t }) {
			addrs = append(addrs, t)
		}
	}
	row.Addresses = strings.Join(addrs, ", ")
	for _, w := range words {
		row.Words = append(row.Words, cfgCheckWord{w, slices.Contains(c.Targets, w.Value)})
	}

	row.Method, row.MethodDefault = shownLeaf(mgr, checkPath+"/method", c.Method)
	for _, o := range schema.OptionsFor(mgr, checkPath+"/method") {
		row.Methods = append(row.Methods, cfgCheckOption{o, o.Value == row.Method})
	}
	row.PortMethods = strings.Join(checkPortMethods(mgr), " ")
	row.ShowPort = slices.Contains(checkPortMethods(mgr), row.Method)
	return row
}

// checkRoutes is the static routes that follow each check, by check name.
func checkRoutes(ctx context.Context, rc restconf.Fetcher) (map[string][]string, error) {
	h := ConfigureRoutesHandler{RC: rc}
	cpps, err := h.fetchProtocols(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string][]string{}
	for _, cpp := range cpps {
		for _, rt := range append(cpp.StaticRoutes.routes("ipv4"), cpp.StaticRoutes.routes("ipv6")...) {
			if rt.Check != "" {
				used[rt.Check] = append(used[rt.Check], rt.Prefix)
			}
		}
	}
	return used, nil
}

// ─── Page ────────────────────────────────────────────────────────────────────

type cfgChecksPageData struct {
	PageData
	Error    string
	Checks   []cfgCheck
	NewCheck cfgCheck // what the add dialog starts from
	Desc     map[string]string
}

// ConfigureConnectivityHandler serves the Configure > Connectivity Checks page.
type ConfigureConnectivityHandler struct {
	Template *template.Template
	RC       restconf.Fetcher
	Schema   *schema.Cache
}

// GET /configure/connectivity
func (h *ConfigureConnectivityHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := cfgChecksPageData{
		PageData: newPageData(w, r, "configure-connectivity", "Connectivity Checks"),
	}
	mgr := data.awaitSchema(h.Schema, r)
	if mgr == nil {
		renderPage(w, r, h.Template, "configure-connectivity.html", data)
		return
	}

	ctx := r.Context()
	var (
		checks []checkJSON
		err    error
		ifaces []ifaceJSON
		used   map[string][]string
		wg     sync.WaitGroup
	)
	wg.Add(3)
	go func() { defer wg.Done(); checks, err = fetchChecks(ctx, h.RC) }()
	go func() { defer wg.Done(); ifaces = candidateIfaces(ctx, h.RC) }()
	go func() { defer wg.Done(); used, _ = checkRoutes(ctx, h.RC) }()
	wg.Wait()
	if err != nil {
		log.Printf("configure connectivity: %v", err)
		data.Error = "Could not read the connectivity checks"
	}

	var inUse []string
	for _, c := range checks {
		if c.Interface != "" {
			inUse = append(inUse, c.Interface)
		}
	}
	choices := ifaceChoices(ifaces, inUse)
	data.Desc = checkDesc(mgr)
	for _, c := range checks {
		row := checkRow(mgr, c, choices, data.Desc)
		row.Routes = used[c.Name]
		data.Checks = append(data.Checks, row)
	}
	data.NewCheck = checkRow(mgr, checkJSON{}, choices, data.Desc)

	renderPage(w, r, h.Template, "configure-connectivity.html", data)
}

// ─── Forms ───────────────────────────────────────────────────────────────────

func checkFormInt(r *http.Request, mgr *schema.Manager, leaf, label string) (int, bool, error) {
	v := strings.TrimSpace(r.FormValue(leaf))
	if v == "" {
		return 0, false, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %q is not a number", label, v)
	}
	lo, hi := schema.RangeBounds(schemaRange(mgr, checkPath+"/"+leaf))
	if l, err := strconv.Atoi(lo); err == nil && n < l {
		return 0, false, fmt.Errorf("%s: at least %s", label, lo)
	}
	if h, err := strconv.Atoi(hi); err == nil && n > h {
		return 0, false, fmt.Errorf("%s: at most %s", label, hi)
	}
	return n, true, nil
}

// checkFromForm is the list entry a form describes, without the
// settings left at their defaults.
func checkFromForm(r *http.Request, mgr *schema.Manager, name string) (map[string]any, error) {
	var targets []string
	for _, f := range strings.FieldsFunc(r.FormValue("addresses"), func(c rune) bool {
		return c == ',' || c == ' ' || c == '\n' || c == '\r' || c == '\t'
	}) {
		ip, err := netip.ParseAddr(f)
		if err != nil || ip.Zone() != "" {
			return nil, fmt.Errorf("targets: %q is not an IP address", f)
		}
		if !slices.Contains(targets, f) {
			targets = append(targets, f)
		}
	}
	for _, w := range schema.OptionsFor(mgr, checkPath+"/target") {
		if slices.Contains(r.Form["word"], w.Value) {
			targets = append(targets, w.Value)
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("a target is required")
	}

	entry := map[string]any{"name": name, "target": targets}
	if v := r.FormValue("interface"); v != "" {
		entry["interface"] = v
	}
	method, _ := shownLeaf(mgr, checkPath+"/method", r.FormValue("method"))
	if v := r.FormValue("method"); v != "" {
		entry["method"] = v
	}
	leaves := []struct{ leaf, label string }{
		{"interval", "interval"}, {"timeout", "timeout"}, {"down-count", "down count"}, {"up-count", "up count"},
	}
	if slices.Contains(checkPortMethods(mgr), method) {
		leaves = append(leaves, struct{ leaf, label string }{"port", "port"})
	}
	for _, l := range leaves {
		n, ok, err := checkFormInt(r, mgr, l.leaf, l.label)
		if err != nil {
			return nil, err
		}
		if ok {
			entry[l.leaf] = n
		}
	}
	pruneDefaults(mgr, checkPath, entry)
	return entry, nil
}

func checkEntryPath(name string) string {
	return checkPath + "=" + restconf.EscapeKey(name)
}

// AddCheck adds a connectivity check.
// POST /configure/connectivity
func (h *ConfigureConnectivityHandler) AddCheck(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	mgr := h.Schema.Manager()
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		renderSaveError(w, fmt.Errorf("a name is required"))
		return
	}
	if !leafPatternOK(mgr, checkPath+"/name", name) {
		renderSaveError(w, fmt.Errorf("name: %q has characters a name cannot have", name))
		return
	}
	checks, err := fetchChecks(r.Context(), h.RC)
	if err != nil {
		log.Printf("configure checks add %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	if slices.ContainsFunc(checks, func(c checkJSON) bool { return c.Name == name }) {
		renderSaveError(w, fmt.Errorf("there is already a check named %s", name))
		return
	}
	entry, err := checkFromForm(r, mgr, name)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Merge(checkEntryPath(name), map[string]any{"infix-system:connectivity-check": []map[string]any{entry}})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure checks add %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Connectivity check "+name+" added", "/configure/connectivity")
}

// SaveCheck replaces a connectivity check, the form shows all of it.
// PUT /configure/connectivity/{name}
func (h *ConfigureConnectivityHandler) SaveCheck(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := r.ParseForm(); err != nil || name == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	entry, err := checkFromForm(r, h.Schema.Manager(), name)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Replace(checkEntryPath(name), map[string]any{"infix-system:connectivity-check": []map[string]any{entry}})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure checks save %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Connectivity check "+name+" staged", "/configure/connectivity")
}

// DeleteCheck removes a connectivity check that no static route follows.
// DELETE /configure/connectivity/{name}
func (h *ConfigureConnectivityHandler) DeleteCheck(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	used, err := checkRoutes(r.Context(), h.RC)
	if err != nil {
		log.Printf("configure checks delete %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	if routes := used[name]; len(routes) > 0 {
		renderSaveError(w, fmt.Errorf("route %s follows this check, change the route first", routes[0]))
		return
	}
	p := restconf.NewYangPatch(candidatePath)
	p.Remove(checkEntryPath(name))
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure checks delete %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Connectivity check "+name+" deleted", "/configure/connectivity")
}
