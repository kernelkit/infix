// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"html/template"
	"log"
	"net/http"
	"sync"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

const dhcpPage = "/configure/dhcp"

type cfgDHCPPageData struct {
	PageData
	Loading bool
	Empty   bool // nothing is set up, the page is the wizard
	Wizard  cfgDHCPWizard
	Server  cfgDHCPSrvData
	Relay   cfgRelayData
}

// ConfigureDHCPHandler serves the Configure > DHCP Services page.
type ConfigureDHCPHandler struct {
	Template *template.Template
	RC       restconf.Fetcher
	Schema   *schema.Cache
}

// Overview renders the Configure > DHCP Services page reading from the candidate.
// GET /configure/dhcp
func (h *ConfigureDHCPHandler) Overview(w http.ResponseWriter, r *http.Request) {
	mgr := h.Schema.Manager()
	data := cfgDHCPPageData{
		PageData: newPageData(w, r, "configure-dhcp", "DHCP Services"),
		Loading:  mgr == nil,
	}
	if !data.Loading {
		h.load(r.Context(), mgr, &data)
	}

	tmplName := "configure-dhcp.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func (h *ConfigureDHCPHandler) load(ctx context.Context, mgr *schema.Manager, data *cfgDHCPPageData) {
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
	if serr != nil {
		log.Printf("configure dhcp server: %v", serr)
		data.Server.Error = "Could not read the DHCP server configuration"
	}
	if rerr != nil {
		log.Printf("configure dhcp relay: %v", rerr)
		data.Relay.Error = "Could not read the DHCP relay configuration"
	}
	buildDHCPSrvPage(mgr, srv, ifaces, &data.Server)
	data.Relay.LocalServer = len(srv.Subnets) > 0
	buildRelayPage(mgr, relay, ifaces, &data.Relay)

	// Set up is having something to serve or relay, enabled or not
	server := len(srv.Subnets) > 0
	agent := relay.Option82 != nil || relay.ForceIdentity || len(relay.Servers) > 0 || len(relay.Interfaces) > 0
	data.Empty = !server && !agent
	data.Server.Folded = !server && agent
	data.Relay.Folded = !agent && server
	data.Wizard = buildDHCPWizard(srv, relay, ifaces)
	data.Wizard.Desc = map[string]string{
		"pool":           data.Server.Desc["pool"],
		"server-address": data.Relay.Desc["server-address"],
		"option82":       data.Relay.Desc["option82"],
		"port-trusted":   data.Relay.Desc["port-trusted"],
	}
}
