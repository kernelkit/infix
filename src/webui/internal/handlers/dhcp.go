// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"infix/webui/internal/restconf"
)

// ─── DHCP types ──────────────────────────────────────────────────────────────

// DHCPLease is a single active DHCP lease.
type DHCPLease struct {
	Address  string
	MAC      string
	Hostname string
	Expires  string // relative or "never"
	ClientID string
}

// DHCPStats holds DHCP packet counters.
type DHCPStats struct {
	InDiscoveries int64
	InRequests    int64
	InReleases    int64
	OutOffers     int64
	OutAcks       int64
	OutNaks       int64
}

// DHCPSubnet is a served subnet and its leases, in address order.
type DHCPSubnet struct {
	Subnet      string // empty for leases outside every configured subnet
	Description string
	Leases      []DHCPLease
}

// DHCPData is the parsed DHCP server state.
type DHCPData struct {
	Enabled bool
	Subnets []DHCPSubnet // only those with leases, in subnet order
	Stats   DHCPStats
}

// DHCPRelayPort is what requests are relayed from: a bridge port, or
// the interface itself when it is not a bridge, then without a name.
type DHCPRelayPort struct {
	Name        string
	Requests    int64
	Relayed     int64
	Dropped     int64
	Replies     int64
	Client      string // MAC of the client last relayed for
	Address     string // the address it got
	LastRequest string // relative
}

// DHCPRelayInterface is an interface that is relayed from.
type DHCPRelayInterface struct {
	Name    string
	Gateway string // empty while the interface has no address
	Ports   []DHCPRelayPort
}

// DHCPRelayServer is a server requests are relayed to.
type DHCPRelayServer struct {
	Address   string
	Interface string // empty for a global server
	Requests  int64
	Replies   int64
	LastReply string // relative
}

// DHCPRelayData is the parsed DHCP relay agent state.
type DHCPRelayData struct {
	Enabled    bool
	Interfaces []DHCPRelayInterface
	Servers    []DHCPRelayServer
}

// ─── Page data ───────────────────────────────────────────────────────────────

type dhcpPageData struct {
	PageData
	DHCP  *DHCPData
	Relay *DHCPRelayData
	Error string
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// DHCPHandler serves the DHCP status page.
type DHCPHandler struct {
	Template *template.Template
	RC       *restconf.Client
}

// Overview renders the DHCP page (GET /dhcp).
func (h *DHCPHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := dhcpPageData{
		PageData: newPageData(w, r, "dhcp", "DHCP Services"),
	}

	ctx := context.WithoutCancel(r.Context())

	var raw struct {
		DHCP struct {
			Enabled *yangBool `json:"enabled"` // absent is the default, true
			Subnet  []struct {
				Subnet      string `json:"subnet"`
				Description string `json:"description"`
			} `json:"subnet"`
			Leases struct {
				Lease []struct {
					Address  string `json:"address"`
					PhysAddr string `json:"phys-address"`
					Hostname string `json:"hostname"`
					Expires  string `json:"expires"`
					ClientID string `json:"client-id"`
				} `json:"lease"`
			} `json:"leases"`
			Statistics struct {
				OutOffers     yangInt64 `json:"out-offers"`
				OutAcks       yangInt64 `json:"out-acks"`
				OutNaks       yangInt64 `json:"out-naks"`
				InDiscoveries yangInt64 `json:"in-discovers"`
				InRequests    yangInt64 `json:"in-requests"`
				InReleases    yangInt64 `json:"in-releases"`
			} `json:"statistics"`
		} `json:"infix-dhcp-server:dhcp-server"`
	}
	var (
		relay    dhcpRelayRaw
		relayErr error
		wg       sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		relayErr = h.RC.Get(ctx, "/data/infix-dhcp-relay:dhcp-relay", &relay)
	}()
	err := h.RC.Get(ctx, "/data/infix-dhcp-server:dhcp-server", &raw)
	wg.Wait()
	switch {
	case restconf.IsNotFound(err) || (err == nil && len(raw.DHCP.Subnet) == 0):
		// No subnet to serve, no server
	case err != nil:
		log.Printf("restconf dhcp-server: %v", err)
		data.Error = "Failed to fetch DHCP data"
	default:
		d := raw.DHCP
		dhcp := &DHCPData{
			Enabled: d.Enabled == nil || bool(*d.Enabled),
			Stats: DHCPStats{
				InDiscoveries: int64(d.Statistics.InDiscoveries),
				InRequests:    int64(d.Statistics.InRequests),
				InReleases:    int64(d.Statistics.InReleases),
				OutOffers:     int64(d.Statistics.OutOffers),
				OutAcks:       int64(d.Statistics.OutAcks),
				OutNaks:       int64(d.Statistics.OutNaks),
			},
		}
		var subnets []DHCPSubnet
		for _, sn := range d.Subnet {
			subnets = append(subnets, DHCPSubnet{Subnet: sn.Subnet, Description: sn.Description})
		}
		var leases []DHCPLease
		for _, l := range d.Leases.Lease {
			leases = append(leases, DHCPLease{
				Address:  l.Address,
				MAC:      l.PhysAddr,
				Hostname: l.Hostname,
				Expires:  formatDHCPExpiry(l.Expires),
				ClientID: l.ClientID,
			})
		}
		dhcp.Subnets = groupDHCPLeases(subnets, leases)
		data.DHCP = dhcp
	}

	switch {
	case restconf.IsNotFound(relayErr):
	case relayErr != nil:
		log.Printf("restconf dhcp-relay: %v", relayErr)
		data.Error = "Failed to fetch DHCP data"
	default:
		data.Relay = parseDHCPRelay(relay)
	}

	tmplName := "dhcp.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

type dhcpRelayStats struct {
	Requests yangInt64 `json:"requests-received"`
	Relayed  yangInt64 `json:"requests-relayed"`
	Dropped  yangInt64 `json:"requests-dropped"`
	Replies  yangInt64 `json:"replies-relayed"`
}

type dhcpRelayClient struct {
	PhysAddr    string `json:"phys-address"`
	Address     string `json:"address"`
	LastRequest string `json:"last-request"`
}

type dhcpRelayServerRaw struct {
	Address    string `json:"address"`
	Statistics struct {
		Requests  yangInt64 `json:"requests-sent"`
		Replies   yangInt64 `json:"replies-received"`
		LastReply string    `json:"last-reply"`
	} `json:"statistics"`
}

// dhcpRelayRaw is the operational dhcp-relay container.  Statistics is
// only there for what the relay agent relays from, a port that is just
// configured, e.g. as disabled, has none.
type dhcpRelayRaw struct {
	Relay struct {
		Enabled   *yangBool            `json:"enabled"`
		Server    []dhcpRelayServerRaw `json:"server"`
		Interface []struct {
			Name       string               `json:"name"`
			Gateway    string               `json:"gateway-address"`
			Statistics *dhcpRelayStats      `json:"statistics"`
			Client     dhcpRelayClient      `json:"client"`
			Server     []dhcpRelayServerRaw `json:"server"`
			Port       []struct {
				Name       string          `json:"name"`
				Statistics *dhcpRelayStats `json:"statistics"`
				Client     dhcpRelayClient `json:"client"`
			} `json:"port"`
		} `json:"interface"`
	} `json:"infix-dhcp-relay:dhcp-relay"`
}

// parseDHCPRelay returns the relay agent state, nil when no interface
// is set up to relay from.
func parseDHCPRelay(raw dhcpRelayRaw) *DHCPRelayData {
	r := raw.Relay
	if len(r.Interface) == 0 {
		return nil
	}

	port := func(name string, st *dhcpRelayStats, c dhcpRelayClient) DHCPRelayPort {
		return DHCPRelayPort{
			Name:        name,
			Requests:    int64(st.Requests),
			Relayed:     int64(st.Relayed),
			Dropped:     int64(st.Dropped),
			Replies:     int64(st.Replies),
			Client:      c.PhysAddr,
			Address:     c.Address,
			LastRequest: formatDHCPAgo(c.LastRequest),
		}
	}

	relay := &DHCPRelayData{Enabled: r.Enabled == nil || bool(*r.Enabled)}
	servers := func(list []dhcpRelayServerRaw, ifname string) {
		for _, s := range list {
			relay.Servers = append(relay.Servers, DHCPRelayServer{
				Address:   s.Address,
				Interface: ifname,
				Requests:  int64(s.Statistics.Requests),
				Replies:   int64(s.Statistics.Replies),
				LastReply: formatDHCPAgo(s.Statistics.LastReply),
			})
		}
	}

	servers(r.Server, "")
	for _, ifc := range r.Interface {
		entry := DHCPRelayInterface{Name: ifc.Name, Gateway: ifc.Gateway}
		for _, p := range ifc.Port {
			if p.Statistics != nil {
				entry.Ports = append(entry.Ports, port(p.Name, p.Statistics, p.Client))
			}
		}
		// Not a bridge, the interface is its own only port
		if len(entry.Ports) == 0 && ifc.Statistics != nil {
			entry.Ports = append(entry.Ports, port("", ifc.Statistics, ifc.Client))
		}
		relay.Interfaces = append(relay.Interfaces, entry)
		servers(ifc.Server, ifc.Name)
	}

	return relay
}

// formatDHCPAgo converts a YANG date-and-time to how long ago it was,
// empty for no time.
func formatDHCPAgo(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	return formatRelDuration(time.Since(t).Abs()) + " ago"
}

// groupDHCPLeases puts each lease in the subnet that holds its address,
// or in a trailing group without a subnet, and sorts both by address.
func groupDHCPLeases(subnets []DHCPSubnet, leases []DHCPLease) []DHCPSubnet {
	prefix := func(s DHCPSubnet) netip.Prefix {
		p, _ := netip.ParsePrefix(s.Subnet)
		return p
	}
	addr := func(l DHCPLease) netip.Addr {
		a, _ := netip.ParseAddr(l.Address)
		return a
	}

	slices.SortFunc(subnets, func(a, b DHCPSubnet) int {
		return prefix(a).Addr().Compare(prefix(b).Addr())
	})
	slices.SortFunc(leases, func(a, b DHCPLease) int {
		return addr(a).Compare(addr(b))
	})

	other := DHCPSubnet{}
	for _, l := range leases {
		i := slices.IndexFunc(subnets, func(s DHCPSubnet) bool {
			return prefix(s).Contains(addr(l))
		})
		if i < 0 {
			other.Leases = append(other.Leases, l)
		} else {
			subnets[i].Leases = append(subnets[i].Leases, l)
		}
	}

	groups := slices.DeleteFunc(subnets, func(s DHCPSubnet) bool { return len(s.Leases) == 0 })
	if len(other.Leases) > 0 {
		groups = append(groups, other)
	}
	return groups
}

// formatDHCPExpiry converts a YANG date-and-time or "never" string to a
// human-readable relative expiry string.
func formatDHCPExpiry(s string) string {
	if s == "" || s == "never" {
		return "never"
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		// Try without timezone
		t, err = time.Parse("2006-01-02T15:04:05", s)
		if err != nil {
			return s
		}
	}
	d := time.Until(t)
	if d < 0 {
		d = -d
		return "expired " + formatRelDuration(d) + " ago"
	}
	return "in " + formatRelDuration(d)
}

// formatRelDuration formats a time.Duration in a compact human-readable form.
func formatRelDuration(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours())/24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}
