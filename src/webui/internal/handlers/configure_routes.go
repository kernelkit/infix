// SPDX-License-Identifier: MIT

package handlers

import (
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"

	"github.com/kernelkit/infix/src/features"
)

// ─── RESTCONF paths ──────────────────────────────────────────────────────────

const (
	staticCPPSuffix  = "/ietf-routing:routing/control-plane-protocols/control-plane-protocol=infix-routing%3Astatic,static"
	staticRtSuffix   = staticCPPSuffix + "/static-routes"
	staticIPv4Suffix = staticRtSuffix + "/ietf-ipv4-unicast-routing:ipv4"
	staticIPv6Suffix = staticRtSuffix + "/ietf-ipv6-unicast-routing:ipv6"
)

// ─── RESTCONF JSON types ──────────────────────────────────────────────────────

type staticRoutesJSON struct {
	IPv4 *staticIPJSON `json:"ietf-ipv4-unicast-routing:ipv4,omitempty"`
	IPv6 *staticIPJSON `json:"ietf-ipv6-unicast-routing:ipv6,omitempty"`
}

type staticIPJSON struct {
	Routes []staticRouteJSON `json:"route"`
}

type staticRouteJSON struct {
	Prefix  string            `json:"destination-prefix"`
	NextHop staticNextHopJSON `json:"next-hop"`
	Check   string            `json:"infix-routing:connectivity-check,omitempty"`
}

// routes lists the static routes of the family, "ipv4" or "ipv6".
func (s staticRoutesJSON) routes(family string) []staticRouteJSON {
	ip := s.IPv4
	if family == "ipv6" {
		ip = s.IPv6
	}
	if ip == nil {
		return nil
	}
	return ip.Routes
}

type staticNextHopJSON struct {
	Address   string `json:"next-hop-address,omitempty"`
	Interface string `json:"outgoing-interface,omitempty"`
}

// ─── Template data ────────────────────────────────────────────────────────────

type cfgRouteEntry struct {
	Family    string // "ipv4" or "ipv6"
	Prefix    string
	NextHop   string
	Interface string
	Check     string // connectivity check the route follows
}

type cfgRoutesPageData struct {
	PageData
	Routes []cfgRouteEntry // IPv4, then IPv6
	Ifaces []string        // outgoing interfaces to choose from
	CheckNames []string        // connectivity checks a route can follow
	// Routing protocols, in images with FRR
	Protocols    []rtRow
	Addable      []rtProto // not yet set up, offered by the add dialog
	NoForwarding []rtNoForwarding
	Desc         map[string]string
	Error        string
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// ConfigureRoutesHandler serves the Configure > Routing page.
type ConfigureRoutesHandler struct {
	Template *template.Template
	RC       restconf.Fetcher
	Schema   *schema.Cache
}

// Overview renders the Configure > Routing page reading from the candidate.
// GET /configure/routes
func (h *ConfigureRoutesHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := cfgRoutesPageData{
		PageData: newPageData(w, r, "configure-routes", "Routing"),
	}

	mgr := data.awaitSchema(h.Schema, r)
	if mgr == nil {
		renderPage(w, r, h.Template, "configure-routes.html", data)
		return
	}
	protocols := mgr != nil && data.Capabilities.Has(features.Routing)

	// The protocols and the interfaces
	ctx := r.Context()
	var (
		cpps     []rtProtoJSON
		ifaces   []ifaceJSON
		checks   []checkJSON
		err      error
		checkErr error
		wg       sync.WaitGroup
	)
	wg.Add(1)
	go func() { defer wg.Done(); checks, checkErr = fetchChecks(ctx, h.RC) }()
	wg.Add(1)
	go func() { defer wg.Done(); cpps, err = h.fetchProtocols(ctx) }()
	wg.Add(1)
	go func() { defer wg.Done(); ifaces = h.fetchRoutingIfaces(ctx) }()
	wg.Wait()
	if err != nil {
		log.Printf("configure routes: %v", err)
		data.Error = "Could not read the routing configuration"
	}
	if checkErr != nil {
		log.Printf("configure routes: connectivity checks: %v", checkErr)
		data.Error = "Could not read the connectivity checks"
	}

	if mgr != nil {
		rt := "/ietf-routing:routing/control-plane-protocols/control-plane-protocol/static-routes/ietf-ipv4-unicast-routing:ipv4/route"
		data.Desc = map[string]string{
			"prefix":    schema.DescriptionOf(mgr, rt+"/destination-prefix"),
			"nexthop":   schema.DescriptionOf(mgr, rt+"/next-hop/next-hop-address"),
			"interface": schema.DescriptionOf(mgr, rt+"/next-hop/outgoing-interface"),
		}
		if protocols && err == nil {
			buildRoutingProtocols(mgr, cpps, ifaces, &data)
		}
	}

	if entry := findInstance(cpps, "infix-routing:static"); entry != nil {
		for _, family := range []string{"ipv4", "ipv6"} {
			for _, rt := range entry.StaticRoutes.routes(family) {
				data.Routes = append(data.Routes, cfgRouteEntry{
					Family:    family,
					Prefix:    rt.Prefix,
					NextHop:   rt.NextHop.Address,
					Interface: rt.NextHop.Interface,
					Check:     rt.Check,
				})
			}
		}
	}

	var used []string
	for _, rt := range data.Routes {
		if rt.Interface != "" {
			used = append(used, rt.Interface)
		}
	}
	data.Ifaces = ifaceChoices(ifaces, used)
	if mgr != nil && leafAt(mgr, checkPath) != nil {
		data.Desc["route-check"] = schema.DescriptionOf(mgr,
			"/ietf-routing:routing/control-plane-protocols/control-plane-protocol/static-routes/ietf-ipv4-unicast-routing:ipv4/route/infix-routing:connectivity-check")
		for _, c := range checks {
			data.CheckNames = append(data.CheckNames, c.Name)
		}
	}

	tmplName := "configure-routes.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// AddRoute adds a static route to the candidate datastore.
// POST /configure/routes
func (h *ConfigureRoutesHandler) AddRoute(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	prefix := strings.TrimSpace(r.FormValue("prefix"))
	nexthop := strings.TrimSpace(r.FormValue("nexthop"))
	iface := strings.TrimSpace(r.FormValue("interface"))
	check := r.FormValue("check")

	// The family follows from the destination, e.g. 10.0.0.0/8 or 2001:db8::/32
	family := "ipv4"
	if strings.Contains(prefix, ":") {
		family = "ipv6"
	}
	ipKey, _, _ := familyKeys(family)
	if prefix == "" {
		renderSaveError(w, fmt.Errorf("destination prefix is required"))
		return
	}
	if _, err := netip.ParsePrefix(prefix); err != nil {
		renderSaveError(w, fmt.Errorf("destination prefix: %q is not a valid prefix", prefix))
		return
	}
	if nexthop == "" && iface == "" {
		renderSaveError(w, fmt.Errorf("next-hop address or outgoing interface is required"))
		return
	}
	if _, err := netip.ParseAddr(nexthop); nexthop != "" && err != nil {
		renderSaveError(w, fmt.Errorf("next-hop: %q is not a valid address", nexthop))
		return
	}

	nhMap := map[string]any{}
	if nexthop != "" {
		nhMap["next-hop-address"] = nexthop
	}
	if iface != "" {
		nhMap["outgoing-interface"] = iface
	}
	route := map[string]any{"destination-prefix": prefix, "next-hop": nhMap}
	if check != "" {
		route["infix-routing:connectivity-check"] = check
	}

	// PATCH at the routing root so the CPP is created if absent (merge semantics).
	// ipv4/ipv6 containers live under the static-routes intermediate container.
	body := map[string]any{
		"ietf-routing:routing": map[string]any{
			"control-plane-protocols": map[string]any{
				"control-plane-protocol": []map[string]any{{
					"type": "infix-routing:static",
					"name": "static",
					"static-routes": map[string]any{
						ipKey: map[string]any{
							"route": []map[string]any{route},
						},
					},
				}},
			},
		},
	}
	if err := h.RC.Patch(r.Context(), candidatePath+"/ietf-routing:routing", body); err != nil {
		log.Printf("configure routes add %q: %v", prefix, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Route added", "/configure/routes")
}

// UpdateRoute replaces the next-hop of an existing static route.
// PUT /configure/routes
func (h *ConfigureRoutesHandler) UpdateRoute(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	prefix := strings.TrimSpace(r.FormValue("prefix"))
	nexthop := strings.TrimSpace(r.FormValue("nexthop"))
	iface := strings.TrimSpace(r.FormValue("interface"))
	check := r.FormValue("check")

	_, suffix, ok := familyKeys(r.FormValue("family"))
	if !ok || prefix == "" {
		renderSaveError(w, fmt.Errorf("invalid address family or prefix"))
		return
	}
	if nexthop == "" && iface == "" {
		renderSaveError(w, fmt.Errorf("next-hop address or outgoing interface is required"))
		return
	}

	nhMap := map[string]any{}
	if nexthop != "" {
		nhMap["next-hop-address"] = nexthop
	}
	if iface != "" {
		nhMap["outgoing-interface"] = iface
	}

	var routeKey string
	switch r.FormValue("family") {
	case "ipv4":
		routeKey = "ietf-ipv4-unicast-routing:route"
	case "ipv6":
		routeKey = "ietf-ipv6-unicast-routing:route"
	}

	path := candidatePath + suffix + "/route=" + restconf.EscapeKey(prefix)
	route := map[string]any{"destination-prefix": prefix, "next-hop": nhMap}
	if check != "" {
		route["infix-routing:connectivity-check"] = check
	}
	body := map[string]any{routeKey: []map[string]any{route}}
	if err := h.RC.Put(r.Context(), path, body); err != nil {
		log.Printf("configure routes update %q: %v", prefix, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Route updated", "/configure/routes")
}

// DeleteRoute removes a static route from the candidate datastore.
// DELETE /configure/routes?family=ipv4&prefix=10.0.0.0/24
func (h *ConfigureRoutesHandler) DeleteRoute(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	_, suffix, ok := familyKeys(r.URL.Query().Get("family"))
	if !ok || prefix == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	path := candidatePath + suffix + "/route=" + restconf.EscapeKey(prefix)
	if err := h.RC.Delete(r.Context(), path); err != nil {
		log.Printf("configure routes delete %q: %v", prefix, err)
		renderSaveError(w, err)
		return
	}
	// The last route takes the static protocol instance with it.
	cpps, err := h.fetchProtocols(r.Context())
	if err == nil {
		if st := findInstance(cpps, "infix-routing:static"); st != nil && !hasStaticRoutes(st) {
			err = h.RC.Delete(r.Context(), candidatePath+staticCPPSuffix)
		}
	}
	if err != nil && !restconf.IsNotFound(err) && !restconf.IsDataMissing(err) {
		log.Printf("configure routes delete static instance: %v", err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Route deleted", "/configure/routes")
}

func hasStaticRoutes(p *rtProtoJSON) bool {
	return (p.StaticRoutes.IPv4 != nil && len(p.StaticRoutes.IPv4.Routes) > 0) ||
		(p.StaticRoutes.IPv6 != nil && len(p.StaticRoutes.IPv6.Routes) > 0)
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

// familyKeys maps an address family string ("ipv4" or "ipv6") to the
// YANG module-qualified ipv4/ipv6 key and the RESTCONF path suffix for that
// family's route list. ok is false for unknown family values.
func familyKeys(family string) (ipKey, suffix string, ok bool) {
	switch family {
	case "ipv4":
		return "ietf-ipv4-unicast-routing:ipv4", staticIPv4Suffix, true
	case "ipv6":
		return "ietf-ipv6-unicast-routing:ipv6", staticIPv6Suffix, true
	}
	return "", "", false
}
