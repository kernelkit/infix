// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

const ifaceRoot = "/ietf-interfaces:interfaces"
const ifaceCandPath = candidatePath + ifaceRoot

// ─── RESTCONF JSON structs (configure-only fields) ───────────────────────────

type bridgeCfgJSON struct {
	IEEEGroupFwd []string             `json:"ieee-group-forward"`
	VLANs        *vlanFilterCfgJSON   `json:"vlans"` // non-nil means 802.1Q mode
	STP          *bridgeSTPCfgJSON    `json:"stp"`
	Multicast    *bridgeMulticastJSON `json:"multicast"`
}

type bridgeMulticastJSON struct {
	Snooping      *bool  `json:"snooping"`
	Querier       string `json:"querier"`
	QueryInterval *int   `json:"query-interval"`
}

type vlanFilterCfgJSON struct {
	Proto string       `json:"proto"`
	VLANs []bridgeVLAN `json:"vlan"`
}

type bridgeVLAN struct {
	VID      int      `json:"vid"`
	Untagged []string `json:"untagged"`
	Tagged   []string `json:"tagged"`
}

type bridgeSTPCfgJSON struct {
	ForceProtocol     string `json:"force-protocol"`
	HelloTime         *int   `json:"hello-time"`
	ForwardDelay      *int   `json:"forward-delay"`
	MaxAge            *int   `json:"max-age"`
	TransmitHoldCount *int   `json:"transmit-hold-count"`
	MaxHops           *int   `json:"max-hops"`
}

type lagCfgJSON struct {
	Mode string      `json:"mode"`
	Hash string      `json:"hash"`
	LACP lagLACPJSON `json:"lacp"`
}

type lagLACPJSON struct {
	Mode           string `json:"mode"`
	Rate           string `json:"rate"`
	SystemPriority *int   `json:"system-priority"`
}

type lagPortCfgJSON struct {
	LAG string `json:"lag"`
}

// ─── Template display types ───────────────────────────────────────────────────

type cfgVLANRow struct {
	VID         int
	UntaggedTxt string
	TaggedTxt   string
	UntaggedSet map[string]bool
	TaggedSet   map[string]bool
}

type cfgIfaceRow struct {
	ifaceJSON
	TypeSlug        string
	TypeDisplay     string
	AdminEnabled    bool   // true when enabled leaf absent (YANG default) or explicitly true
	MemberOf        string // bridge or lag name this interface belongs to
	AddrSummary     string
	ConfigTags      []string        // type-aware overview pills (DHCP, SLAAC, vid N, …)
	BridgeMembers   []string        // interface names that are ports of this bridge/lag
	BridgeMemberSet map[string]bool // for checkbox pre-selection
	PortCandidates  []string        // free ports + current members of this bridge/lag
	BridgeIs8021Q   bool
	VLANRows        []cfgVLANRow
	IsBridge        bool
	IsBridgePort    bool
	IsLag           bool
	IsLagPort       bool
	IsVlan          bool
	IsWifi          bool
	IsWireGuard     bool
	WGPublicKey     string // public half of the interface's private key, for its peers
	WifiMode        string // "station", "access-point" or "mesh-point" once known
	HasIP           bool   // can carry IP addresses
	// ParentBridgeIs8021Q says whether the bridge this port is attached
	// to has VLAN filtering on. PVID only makes sense in that mode, so
	// the bridge-port editor hides the field when this is false.
	ParentBridgeIs8021Q bool
	// PortRadio is a snapshot of the wifi-radio component mirrored into
	// the interface editor so the user can adjust country/band/channel
	// from the WiFi interface page without bouncing to Configure >
	// Hardware. Nil when the wifi/radio reference is empty or unknown.
	PortRadio *ifaceRadioMirror
	// MDIXState renders the *bool ethernet/mdi-x as a template-friendly
	// string: "" = absent (Auto-MDIX), "true" / "false" = explicit force.
	MDIXState     string
	Modem         *modemForm // set on an interface of type modem
	EthAutoneg    bool     // candidate value, or the YANG default when unset
	EthAutonegDefault bool // unset, EthAutoneg is the YANG default
	EthDuplex     string   // "" / "full" / "half"
	EthAdvertised []string // identityref leaf-list, empty = advertise all
	EthSupported  []string // identityref leaf-list from operational data
	// DHCP enabled flags — captured BEFORE the placeholder DHCP/DHCPv6
	// containers are seeded so the template can tell "configured" from
	// "auto-injected placeholder" apart.
	DHCPv4Enabled bool
	DHCPv6Enabled bool

	// QoS: the profile the port references, whether it carries its own
	// settings instead, and the egress shaper rate in Mbps as the form
	// shows it.
	QoSProfile    string
	QoSCustom     bool
	QoSShaperMbit string
	QoSShapers    []qosShaperRow
	QoSOver       string // the reservations exceed the port's speed
	QoSGates      qosGatesRow

	// Page-level bits copied onto each row so the per-interface IPv4/IPv6
	// blocks can render as standalone fragments — both inline on the full
	// page and on their own when a save handler re-renders just one block
	// (to surface confd-inferred values without collapsing the page).
	Desc          map[string]string
	DHCPv4Options []schema.IdentityOption
	DHCPv6Options []schema.IdentityOption
	// JustSaved marks a post-save re-render (renderIPBlock) so the DHCP
	// foldout auto-expands to reveal the freshly-inferred options.  False
	// on the normal page render, so foldouts stay collapsed there.
	JustSaved bool
	// SavedMsg carries a confirmation rendered inline in the block footer on
	// a post-save re-render.  The block is swapped via outerHTML, so the
	// triggering form (and its status span) is gone by the time any JS event
	// fires — server-rendering the confirmation is the only reliable place.
	SavedMsg string
}

// ifaceRadioMirror is the subset of wifi-radio fields we expose on the
// WiFi interface editor. The form posts to /configure/hardware/wifi/{name}
// so the backend stays single-sourced.
type ifaceRadioMirror struct {
	Name        string
	CountryCode string
	Band        string
	Channel     *int
}

type cfgIfacePageData struct {
	PageData
	Interfaces  []cfgIfaceRow
	AllNames    []string // every interface name (running config)
	BridgeNames []string // type=bridge only
	LagNames    []string // type=lag only
	// UnconfiguredPhysical lists physical Ethernet interfaces present in
	// operational state but NOT in running config — i.e. ports that have
	// been deleted and can be re-bound. Shown as datalist suggestions on
	// the Add Interface row so users don't have to remember the name.
	UnconfiguredPhysical []string
	Desc                 map[string]string

	// Add Interface modal — pre-computed once per page render so the
	// dialog has no per-tile-click latency. WizardTypes feeds the type
	// pulldown; WizardNames[slug] pre-fills each per-type fieldset's
	// name input (veth peer under key "veth-peer"); FreePortCandidates
	// and FreeLagCandidates are the bridge and LAG ports checkbox lists;
	// VlanDefaultName is the
	// initial value of the VLAN fieldset's name input
	// (<first-parent>.1) which JS keeps in sync when parent/vid change.
	// WizardAsymKeys is the keystore /asymmetric-keys name list for the
	// WireGuard private-key picker.
	WizardTypes           []ifaceTypeOption
	WizardNames           map[string]string
	FreePortCandidates    []string
	FreeLagCandidates     []string
	VlanDefaultName       string
	WizardAsymKeys        []string          // for WireGuard private-key picker
	WizardSymKeys         []symKeyEntry     // for WiFi PSK picker (Name + decoded cleartext)
	WizardWifiRadios      []wifiRadioOption // configured (in candidate)
	WizardAvailableRadios []string          // detected (operational) but not yet in candidate
	WizardCountry         string // box-wide country code in the candidate
	WizardCountryApplied  string // the one in effect, the channel lists follow it
	WifiCountryOptions    []schema.IdentityOption
	HasWifiRadio          bool // a radio is detected
	WizardBandOptions     []schema.IdentityOption
	WizardRadioCaps       string // per-radio bands and channels, JSON

	STPProtoOptions []schema.IdentityOption
	LagModeOptions  []schema.IdentityOption
	LagHashOptions  []schema.IdentityOption
	DHCPv4Options   []schema.IdentityOption
	DHCPv6Options   []schema.IdentityOption
	// MCRouterOptions populates the per-bridge-port multicast-router
	// select. Schema-driven; falls back to a tiny hardcoded list when
	// the schema lookup misses (e.g. older YANG).
	MCRouterOptions    []schema.IdentityOption
	WiFiSecOptionsAP   []schema.IdentityOption
	ModemNames, SIMNames []string // hardware components of those classes
	ModemIPTypes, ModemAuthTypes []schema.IdentityOption
	WiFiSecDefaultAP   string // YANG default of the security mode
	WiFiSecDefaultSta  string
	WiFiSecOptionsSta  []schema.IdentityOption
	WiFiQuerierOptions []schema.IdentityOption
	// BandOptions reused by the mirrored radio editor on WiFi
	// interface rows (same enum as the wizard).
	BandOptions []schema.IdentityOption
	// PSKKeys is the keystore symmetric-keys list for the WiFi security
	// secret picker (mirrors WizardSymKeys without the cleartext).
	PSKKeys []symKeyEntry
	// WGBags names the truststore public key bags a WireGuard peer can use.
	WGBags []string
	Error   string
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// ConfigureInterfacesHandler serves the Configure > Interfaces page.
type ConfigureInterfacesHandler struct {
	Template         *template.Template
	QoSPortsTemplate *template.Template // Configure > QoS > Ports
	TSNTemplate      *template.Template // Configure > TSN
	RC       restconf.Fetcher
	Schema   *schema.Cache
}

// manager returns the schema, nil until it is loaded.
func (h *ConfigureInterfacesHandler) manager() *schema.Manager {
	if h.Schema == nil {
		return nil
	}
	return h.Schema.Manager()
}

// Overview renders the Configure > Interfaces page.
// GET /configure/interfaces
func (h *ConfigureInterfacesHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := cfgIfacePageData{
		PageData: newPageData(w, r, "configure-interfaces", "Interfaces"),
	}

	mgr := data.awaitSchema(h.Schema, r)
	if mgr == nil {
		renderPage(w, r, h.Template, "configure-interfaces.html", data)
		return
	}
	if mgr != nil {
		// The list-entry path is /ietf-interfaces:interfaces/interface —
		// the singular form returns nil from entryAt() and silently
		// empties every DescriptionOf and OptionsFor below, which is
		// why no field-info (i) icons rendered before this change.
		ifPath := ifSchemaPath
		bPath := "/infix-interfaces:bridge"
		lPath := "/infix-interfaces:lag"
		ip4 := "/ietf-ip:ipv4"
		ip6 := "/ietf-ip:ipv6"
		data.Desc = map[string]string{
			"name":            descOr(mgr, ifPath+"/name", "The unique name for this interface. Pick one not already in use."),
			"description":     schema.DescriptionOf(mgr, ifPath+"/description"),
			"type":            schema.DescriptionOf(mgr, ifPath+"/type"),
			"enabled":         schema.DescriptionOf(mgr, ifPath+"/enabled"),
			"mac":             descOr(mgr, ifPath+"/infix-interfaces:custom-phys-address/static", "Override the interface's default physical (MAC) address with a static unicast value."),
			"bridge-type":     descOr(mgr, ifPath+bPath+"/vlans", "Presence of bridge/vlans switches the bridge into IEEE 802.1Q VLAN-filtering mode. Pick this if downstream ports need PVID and tagged/untagged membership."),
			"stp":             schema.DescriptionOf(mgr, ifPath+bPath+"/stp"),
			"stp-force":       schema.DescriptionOf(mgr, ifPath+bPath+"/stp/force-protocol"),
			"stp-hello":       schema.DescriptionOf(mgr, ifPath+bPath+"/stp/hello-time"),
			"stp-fwd-delay":   schema.DescriptionOf(mgr, ifPath+bPath+"/stp/forward-delay"),
			"stp-max-age":     schema.DescriptionOf(mgr, ifPath+bPath+"/stp/max-age"),
			"stp-hold-count":  schema.DescriptionOf(mgr, ifPath+bPath+"/stp/transmit-hold-count"),
			"stp-max-hops":    schema.DescriptionOf(mgr, ifPath+bPath+"/stp/max-hops"),
			"lag-mode":        descOr(mgr, ifPath+lPath+"/mode", "Aggregation mode: static (balanced XOR) or lacp (IEEE 802.3ad)."),
			"lag-hash":        schema.DescriptionOf(mgr, ifPath+lPath+"/hash"),
			"lacp-mode":       schema.DescriptionOf(mgr, ifPath+lPath+"/lacp/mode"),
			"lacp-rate":       schema.DescriptionOf(mgr, ifPath+lPath+"/lacp/rate"),
			"lacp-sysprio":    schema.DescriptionOf(mgr, ifPath+lPath+"/lacp/system-priority"),
			"vlan-id":         descOr(mgr, ifPath+"/infix-interfaces:vlan/id", "VLAN tag (1–4094) carried on the parent interface."),
			"vlan-lower":      descOr(mgr, ifPath+"/infix-interfaces:vlan/lower-layer-if", "Parent (lower-layer) interface on which the VLAN sub-interface sits."),
			"wwan-modem":      schema.DescriptionOf(mgr, wwanSchemaPath+"/modem"),
			"wwan-sim":        schema.DescriptionOf(mgr, wwanSchemaPath+"/sim"),
			"wwan-apn":        schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/apn"),
			"wwan-ip-type":    schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/ip-type"),
			"wwan-roaming":    schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/roaming"),
			"wwan-route-pref": schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/route-preference"),
			"wwan-auth":       schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/authentication"),
			"wwan-auth-type":  schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/authentication/type"),
			"wwan-auth-user":  schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/authentication/username"),
			"wwan-auth-pass":  schema.DescriptionOf(mgr, wwanSchemaPath+"/bearer/authentication/password"),
			"pppoe-lower":     schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:pppoe/lower-layer-if"),
			"ppp-username":    schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:ppp/username"),
			"ppp-secret":      schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:ppp/secret"),
			"ipv4-address":    schema.DescriptionOf(mgr, ifPath+ip4+"/address/ip"),
			"ipv4-prefix":     schema.DescriptionOf(mgr, ifPath+ip4+"/address/prefix-length"),
			"ipv4-dhcp":       schema.DescriptionOf(mgr, ifPath+ip4+"/infix-dhcp-client:dhcp"),
			"ipv4-autoconf":   schema.DescriptionOf(mgr, ifPath+ip4+"/infix-ip:autoconf"),
			"ipv4-forwarding": schema.DescriptionOf(mgr, ifPath+ip4+"/forwarding"),
			"ipv6-address":    schema.DescriptionOf(mgr, ifPath+ip6+"/address/ip"),
			"ipv6-prefix":     schema.DescriptionOf(mgr, ifPath+ip6+"/address/prefix-length"),
			"ipv6-slaac":      schema.DescriptionOf(mgr, ifPath+ip6+"/autoconf"),
			"ipv6-dhcp":       schema.DescriptionOf(mgr, ifPath+ip6+"/infix-dhcpv6-client:dhcp"),
			"ipv6-forwarding": schema.DescriptionOf(mgr, ifPath+ip6+"/forwarding"),

			// Add Interface wizard — augment paths still don't resolve
			// through goyang (same gap as LAG mode), so each entry is
			// wrapped in descOr() with a fallback string taken straight
			// from the YANG description text. Drop the fallback once
			// the schema layer learns to traverse augments.
			"bridge-port-bridge": descOr(mgr, ifPath+"/infix-interfaces:bridge-port/bridge", "Interfaces enslaved to this bridge. Each becomes a member port carrying L2 traffic for the bridge."),
			"veth-peer":          descOr(mgr, ifPath+"/infix-interfaces:veth/peer", "Peer veth interface to which this interface is connected (the other end of the pair)."),
			"gre-local":          descOr(mgr, ifPath+"/infix-interfaces:gre/local", "Local address used as the tunnel source. Must be the same family (IPv4 or IPv6) as the remote."),
			"gre-remote":         descOr(mgr, ifPath+"/infix-interfaces:gre/remote", "Remote peer address for the tunnel. Must be the same family (IPv4 or IPv6) as the local."),
			"gre-pmtu":           descOr(mgr, ifPath+"/infix-interfaces:gre/pmtu-discovery", "Enable Path MTU Discovery (default). Disable on links with broken ICMP filtering — at the cost of suboptimal performance."),
			"vxlan-local":        descOr(mgr, ifPath+"/infix-interfaces:vxlan/local", "Local address used as the tunnel source. Must be the same family (IPv4 or IPv6) as the remote."),
			"vxlan-remote":       descOr(mgr, ifPath+"/infix-interfaces:vxlan/remote", "Remote unicast or multicast address for the VXLAN overlay."),
			"vxlan-vni":          descOr(mgr, ifPath+"/infix-interfaces:vxlan/vni", "VXLAN Network Identifier (0–16777215). Pick a unique VNI per overlay segment."),
			"vxlan-port":         descOr(mgr, ifPath+"/infix-interfaces:vxlan/remote-port", "Destination UDP port. IANA-assigned VXLAN port is 4789 (default)."),
			"wifi-country":       schema.DescriptionOf(mgr, hwWiFiCountryPath),
			"wg-key":             descOr(mgr, ifPath+"/infix-interfaces:wireguard/private-key", "Reference to the WireGuard private key (X25519/Curve25519) stored in the keystore."),
			"wg-port":            descOr(mgr, ifPath+"/infix-interfaces:wireguard/listen-port", "Local UDP port to listen on for incoming WireGuard traffic (default 51820)."),
			"wg-bag":             schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:wireguard/peers/public-key-bag"),
			"wg-endpoint":        schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:wireguard/peers/endpoint"),
			"wg-endpoint-port":   schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:wireguard/peers/endpoint-port"),
			"wg-allowed-ips":     schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:wireguard/peers/allowed-ips"),
			"wg-keepalive":       schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:wireguard/peers/persistent-keepalive"),
			"wg-psk":             schema.DescriptionOf(mgr, ifPath+"/infix-interfaces:wireguard/peers/preshared-key"),
			"wifi-radio":         descOr(mgr, ifPath+"/infix-interfaces:wifi/radio", "Parent WiFi radio (hardware component, class=wifi). Configure the radio's band, channel, and country code in Configure › Hardware first."),
			"wifi-mode":          "Station (client) connects to an existing AP. Access Point creates a network that clients join. Mesh Point forms an 802.11s peer-to-peer link with other mesh points. One Station or Mesh Point per radio; multiple APs per radio supported. AP and Mesh Point cannot share a radio.",
			"wifi-mesh-id":       descOr(mgr, ifPath+"/infix-interfaces:wifi/mesh-point/mesh-id", "Mesh network identifier (1–32 characters). All mesh points that should form one mesh must use the same mesh ID."),
			"wifi-forwarding":    descOr(mgr, ifPath+"/infix-interfaces:wifi/mesh-point/forwarding", "Layer-2 mesh forwarding. Leave on to let this node relay traffic for other mesh points and to bridge the mesh interface into a LAN (mesh portal). Off means only locally destined traffic is received."),
			"wifi-mesh-secret":   descOr(mgr, ifPath+"/infix-interfaces:wifi/mesh-point/security/secret", "Pre-shared key reference for the WPA3-SAE mesh. All mesh points in the same mesh must share the same key."),
			"wifi-dot11k":        descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/dot11k", "802.11k Radio Resource Management: neighbor and beacon reports let clients discover nearby APs before roaming."),
			"wifi-dot11r":        descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/dot11r", "802.11r Fast BSS Transition: pre-authentication cuts handoff time to under 50 ms. Requires WPA2/WPA3 security, plus identical SSID, passphrase, key holder secret and mobility domain on all APs in the group."),
			"wifi-dot11r-key":    descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/dot11r/key-holder-secret", "Keystore key the access points of the mobility domain hand each other a roaming client's keys with, the same on every device. Without it the WiFi password is used, which lets anyone who knows the password read the other clients' keys."),
			"wifi-dot11r-md":     descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/dot11r/mobility-domain", "802.11r mobility domain: four hex digits shared by every AP clients roam between, or 'hash' to derive it from the SSID (OpenWrt-compatible)."),
			"wifi-dot11r-nas":    descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/dot11r/nas-identifier", "NAS-Identifier for 802.11r key lookup, unique per AP. 'auto' derives <interface>-<hostname>.<mobility-domain>."),
			"wifi-dot11v":        descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/dot11v", "802.11v BSS Transition Management: lets the AP suggest a better AP to clients (network-assisted roaming)."),
			"wifi-band-steering": descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/dot11v/band-steering", "Multi-Band Operation (MBO) band steering nudges dual-band clients toward 5/6 GHz. Only matters when the same SSID is offered on more than one band."),
			"wifi-okc":           descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/roaming/okc", "Opportunistic Key Caching speeds up re-authentication for roaming clients without 802.11r. Safe to leave on; only used when both AP and client support it."),
			"wifi-ssid":          descOr(mgr, ifPath+"/infix-interfaces:wifi/station/ssid", "WiFi network name (1–32 characters). Case-sensitive; must match the target network for Station mode."),
			"wifi-sec-mode":      descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/security/mode", "Security mode. Open is unencrypted (insecure). For AP: wpa2-wpa3-personal is recommended for compatibility + security."),
			"wifi-secret":        descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/security/secret", "Pre-shared key reference — a symmetric key in the keystore. 8–63 characters per the WPA spec."),
			"wifi-hidden":        descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/hidden", "Hide the SSID from broadcast beacons. Minimal security benefit and may cause compatibility issues with some clients."),
			"wifi-isolation":     descOr(mgr, ifPath+"/infix-interfaces:wifi/access-point/client-isolation", ""),
			"eth-autoneg":        descOr(mgr, autonegEnablePath, "Enable IEEE 802.3 auto-negotiation.  When off, the link must come up via parallel detection or the forced PMD picked below."),
			"eth-advertised":     descOr(mgr, ifPath+"/ieee802-ethernet-interface:ethernet/auto-negotiation/infix-ethernet-interface:advertised-pmd-types", "Restrict auto-negotiation to advertise only these PMD types.  Leave empty to advertise every mode the PHY supports."),
			"eth-duplex":         descOr(mgr, ifPath+"/ieee802-ethernet-interface:ethernet/duplex", "Force half- or full-duplex.  Leave on Auto to let auto-negotiation pick.  Modern PMDs are full-duplex only."),
			"eth-mdix":           descOr(mgr, ifPath+"/ieee802-ethernet-interface:ethernet/infix-ethernet-interface:mdi-x", "Force the copper MDI/MDI-X crossover pinout.  Leave on Auto-MDIX (default) for any link that negotiates.  Force MDI/MDI-X only when negotiation is disabled and the two ends must use opposite values."),
			"bp-bridge":          descOr(mgr, ifPath+"/infix-interfaces:bridge-port/bridge", "Bridge that this port joins as a member, carrying L2 traffic on its behalf."),
			"bp-pvid":            descOr(mgr, ifPath+"/infix-interfaces:bridge-port/pvid", "Port VLAN ID — VLAN assigned to untagged frames arriving on this port. Only meaningful when the parent bridge is in IEEE 802.1Q VLAN-filtering mode."),
			"bp-flood":           descOr(mgr, ifPath+"/infix-interfaces:bridge-port/flood", "Per-traffic-class control of how unknown destinations are flooded out this port. Unticking suppresses flooding of that traffic class."),
			"bp-mc-router":       descOr(mgr, ifPath+"/infix-interfaces:bridge-port/multicast/router", "Multicast router behaviour on this port. Auto (default) lets IGMP/MLD snooping decide; permanent forces the port to always receive multicast; off blocks it."),
			"bp-mc-fast-leave":   descOr(mgr, ifPath+"/infix-interfaces:bridge-port/multicast/fast-leave", "Drop the port from a multicast group immediately on IGMP/MLD leave instead of waiting for the next query. Suitable when each port has at most one receiver."),
			"lp-lag":             descOr(mgr, ifPath+"/infix-interfaces:lag-port/lag", "LAG that this port joins as a slave. The LAG itself is configured on its own row."),
			"mc-snoop":           descOr(mgr, ifPath+bPath+"/multicast/snooping", "Enable IGMP/MLD snooping on the bridge so multicast is forwarded only to ports with active receivers."),
			"mc-querier":         descOr(mgr, ifPath+bPath+"/multicast/querier", "Querier role: auto (only when no other querier is heard), on (always send queries), or off."),
			"mc-query-int":       descOr(mgr, ifPath+bPath+"/multicast/query-interval", "Interval (seconds) between IGMP/MLD general queries when this bridge is acting as querier."),
		}
		if data.Desc["ipv6-slaac"] == "" {
			data.Desc["ipv6-slaac"] = "SLAAC (Stateless Address Autoconfiguration, RFC 4862) " +
				"automatically assigns an IPv6 address using the network prefix " +
				"advertised by the local router — no DHCPv6 server required."
		}
		if data.Desc["ipv4-autoconf"] == "" {
			data.Desc["ipv4-autoconf"] = "Link-Local / Zeroconf (RFC 3927) automatically assigns " +
				"a 169.254.x.x address when no DHCP server is reachable, enabling " +
				"local network communication without any manual configuration."
		}
		data.STPProtoOptions = schema.OptionsFor(mgr, ifPath+bPath+"/stp/force-protocol")
		data.LagModeOptions = schema.OptionsFor(mgr, ifPath+lPath+"/mode")
		if len(data.LagModeOptions) == 0 {
			// FIXME: schema augment lookup for /ietf-interfaces:interfaces/
			// interface/infix-interfaces:lag/mode returns empty (augment
			// targets aren't being merged into the goyang Entry tree).
			// Fall back to the YANG-defined lag-mode enum so the Add
			// Interface wizard's LAG fieldset isn't unusable.
			data.LagModeOptions = []schema.IdentityOption{
				{Value: "static", Label: "static"},
				{Value: "lacp", Label: "lacp"},
			}
		}
		data.LagHashOptions = schema.OptionsFor(mgr, ifPath+lPath+"/hash")
		data.DHCPv4Options = schema.OptionsFor(mgr, ifPath+ip4+"/infix-dhcp-client:dhcp/option/id")
		data.DHCPv6Options = schema.OptionsFor(mgr, ifPath+ip6+"/infix-dhcpv6-client:dhcp/option/id")
		data.WizardTypes = buildIfaceTypeList(mgr)
		// WiFi-radio enums sourced from infix-hardware:wifi-radio. Used
		// by the inline "+ New radio" form in the WiFi fieldset and by
		// the WiFi interface row's mirrored radio editor.
		const radioSchemaPath = "/ietf-hardware:hardware/component/infix-hardware:wifi-radio"
		data.WizardBandOptions = schema.OptionsFor(mgr, radioSchemaPath+"/band")
		data.WifiCountryOptions = schema.OptionsFor(mgr, hwWiFiCountryPath)
		data.BandOptions = data.WizardBandOptions
		// Cross-module typedef enums (wifi-band) don't always resolve
		// through goyang's Entry tree, so the schema lookup can return
		// empty. Fall back so the radio editor shows pickable values.
		if len(data.BandOptions) == 0 {
			data.BandOptions = []schema.IdentityOption{
				{Value: "2.4GHz", Label: "2.4 GHz"},
				{Value: "5GHz", Label: "5 GHz"},
				{Value: "6GHz", Label: "6 GHz"},
			}
		}

		// Bridge-port multicast-router enum + IGMP querier mode +
		// WiFi security modes. Schema-driven with small fallbacks.
		data.MCRouterOptions = schema.OptionsFor(mgr, ifPath+"/infix-interfaces:bridge-port/multicast/router")
		if len(data.MCRouterOptions) == 0 {
			data.MCRouterOptions = []schema.IdentityOption{
				{Value: "auto", Label: "auto"},
				{Value: "off", Label: "off"},
				{Value: "permanent", Label: "permanent"},
			}
		}
		data.WiFiQuerierOptions = schema.OptionsFor(mgr, ifPath+bPath+"/multicast/querier")
		if len(data.WiFiQuerierOptions) == 0 {
			data.WiFiQuerierOptions = []schema.IdentityOption{
				{Value: "auto", Label: "auto"},
				{Value: "off", Label: "off"},
				{Value: "on", Label: "on"},
			}
		}
		data.WiFiSecOptionsAP = schema.OptionsFor(mgr, ifPath+"/infix-interfaces:wifi/access-point/security/mode")
		data.ModemIPTypes = schema.OptionsFor(mgr, wwanSchemaPath+"/bearer/ip-type")
		data.ModemAuthTypes = schema.OptionsFor(mgr, wwanSchemaPath+"/bearer/authentication/type")
		data.WiFiSecDefaultAP, _ = shownLeaf(mgr, ifPath+"/infix-interfaces:wifi/access-point/security/mode", "")
		data.WiFiSecDefaultSta, _ = shownLeaf(mgr, ifPath+"/infix-interfaces:wifi/station/security/mode", "")
		if len(data.WiFiSecOptionsAP) == 0 {
			data.WiFiSecOptionsAP = []schema.IdentityOption{
				{Value: "wpa2-wpa3-personal", Label: "wpa2-wpa3-personal"},
				{Value: "wpa3-personal", Label: "wpa3-personal"},
				{Value: "wpa2-personal", Label: "wpa2-personal"},
				{Value: "disabled", Label: "disabled (open)"},
			}
		}
		data.WiFiSecOptionsSta = schema.OptionsFor(mgr, ifPath+"/infix-interfaces:wifi/station/security/mode")
		if len(data.WiFiSecOptionsSta) == 0 {
			data.WiFiSecOptionsSta = []schema.IdentityOption{
				{Value: "auto", Label: "auto"},
				{Value: "disabled", Label: "disabled (open)"},
			}
		}
	}

	// Fetch the candidate (running) interface list, operational view,
	// keystore, and hardware (both candidate and operational) in
	// parallel — on yanger-backed targets each takes ~1s, so serial
	// fetches multiply the page latency. Keystore feeds the WG
	// private-key + WiFi PSK pickers; candidate hardware feeds the
	// configured WiFi radio picker; operational hardware feeds the
	// "available radios" list shown in the inline "+ New radio" form.
	ctx := context.WithoutCancel(r.Context())
	var (
		ifaces                                     []ifaceJSON
		operWrap                                   interfacesWrapper
		ks                                         keystoreWrapper
		hw                                         hardwareWrapper // operational
		hwCand                                     hardwareWrapper // candidate
		ifaceErr, operErr, ksErr, hwErr, hwCandErr error
		wg                                         sync.WaitGroup
	)
	wg.Add(5)
	go func() { defer wg.Done(); ifaces, ifaceErr = h.fetchAllInterfaces(ctx) }()
	var profiles []qosProfileJSON
	if data.Capabilities.Has("qos") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if profiles, err = fetchQoSProfiles(ctx, h.RC); err != nil {
				log.Printf("configure interfaces qos profiles: %v", err)
			}
		}()
	}
	go func() { defer wg.Done(); operErr = h.RC.Get(ctx, "/data/ietf-interfaces:interfaces", &operWrap) }()
	var bags truststoreBagsWrapper
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := h.RC.Get(ctx, truststoreBagsPath, &bags); err != nil && !restconf.IsNotFound(err) && !restconf.IsDataMissing(err) {
			log.Printf("configure interfaces: truststore fetch: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		// Candidate first, /data/ on 404 — so uncommitted keystore
		// edits show up in the wizard's pickers and Edit can pre-fill
		// values from keys the user has just added in candidate.
		ksErr = h.RC.Get(ctx, keystoreCandPath, &ks)
		if ksErr != nil && restconf.IsNotFound(ksErr) {
			ksErr = h.RC.Get(ctx, "/data/ietf-keystore:keystore", &ks)
		}
	}()
	go func() {
		defer wg.Done()
		hwErr = h.RC.Get(ctx, "/data/ietf-hardware:hardware", &hw)
	}()
	go func() {
		defer wg.Done()
		hwCandErr = h.RC.Get(ctx, candidatePath+"/ietf-hardware:hardware", &hwCand)
	}()
	wg.Wait()

	if ifaceErr != nil {
		log.Printf("configure interfaces: %v", ifaceErr)
		data.Error = "Could not read interface configuration"
	}
	if ksErr != nil && !restconf.IsNotFound(ksErr) {
		// Keystore unavailable just means the WG / WiFi pickers will
		// show an empty list — not a fatal page error.
		log.Printf("configure interfaces: keystore fetch: %v", ksErr)
	} else {
		for _, k := range ks.Keystore.AsymmetricKeys.AsymmetricKey {
			if isWGKey(k) {
				data.WizardAsymKeys = append(data.WizardAsymKeys, k.Name)
			}
		}
		for _, k := range ks.Keystore.SymmetricKeys.SymmetricKey {
			data.WizardSymKeys = append(data.WizardSymKeys, symKeyEntry{
				Name:  k.Name,
				Value: decodeSymmetricValue(k),
			})
		}
		sort.Strings(data.WizardAsymKeys)
		sort.SliceStable(data.WizardSymKeys, func(i, j int) bool {
			return data.WizardSymKeys[i].Name < data.WizardSymKeys[j].Name
		})
		data.PSKKeys = data.WizardSymKeys
	}
	if hwErr != nil && !restconf.IsNotFound(hwErr) {
		log.Printf("configure interfaces: hardware fetch: %v", hwErr)
	}
	if hwCandErr != nil && !restconf.IsNotFound(hwCandErr) {
		log.Printf("configure interfaces: candidate hardware fetch: %v", hwCandErr)
	}
	// Configured WiFi radios live in candidate (so the picker reflects
	// uncommitted edits the user is in the middle of). Available radios
	// = detected (operational class=wifi) - those already in candidate.
	for _, c := range hwCand.Hardware.Component {
		switch c.Class {
		case "infix-hardware:modem":
			data.ModemNames = append(data.ModemNames, c.Name)
		case "infix-hardware:sim":
			data.SIMNames = append(data.SIMNames, c.Name)
		}
	}
	data.WizardWifiRadios = buildWifiRadioOptions(hwCand.Hardware.Component, hwCand.wifiCountryCode())
	configuredRadioNames := make(map[string]bool, len(data.WizardWifiRadios))
	for _, r := range data.WizardWifiRadios {
		configuredRadioNames[r.Name] = true
	}
	for _, c := range hw.Hardware.Component {
		if shortClass(c.Class) != classWiFi {
			continue
		}
		data.HasWifiRadio = true
		if configuredRadioNames[c.Name] {
			continue
		}
		data.WizardAvailableRadios = append(data.WizardAvailableRadios, c.Name)
	}
	sort.Strings(data.WizardAvailableRadios)
	data.WizardRadioCaps = wifiRadioCaps(hw.Hardware.Component)
	data.WizardCountry = hwCand.wifiCountryCode()
	data.WizardCountryApplied = hw.wifiCountryCode()

	data.Interfaces = h.buildRows(ifaces, operWrap.Interfaces.Interface, profiles)
	for _, b := range bags.Truststore.PublicKeyBags.PublicKeyBag {
		data.WGBags = append(data.WGBags, b.Name)
	}
	sort.Strings(data.WGBags)
	pub := make(map[string]string)
	for _, k := range ks.Keystore.AsymmetricKeys.AsymmetricKey {
		pub[k.Name] = k.PublicKey
	}
	// Copy page-level descriptions + DHCP option enums onto each row so the
	// IPv4/IPv6 blocks render standalone (see cfgIfaceRow.Desc).
	for i := range data.Interfaces {
		if row := &data.Interfaces[i]; row.WireGuard != nil {
			row.WGPublicKey = pub[row.WireGuard.PrivateKey]
		}
		data.Interfaces[i].Desc = data.Desc
		data.Interfaces[i].DHCPv4Options = data.DHCPv4Options
		data.Interfaces[i].DHCPv6Options = data.DHCPv6Options
	}
	// Populate the mirrored radio editor for WiFi interface rows from
	// the already-fetched candidate hardware tree (no extra fetch).
	radios := indexWifiRadios(hwCand.Hardware.Component, hwCand.wifiCountryCode())
	for i := range data.Interfaces {
		row := &data.Interfaces[i]
		if !row.IsWifi || row.WiFi == nil || row.WiFi.Radio == "" {
			continue
		}
		if rh, ok := radios[row.WiFi.Radio]; ok {
			row.PortRadio = rh
		}
	}

	taken := make(map[string]bool, len(ifaces))
	for _, iface := range ifaces {
		slug := typeSlug(iface.Type)
		data.AllNames = append(data.AllNames, iface.Name)
		taken[iface.Name] = true
		switch slug {
		case "bridge":
			data.BridgeNames = append(data.BridgeNames, iface.Name)
		case "lag":
			data.LagNames = append(data.LagNames, iface.Name)
		}
	}
	sort.Strings(data.AllNames)
	data.WizardNames = buildWizardNames(taken)

	// Bridge port candidates for the Add Interface wizard: any interface
	// not currently enslaved to a bridge/lag and of a type that can be
	// a bridge port. Computed by reusing portCandidatesFor("", …) which
	// the bridge edit-form path already relies on (line 831).
	memberOf := make(map[string]membership, len(ifaces))
	for _, iface := range ifaces {
		if iface.BridgePort != nil && iface.BridgePort.Bridge != "" {
			memberOf[iface.Name] = membership{"bridge", iface.BridgePort.Bridge}
		} else if iface.LagPort != nil && iface.LagPort.LAG != "" {
			memberOf[iface.Name] = membership{"lag", iface.LagPort.LAG}
		}
	}
	data.FreePortCandidates = portCandidatesFor(mgr, "bridge", "", ifaces, memberOf)
	data.FreeLagCandidates = portCandidatesFor(mgr, "lag", "", ifaces, memberOf)

	// VLAN default name = <first-parent>.1; AllNames is sorted above.
	if len(data.AllNames) > 0 {
		data.VlanDefaultName = data.AllNames[0] + ".1"
	}

	if operErr != nil {
		log.Printf("configure interfaces: operational fetch: %v", operErr)
	} else {
		data.UnconfiguredPhysical = unconfiguredPhysical(ifaces, operWrap.Interfaces.Interface)
	}

	tmplName := "configure-interfaces.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// CreateInterface creates a new interface of the chosen type.
// POST /configure/interfaces
func (h *ConfigureInterfacesHandler) CreateInterface(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	ifType := r.FormValue("type")
	if name == "" || ifType == "" {
		renderSaveError(w, fmt.Errorf("name and type are required"))
		return
	}

	iface := map[string]any{
		"name":    name,
		"type":    ifType,
		"enabled": true,
	}

	if typeSlug(ifType) == "loopback" {
		renderSaveError(w, fmt.Errorf("a loopback interface cannot be added, use a dummy interface instead"))
		return
	}

	var exists json.RawMessage
	if err := h.RC.Get(r.Context(), ifacePath(name), &exists); err == nil && len(exists) > 0 {
		renderSaveError(w, fmt.Errorf("name: an interface named %s already exists", name))
		return
	}

	switch typeSlug(ifType) {
	case "bridge":
		bridge := map[string]any{}
		if r.FormValue("bridge-type") == "ieee8021q" {
			// Presence of `vlans` container switches the bridge into
			// IEEE 802.1Q VLAN-filtering mode; empty container is fine
			// since list `vlan` has no min-elements. User adds VLANs
			// through the bridge's fold-out form after Create.
			bridge["vlans"] = map[string]any{}
		}
		iface["infix-interfaces:bridge"] = bridge

		// Bridge ports: pre-assign existing free interfaces to this
		// new bridge in the same write. PATCH on the parent collection
		// merges the bridge-port augmentation into each port's
		// existing entry without overwriting other config.
		if members := r.Form["members"]; len(members) > 0 {
			ifs := []map[string]any{iface}
			for _, port := range members {
				ifs = append(ifs, map[string]any{
					"name": port,
					"infix-interfaces:bridge-port": map[string]any{
						"bridge": name,
					},
				})
			}
			body := map[string]any{
				"ietf-interfaces:interfaces": map[string]any{"interface": ifs},
			}
			if err := h.RC.Patch(r.Context(), ifaceCandPath, body); err != nil {
				log.Printf("configure interfaces create bridge %s with ports: %v", name, err)
				renderSaveError(w, err)
				return
			}
			renderSavedRedirect(w, fmt.Sprintf("%s created with %d port(s)", name, len(members)), "/configure/interfaces")
			return
		}
	case "lag":
		mode := strings.TrimSpace(r.FormValue("mode"))
		if mode == "" {
			mode = "static"
		}
		iface["infix-interfaces:lag"] = map[string]any{"mode": mode}

		// LAG ports: enslave selected interfaces to this new LAG in one
		// PATCH on the parent collection — same atomic-create pattern
		// as bridge ports above.
		if members := r.Form["members"]; len(members) > 0 {
			ifs := []map[string]any{iface}
			for _, port := range members {
				ifs = append(ifs, map[string]any{
					"name": port,
					"infix-interfaces:lag-port": map[string]any{
						"lag": name,
					},
				})
			}
			body := map[string]any{
				"ietf-interfaces:interfaces": map[string]any{"interface": ifs},
			}
			if err := h.RC.Patch(r.Context(), ifaceCandPath, body); err != nil {
				log.Printf("configure interfaces create lag %s with ports: %v", name, err)
				renderSaveError(w, err)
				return
			}
			renderSavedRedirect(w, fmt.Sprintf("%s created with %d port(s)", name, len(members)), "/configure/interfaces")
			return
		}
	case "vlan":
		vid, err := strconv.Atoi(r.FormValue("vid"))
		if err != nil || vid < 1 || vid > 4094 {
			renderSaveError(w, fmt.Errorf("VID must be 1–4094"))
			return
		}
		lowerIf := strings.TrimSpace(r.FormValue("lower-layer-if"))
		if lowerIf == "" {
			renderSaveError(w, fmt.Errorf("lower-layer interface is required for VLAN"))
			return
		}
		iface["infix-interfaces:vlan"] = map[string]any{
			"id":             vid,
			"lower-layer-if": lowerIf,
		}
	case "modem":
		wwan, bearer, err := wwanFromForm(r)
		if err != nil {
			renderSaveError(w, err)
			return
		}
		if len(bearer) > 0 {
			wwan["bearer"] = bearer
		}
		if len(wwan) > 0 {
			iface["infix-interfaces:wwan"] = wwan
		}
	case "pppoe":
		lowerIf, user, secret := r.FormValue("lower-layer-if"), strings.TrimSpace(r.FormValue("username")), r.FormValue("secret")
		if lowerIf == "" || user == "" || secret == "" {
			renderSaveError(w, fmt.Errorf("a PPPoE interface needs a lower interface, a username and a secret"))
			return
		}
		iface["infix-interfaces:pppoe"] = map[string]any{"lower-layer-if": lowerIf}
		iface["infix-interfaces:ppp"] = map[string]any{"username": user, "secret": secret}
	case "veth":
		peer := strings.TrimSpace(r.FormValue("peer"))
		if peer == "" {
			renderSaveError(w, fmt.Errorf("peer name is required for veth"))
			return
		}
		if peer == name {
			renderSaveError(w, fmt.Errorf("peer name must differ from interface name"))
			return
		}
		iface["infix-interfaces:veth"] = map[string]any{"peer": peer}
		peerIface := map[string]any{
			"name":                  peer,
			"type":                  ifType,
			"enabled":               true,
			"infix-interfaces:veth": map[string]any{"peer": name},
		}
		// One PATCH on the parent collection inserts both ends atomically.
		// The veth/peer `must` constraint only fires at commit, so the
		// half-pair window from two sequential PUTs is avoided.
		body := map[string]any{
			"ietf-interfaces:interfaces": map[string]any{
				"interface": []map[string]any{iface, peerIface},
			},
		}
		if err := h.RC.Patch(r.Context(), ifaceCandPath, body); err != nil {
			log.Printf("configure interfaces create veth pair %s/%s: %v", name, peer, err)
			renderSaveError(w, err)
			return
		}
		renderSavedRedirect(w, fmt.Sprintf("veth pair %s/%s created", name, peer), "/configure/interfaces")
		return
	case "gre", "gretap":
		local := strings.TrimSpace(r.FormValue("local"))
		remote := strings.TrimSpace(r.FormValue("remote"))
		if local == "" || remote == "" {
			renderSaveError(w, fmt.Errorf("local and remote IP addresses are required"))
			return
		}
		// Both gre and gretap augment under the same `infix-interfaces:gre`
		// container — the YANG `when` clause discriminates on if:type.
		gre := map[string]any{"local": local, "remote": remote}
		if r.FormValue("pmtu-discovery") == "false" {
			gre["pmtu-discovery"] = false
		}
		iface["infix-interfaces:gre"] = gre
	case "vxlan":
		local := strings.TrimSpace(r.FormValue("local"))
		remote := strings.TrimSpace(r.FormValue("remote"))
		vniStr := strings.TrimSpace(r.FormValue("vni"))
		if local == "" || remote == "" || vniStr == "" {
			renderSaveError(w, fmt.Errorf("local, remote and VNI are required"))
			return
		}
		vni, err := strconv.Atoi(vniStr)
		if err != nil || vni < 0 || vni > 16777215 {
			renderSaveError(w, fmt.Errorf("VNI must be 0–16777215"))
			return
		}
		vxlan := map[string]any{"local": local, "remote": remote, "vni": vni}
		if portStr := strings.TrimSpace(r.FormValue("remote-port")); portStr != "" {
			port, err := strconv.Atoi(portStr)
			if err != nil || port < 0 || port > 65535 {
				renderSaveError(w, fmt.Errorf("UDP port must be 0–65535"))
				return
			}
			vxlan["remote-port"] = port
		}
		iface["infix-interfaces:vxlan"] = vxlan
	case "wireguard":
		keyName := strings.TrimSpace(r.FormValue("private-key"))
		if keyName == "" {
			renderSaveError(w, fmt.Errorf("a keystore private-key reference is required"))
			return
		}
		wg := map[string]any{"private-key": keyName}
		if portStr := strings.TrimSpace(r.FormValue("listen-port")); portStr != "" {
			port, err := strconv.Atoi(portStr)
			if err != nil || port < 0 || port > 65535 {
				renderSaveError(w, fmt.Errorf("listen port must be 0–65535"))
				return
			}
			wg["listen-port"] = port
		}
		iface["infix-interfaces:wireguard"] = wg
	case "wifi":
		radio := strings.TrimSpace(r.FormValue("radio"))
		if radio == "" {
			renderSaveError(w, fmt.Errorf("a WiFi radio reference is required"))
			return
		}
		mode := r.FormValue("wifi-mode")
		ssid := strings.TrimSpace(r.FormValue("ssid"))
		if ssid == "" && mode != "mesh-point" {
			renderSaveError(w, fmt.Errorf("SSID is required"))
			return
		}
		secMode := r.FormValue("security-mode")
		secret := strings.TrimSpace(r.FormValue("secret"))
		wifi := map[string]any{"radio": radio}
		switch mode {
		case "access-point":
			ap := map[string]any{"ssid": ssid}
			if r.FormValue("hidden") == "true" {
				ap["hidden"] = true
			}
			if secMode == "" {
				secMode = "wpa2-wpa3-personal"
			}
			security := map[string]any{"mode": secMode}
			if secMode != "open" {
				if secret == "" {
					renderSaveError(w, fmt.Errorf("PSK is required for security mode %q", secMode))
					return
				}
				security["secret"] = secret
			}
			ap["security"] = security
			wifi["access-point"] = ap
		case "station":
			sta := map[string]any{"ssid": ssid}
			if secMode == "" {
				secMode = "auto"
			}
			security := map[string]any{"mode": secMode}
			if secMode != "disabled" {
				if secret == "" {
					renderSaveError(w, fmt.Errorf("PSK is required for security mode %q", secMode))
					return
				}
				security["secret"] = secret
			}
			sta["security"] = security
			wifi["station"] = sta
		case "mesh-point":
			mp, err := wifiMeshPointFromForm(r)
			if err != nil {
				renderSaveError(w, err)
				return
			}
			wifi["mesh-point"] = mp
		default:
			renderSaveError(w, fmt.Errorf("WiFi mode must be 'station', 'access-point' or 'mesh-point'"))
			return
		}
		iface["infix-interfaces:wifi"] = wifi
	}

	body := map[string]any{"ietf-interfaces:interface": []map[string]any{iface}}
	if err := h.RC.Put(r.Context(), ifacePath(name), body); err != nil {
		log.Printf("configure interfaces create %s: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, fmt.Sprintf("%s created", name), "/configure/interfaces")
}

// ─── Add Interface wizard — inline keystore key creation ────────────────────

// keystoreCandPath is the candidate-datastore base for keystore writes.
const keystoreCandPath = candidatePath + "/ietf-keystore:keystore"

// WizardCreateSymKey creates a passphrase-format symmetric key in the
// candidate keystore and returns the refreshed WiFi PSK picker as an
// HTML fragment so HTMX can swap it in place. Used by the inline "+ New"
// affordance in the Add Interface modal's WiFi fieldset.
// POST /configure/interfaces/wizard/sym-key
func (h *ConfigureInterfacesHandler) WizardCreateSymKey(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("key-name"))
	value := r.FormValue("key-value")
	if name == "" {
		renderSaveError(w, fmt.Errorf("key name is required"))
		return
	}
	if value == "" {
		renderSaveError(w, fmt.Errorf("passphrase is required"))
		return
	}
	body := map[string]any{
		"ietf-keystore:symmetric-key": []map[string]any{{
			"name":                    name,
			"key-format":              "infix-crypto-types:passphrase-key-format",
			"cleartext-symmetric-key": base64.StdEncoding.EncodeToString([]byte(value)),
		}},
	}
	path := keystoreCandPath + "/symmetric-keys/symmetric-key=" + restconf.EscapeKey(name)
	if err := h.RC.Put(r.Context(), path, body); err != nil {
		log.Printf("wizard create sym key %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	h.renderPSKPicker(w, r, name)
}

// WizardCreateAsymKey stores a WireGuard private key pasted by the user
// and returns the refreshed private-key picker.
// POST /configure/interfaces/wizard/asym-key
func (h *ConfigureInterfacesHandler) WizardCreateAsymKey(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("key-name"))
	value := strings.TrimSpace(r.FormValue("key-value"))
	if name == "" {
		renderSaveError(w, fmt.Errorf("key name is required"))
		return
	}
	if value == "" {
		renderSaveError(w, fmt.Errorf("private key is required"))
		return
	}
	priv, err := parseWGPrivateKey(value)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	if err := h.putWGKey(r.Context(), name, priv); err != nil {
		log.Printf("wizard create wg key %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	h.renderWGKeyPicker(w, r, name)
}

// WizardGenerateWGKey generates a fresh X25519 key pair, stores it in
// the candidate keystore and returns the refreshed private-key picker.
// POST /configure/interfaces/wizard/wg-genkey
func (h *ConfigureInterfacesHandler) WizardGenerateWGKey(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("key-name"))
	if name == "" {
		renderSaveError(w, fmt.Errorf("key name is required"))
		return
	}
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		log.Printf("wizard wg-genkey: %v", err)
		renderSaveError(w, fmt.Errorf("generate X25519 key: %v", err))
		return
	}
	if err := h.putWGKey(r.Context(), name, priv); err != nil {
		log.Printf("wizard wg-genkey put %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	h.renderWGKeyPicker(w, r, name)
}

const (
	x25519PrivateKeyFormat = "infix-crypto-types:x25519-private-key-format"
	x25519PublicKeyFormat  = "infix-crypto-types:x25519-public-key-format"
)

// parseWGPrivateKey accepts the base64 string `wg genkey` prints, or a
// PEM-encoded PKCS#8 X25519 private key.
func parseWGPrivateKey(value string) (*ecdh.PrivateKey, error) {
	if block, _ := pem.Decode([]byte(value)); block != nil {
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("invalid private key PEM: %v", err)
		}
		priv, ok := key.(*ecdh.PrivateKey)
		if !ok || priv.Curve() != ecdh.X25519() {
			return nil, fmt.Errorf("WireGuard needs an X25519 private key")
		}
		return priv, nil
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("private key must be the base64 output of wg genkey or a PEM X25519 key")
	}
	priv, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid X25519 private key: %v", err)
	}
	return priv, nil
}

// putWGKey writes an X25519 key pair to the candidate keystore in the
// raw 32-byte form WireGuard and the keystore model use.
func (h *ConfigureInterfacesHandler) putWGKey(ctx context.Context, name string, priv *ecdh.PrivateKey) error {
	keyBody := map[string]any{
		"name":                  name,
		"private-key-format":    x25519PrivateKeyFormat,
		"cleartext-private-key": base64.StdEncoding.EncodeToString(priv.Bytes()),
		"public-key-format":     x25519PublicKeyFormat,
		"public-key":            base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
	}
	body := map[string]any{"ietf-keystore:asymmetric-key": []map[string]any{keyBody}}
	path := keystoreCandPath + "/asymmetric-keys/asymmetric-key=" + restconf.EscapeKey(name)
	return h.RC.Put(ctx, path, body)
}

// isWGKey reports whether a keystore entry can back a WireGuard interface.
func isWGKey(k asymmetricKeyJSON) bool {
	return k.PrivateKeyFormat == x25519PrivateKeyFormat
}

func (h *ConfigureInterfacesHandler) renderPSKPicker(w http.ResponseWriter, r *http.Request, selected string) {
	ks := h.fetchKeystore(r.Context())
	var entries []symKeyEntry
	for _, k := range ks.Keystore.SymmetricKeys.SymmetricKey {
		entries = append(entries, symKeyEntry{Name: k.Name, Value: decodeSymmetricValue(k)})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	if !containsSymKey(entries, selected) {
		// Keystore fetch failed or candidate hasn't flushed yet — make
		// the new key visible anyway so the picker remains usable.
		entries = append([]symKeyEntry{{Name: selected}}, entries...)
	}
	w.Header().Set("HX-Trigger", `{"wifiPskCreated":true}`)
	if err := h.Template.ExecuteTemplate(w, "wizard-psk-picker.html", map[string]any{
		"Keys":     entries,
		"Selected": selected,
		"ID":       r.FormValue("picker-id"),
	}); err != nil {
		log.Printf("psk picker fragment: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func (h *ConfigureInterfacesHandler) renderWGKeyPicker(w http.ResponseWriter, r *http.Request, selected string) {
	ks := h.fetchKeystore(r.Context())
	var names []string
	for _, k := range ks.Keystore.AsymmetricKeys.AsymmetricKey {
		if isWGKey(k) {
			names = append(names, k.Name)
		}
	}
	sort.Strings(names)
	if !containsString(names, selected) {
		names = append([]string{selected}, names...)
	}
	w.Header().Set("HX-Trigger", `{"wgKeyCreated":true}`)
	if err := h.Template.ExecuteTemplate(w, "wizard-wgkey-picker.html", map[string]any{
		"Keys":     names,
		"Selected": selected,
	}); err != nil {
		log.Printf("wg picker fragment: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// fetchKeystore tries the candidate datastore first (so post-PUT refreshes
// see the just-created key) and falls back to /data/ on 404.
func (h *ConfigureInterfacesHandler) fetchKeystore(ctx context.Context) keystoreWrapper {
	var ks keystoreWrapper
	if err := h.RC.Get(ctx, keystoreCandPath, &ks); err != nil {
		if restconf.IsNotFound(err) {
			if fallErr := h.RC.Get(ctx, "/data/ietf-keystore:keystore", &ks); fallErr != nil {
				log.Printf("wizard keystore refresh fallback: %v", fallErr)
			}
		} else {
			log.Printf("wizard keystore refresh: %v", err)
		}
	}
	return ks
}

func containsSymKey(entries []symKeyEntry, want string) bool {
	for _, e := range entries {
		if e.Name == want {
			return true
		}
	}
	return false
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// WizardCreateRadio adds (or replaces) a WiFi radio hardware component
// in the candidate ietf-hardware and returns the refreshed Radio picker
// for the wizard's WiFi fieldset. Mirrors the "+ New" pattern of the
// keystore-creation handlers.
// POST /configure/interfaces/wizard/radio
func (h *ConfigureInterfacesHandler) WizardCreateRadio(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("radio-name"))
	band := strings.TrimSpace(r.FormValue("band"))
	channel := strings.TrimSpace(r.FormValue("channel"))
	if name == "" {
		renderSaveError(w, fmt.Errorf("radio name is required"))
		return
	}
	radio := map[string]any{}
	if band != "" {
		radio["band"] = band
	}
	if channel == "" {
		channel = "auto"
	}
	if channel == "auto" {
		radio["channel"] = "auto"
	} else {
		n, err := strconv.Atoi(channel)
		if err != nil {
			renderSaveError(w, fmt.Errorf("channel must be 'auto' or a number"))
			return
		}
		radio["channel"] = n
	}
	comp := map[string]any{
		"name":                      name,
		"class":                     "infix-hardware:wifi",
		"infix-hardware:wifi-radio": radio,
	}
	body := map[string]any{"ietf-hardware:component": []map[string]any{comp}}
	p := restconf.NewYangPatch(candidatePath).Merge(hwComponentTarget(name), body)
	removeUnset(p, hwComponentTarget(name)+"/infix-hardware:wifi-radio", radio, "band")
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("wizard create radio %q: %v", name, err)
		renderSaveError(w, err)
		return
	}
	h.renderRadioPicker(w, r, name)
}

func (h *ConfigureInterfacesHandler) renderRadioPicker(w http.ResponseWriter, r *http.Request, selected string) {
	var hwCand hardwareWrapper
	if err := h.RC.Get(r.Context(), candidatePath+"/ietf-hardware:hardware", &hwCand); err != nil {
		log.Printf("wizard radio refresh: %v", err)
	}
	radios := buildWifiRadioOptions(hwCand.Hardware.Component, hwCand.wifiCountryCode())
	if !containsRadioName(radios, selected) {
		// Race / fetch failure — surface the new radio anyway.
		radios = append([]wifiRadioOption{{Name: selected, Label: selected}}, radios...)
	}
	w.Header().Set("HX-Trigger", `{"wifiRadioCreated":true}`)
	data := map[string]any{
		"Radios":   radios,
		"Selected": selected,
		"ID":       r.FormValue("picker-id"),
	}
	if err := h.Template.ExecuteTemplate(w, "wizard-radio-picker.html", data); err != nil {
		log.Printf("radio picker fragment: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func containsRadioName(rs []wifiRadioOption, want string) bool {
	for _, r := range rs {
		if r.Name == want {
			return true
		}
	}
	return false
}

// DeleteInterface removes an interface from running config. For virtual
// interfaces (bridge, lag, vlan, dummy, …) confd unbinds and tears down the
// netdev; for physical interfaces it just sets them administratively DOWN.
// The system loopback is rejected at this layer — the UI hides its delete
// button too, but a direct DELETE shouldn't slip through.
// DELETE /configure/interfaces/{name}
func (h *ConfigureInterfacesHandler) DeleteInterface(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "lo" {
		renderSaveError(w, fmt.Errorf("the system loopback cannot be deleted"))
		return
	}
	// Clear other interfaces' references to this one first: detach enslaved
	// bridge/LAG members, and refuse outright if a VLAN is stacked on top.
	// Otherwise the dangling leafref fails the next Apply with an opaque
	// "Invalid input data" and no hint which node broke.
	if err := h.resolveDependents(r.Context(), name); err != nil {
		log.Printf("configure interfaces %s resolve dependents: %v", name, err)
		renderSaveError(w, err)
		return
	}
	if err := h.RC.Delete(r.Context(), ifacePath(name)); err != nil && !restconf.IsNotFound(err) {
		log.Printf("configure interfaces %s delete: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, name+" deleted", "/configure/interfaces")
}

// resolveDependents drops every reference to the interface before it is
// deleted, so the candidate never holds a dangling leafref, which only
// shows up on apply as "Invalid input data" with no hint which node broke.
// Members of a bridge or LAG lose their membership, a veth takes its peer
// along, and a list entry built on the interface, such as a static FDB
// entry or an LLDP port, goes too.  An interface that cannot exist without
// it, such as a VLAN stacked on it, refuses the delete and is named, so the
// user removes it first.  Nothing is written on a refusal.
func (h *ConfigureInterfacesHandler) resolveDependents(ctx context.Context, master string) error {
	mgr := h.manager()
	if mgr == nil {
		return fmt.Errorf("the YANG schema is not loaded yet, try again in a moment")
	}
	raw, err := h.RC.GetDatastore(ctx, "candidate")
	if err != nil {
		return err
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return fmt.Errorf("decode candidate: %w", err)
	}

	w := &ifaceRefs{mgr: mgr, name: master}
	w.walk("", "", "", data)
	if deps := uniqueSorted(w.dependants); len(deps) > 0 {
		them := "it"
		if len(deps) > 1 {
			them = "them"
		}
		return fmt.Errorf("cannot delete %s: %s cannot exist without it, delete %s first",
			master, strings.Join(deps, ", "), them)
	}
	if p := w.patch(); p != nil {
		if err := h.RC.YangPatch(ctx, p); err != nil {
			return fmt.Errorf("remove references to %s: %w", master, err)
		}
	}
	return nil
}

// SaveGeneral saves description, enabled, and optional custom MAC for any
// interface. Empty MAC clears the override (DELETE on custom-phys-address);
// non-empty installs it as a static override.
// POST /configure/interfaces/{name}
func (h *ConfigureInterfacesHandler) SaveGeneral(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	enabled := r.FormValue("enabled") != "false"
	// A list element is merged as a single-element array, not a bare
	// object, which fails YANG validation (LY_EVALID).
	entry := map[string]any{"name": name, "enabled": enabled}
	desc := strings.TrimSpace(r.FormValue("description"))
	if desc != "" {
		entry["description"] = desc
	}
	body := map[string]any{"ietf-interfaces:interface": []map[string]any{entry}}
	p := restconf.NewYangPatch(candidatePath).Merge(ifaceTarget(name), body)
	if desc == "" {
		p.Remove(ifaceTarget(name) + "/description")
	}

	macTarget := ifaceTarget(name) + "/infix-interfaces:custom-phys-address"
	if mac := strings.TrimSpace(r.FormValue("mac")); mac != "" {
		p.Replace(macTarget, map[string]any{
			"infix-interfaces:custom-phys-address": map[string]any{"static": mac},
		})
	} else {
		p.Remove(macTarget)
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s general: %v", name, err)
		renderSaveError(w, err)
		return
	}

	renderSaved(w, "Staged")
}

// AddIPv4 adds an IPv4 address to an interface.
// POST /configure/interfaces/{name}/ipv4
func (h *ConfigureInterfacesHandler) AddIPv4(w http.ResponseWriter, r *http.Request) {
	h.addAddr(w, r, "ipv4", "IPv4", "iface-ipv4-block")
}

// DeleteIPv4 removes an IPv4 address from an interface.
// DELETE /configure/interfaces/{name}/ipv4/{ip}
func (h *ConfigureInterfacesHandler) DeleteIPv4(w http.ResponseWriter, r *http.Request) {
	h.deleteAddr(w, r, "ipv4", "IPv4", "iface-ipv4-block")
}

// AddIPv6 adds an IPv6 address to an interface.
// POST /configure/interfaces/{name}/ipv6
func (h *ConfigureInterfacesHandler) AddIPv6(w http.ResponseWriter, r *http.Request) {
	h.addAddr(w, r, "ipv6", "IPv6", "iface-ipv6-block")
}

// DeleteIPv6 removes an IPv6 address from an interface.
// DELETE /configure/interfaces/{name}/ipv6/{ip}
func (h *ConfigureInterfacesHandler) DeleteIPv6(w http.ResponseWriter, r *http.Request) {
	h.deleteAddr(w, r, "ipv6", "IPv6", "iface-ipv6-block")
}

// SaveBridgePort assigns or updates an interface's bridge membership.
// PUT-replaces the bridge-port augment, so the form must submit every
// field it wants preserved. Changing the `bridge` field from one name
// to another effectively moves the port — the PUT is atomic.
// POST /configure/interfaces/{name}/bridge-port
// SaveEthernet writes ethernet settings via a sequence of PATCH and DELETE
// ops rather than a single PUT.  A PUT that includes every leaf in the
// ethernet container silently drops the duplex leaf on rousette/confd
// (verified with curl); the per-leaf approach matches what manual PATCH
// curls land reliably.  Tri-state fields (duplex, mdi-x) DELETE on "Auto"
// so the candidate ends with an absent leaf, which is how the YANG model
// expresses the default.  data-missing on DELETE is swallowed for
// idempotency.
// POST /configure/interfaces/{name}/ethernet
func (h *ConfigureInterfacesHandler) SaveEthernet(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	base := ifaceTarget(name) + "/ieee802-ethernet-interface:ethernet"

	autoneg := r.FormValue("autoneg") == "on"
	var adv []string
	for _, v := range r.Form["advertised"] {
		if v != "" {
			adv = append(adv, v)
		}
	}

	var enable *bool
	if !formLeafDefault(h.manager(), autonegEnablePath, strconv.FormatBool(autoneg)) {
		enable = &autoneg
	}
	p := restconf.NewYangPatch(candidatePath)
	autonegEdit(p, base, enable, adv)

	// duplex: set if user picked full/half, remove on Auto
	if d := r.FormValue("duplex"); d != "" {
		p.Merge(base, map[string]any{
			"ieee802-ethernet-interface:ethernet": map[string]any{"duplex": d},
		})
	} else {
		p.Remove(base + "/duplex")
	}

	// mdi-x: only valid when autoneg is off (YANG when).  On autoneg=true
	// or user picks Auto-MDIX, remove so the leaf stays absent.
	mdix := r.FormValue("mdix")
	if !autoneg && (mdix == "true" || mdix == "false") {
		p.Merge(base, map[string]any{
			"ieee802-ethernet-interface:ethernet": map[string]any{
				"infix-ethernet-interface:mdi-x": mdix == "true",
			},
		})
	} else {
		p.Remove(base + "/infix-ethernet-interface:mdi-x")
	}

	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s ethernet: %v", name, err)
		renderSaveError(w, err)
		return
	}

	renderSaved(w, "Ethernet staged")
}

// ResetEthernetAdvertised clears the advertised-pmd-types leaf-list and
// keeps auto-negotiation/enable.  The generic /configure/leaf cannot
// remove a leaf-list without a key predicate per entry.
// DELETE /configure/interfaces/{name}/ethernet/advertised
func (h *ConfigureInterfacesHandler) ResetEthernetAdvertised(w http.ResponseWriter, r *http.Request) {
	h.resetAutoneg(w, r, false)
}

// ResetEthernetAutoneg removes auto-negotiation/enable and keeps the
// advertised-pmd-types.  The generic /configure/leaf would leave the
// presence container behind, as a change of its own.
// DELETE /configure/interfaces/{name}/ethernet/autoneg
func (h *ConfigureInterfacesHandler) ResetEthernetAutoneg(w http.ResponseWriter, r *http.Request) {
	h.resetAutoneg(w, r, true)
}

func (h *ConfigureInterfacesHandler) resetAutoneg(w http.ResponseWriter, r *http.Request, resetEnable bool) {
	name := r.PathValue("name")

	enable, adv, err := h.storedAutoneg(r.Context(), name)
	if err != nil {
		log.Printf("configure interfaces %s reset auto-negotiation get: %v", name, err)
		renderSaveError(w, err)
		return
	}
	if resetEnable {
		enable = nil
	} else {
		adv = nil
	}
	p := restconf.NewYangPatch(candidatePath)
	autonegEdit(p, ifaceTarget(name)+"/ieee802-ethernet-interface:ethernet", enable, adv)
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s reset auto-negotiation: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Reset to default", "/configure/interfaces")
}

const ifSchemaPath = ifaceRoot + "/interface"
const autonegEnablePath = ifSchemaPath + "/ieee802-ethernet-interface:ethernet/auto-negotiation/enable"

// storedAutoneg returns auto-negotiation/enable, nil when it is not
// set, and the advertised-pmd-types of an interface in the candidate.
func (h *ConfigureInterfacesHandler) storedAutoneg(ctx context.Context, name string) (*bool, []string, error) {
	var resp interfacesWrapper // keyed GETs nest the node under its full parent path
	path := ifacePath(name) + "/ieee802-ethernet-interface:ethernet/auto-negotiation"
	if err := h.RC.Get(ctx, path, &resp); err != nil {
		if restconf.IsNotFound(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	ifs := resp.Interfaces.Interface
	if len(ifs) == 0 || ifs[0].Ethernet == nil || ifs[0].Ethernet.AutoNegotiation == nil {
		return nil, nil, nil
	}
	an := ifs[0].Ethernet.AutoNegotiation
	return an.Enable, an.AdvertisedPMDs, nil
}

// autonegEdit adds the edit of the auto-negotiation container of the
// ethernet container at base to p.  The container is replaced whole, a
// leaf-list cannot be removed by an unqualified path, and removed when
// there is nothing to set.
func autonegEdit(p *restconf.YangPatch, base string, enable *bool, adv []string) {
	an := map[string]any{}
	if enable != nil {
		an["enable"] = *enable
	}
	if len(adv) > 0 {
		an["infix-ethernet-interface:advertised-pmd-types"] = adv
	}
	if len(an) == 0 {
		p.Remove(base + "/auto-negotiation")
		return
	}
	p.Replace(base+"/auto-negotiation",
		map[string]any{"ieee802-ethernet-interface:auto-negotiation": an})
}

func (h *ConfigureInterfacesHandler) SaveBridgePort(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	bridge := strings.TrimSpace(r.FormValue("bridge"))
	if bridge == "" {
		renderSaveError(w, fmt.Errorf("bridge name is required"))
		return
	}
	bp := buildBridgePortBody(r, bridge)
	pruneDefaults(h.manager(), ifSchemaPath+"/infix-interfaces:bridge-port", bp)
	body := map[string]any{"infix-interfaces:bridge-port": bp}
	if err := h.RC.Put(r.Context(), ifacePath(name)+"/infix-interfaces:bridge-port", body); err != nil {
		log.Printf("configure interfaces %s bridge-port: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Bridge port staged", "/configure/interfaces")
}

// buildBridgePortBody assembles the bridge-port augment from form
// values for both Save and Move. Bridge is the caller-resolved name
// (the form's "bridge" field for Save, the move destination for Move).
func buildBridgePortBody(r *http.Request, bridge string) map[string]any {
	bp := map[string]any{"bridge": bridge}
	if pvid := r.FormValue("pvid"); pvid != "" {
		if v, err := strconv.Atoi(pvid); err == nil && v > 0 {
			bp["pvid"] = v
		}
	}
	flood := map[string]any{}
	for _, k := range []string{"broadcast", "unicast", "multicast"} {
		flood[k] = r.FormValue("flood-"+k) == "on"
	}
	bp["flood"] = flood
	mc := map[string]any{}
	if mr := r.FormValue("mc-router"); mr != "" {
		mc["router"] = mr
	}
	// Fast-leave is the access-port knob: cut multicast groups the
	// moment we see an IGMP leave (don't wait for the group-specific
	// query timeout). Submit only when the form carried the checkbox.
	if _, ok := r.Form["mc-fast-leave-present"]; ok {
		mc["fast-leave"] = r.FormValue("mc-fast-leave") == "on"
	}
	if len(mc) > 0 {
		bp["multicast"] = mc
	}
	return bp
}

// DeleteBridgePort detaches an interface from its bridge.
// DELETE /configure/interfaces/{name}/bridge-port
func (h *ConfigureInterfacesHandler) DeleteBridgePort(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := h.removeInterfaceAugment(r.Context(), name, "infix-interfaces:bridge-port"); err != nil {
		log.Printf("configure interfaces %s bridge-port delete: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Removed from bridge", "/configure/interfaces")
}

// removeInterfaceAugment drops a top-level augment (bridge-port,
// lag-port, …) from an interface entry via GET-modify-PUT on the
// candidate. RESTCONF DELETE on a non-presence container returns 502
// from rousette (the augment has no presence resource to remove), so
// we have to rewrite the parent instead — same workaround as
// yang-tree's DeleteContainer, scoped to interfaces here.
func (h *ConfigureInterfacesHandler) removeInterfaceAugment(ctx context.Context, name, augKey string) error {
	path := ifacePath(name)
	raw, err := h.RC.GetRaw(ctx, path)
	if err != nil {
		return fmt.Errorf("fetch interface %s: %w", name, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("decode interface %s: %w", name, err)
	}
	iface, err := unwrapSingleInterface(doc)
	if err != nil {
		return err
	}
	if _, ok := iface[augKey]; !ok {
		return fmt.Errorf("%s not present on interface %s", augKey, name)
	}
	delete(iface, augKey)
	body := map[string]any{"ietf-interfaces:interface": []map[string]any{iface}}
	return h.RC.Put(ctx, path, body)
}

// unwrapSingleInterface peels the RESTCONF envelope for a list-instance
// GET on /ietf-interfaces:interfaces/interface=<name>. The response is
// always {"ietf-interfaces:interfaces":{"interface":[{...}]}} with one
// entry; we return that entry's object.
func unwrapSingleInterface(doc map[string]any) (map[string]any, error) {
	wrap, ok := doc["ietf-interfaces:interfaces"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("response missing ietf-interfaces:interfaces wrapper")
	}
	list, ok := wrap["interface"].([]any)
	if !ok || len(list) == 0 {
		return nil, fmt.Errorf("response has no interface entry")
	}
	iface, ok := list[0].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("interface entry not an object")
	}
	return iface, nil
}

// SaveBridge saves bridge type and member ports in one round trip from the
// unified "Bridge Settings" form.  STP/multicast keep their own foldout
// forms; this handler covers what used to be two side-by-side forms.
// POST /configure/interfaces/{name}/bridge
func (h *ConfigureInterfacesHandler) SaveBridge(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	bridge := map[string]any{}

	stp := map[string]any{}
	if v := r.FormValue("stp-force-protocol"); v != "" {
		stp["force-protocol"] = v
	}
	for _, pair := range []struct{ form, yang string }{
		{"stp-hello-time", "hello-time"},
		{"stp-forward-delay", "forward-delay"},
		{"stp-max-age", "max-age"},
		{"stp-transmit-hold-count", "transmit-hold-count"},
		{"stp-max-hops", "max-hops"},
	} {
		if v, err := strconv.Atoi(r.FormValue(pair.form)); err == nil {
			stp[pair.yang] = v
		}
	}
	if len(stp) > 0 {
		bridge["stp"] = stp
	}

	p := restconf.NewYangPatch(candidatePath)
	if len(bridge) > 0 {
		p.Merge(ifaceTarget(name)+"/infix-interfaces:bridge", map[string]any{"infix-interfaces:bridge": bridge})
	}

	// The bridge type choice is expressed via the vlans presence container:
	// 802.1Q = vlans container present; 802.1D = vlans container absent.
	// Merge rather than replace, so an existing VLAN table survives a save.
	vlansTarget := ifaceTarget(name) + "/infix-interfaces:bridge/vlans"
	if r.FormValue("bridge-type") == "ieee8021q" {
		p.Merge(vlansTarget, map[string]any{"infix-interfaces:vlans": map[string]any{}})
	} else {
		p.Remove(vlansTarget)
	}

	if err := h.addMembersDiff(r, p, name, "bridge",
		func(iface ifaceJSON, master string) bool {
			return iface.BridgePort != nil && iface.BridgePort.Bridge == master
		}); err != nil {
		renderSaveError(w, err)
		return
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s bridge: %v", name, err)
		renderSaveError(w, err)
		return
	}

	// The VLAN editor lists the bridge ports, so the page is rendered again
	renderSavedRedirect(w, "Bridge staged", "/configure/interfaces")
}

// AddVLAN creates a new VLAN on an ieee8021q bridge.
// POST /configure/interfaces/{name}/bridge/vlans
func (h *ConfigureInterfacesHandler) AddVLAN(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	vid, err := strconv.Atoi(r.FormValue("vid"))
	if err != nil || vid < 1 || vid > 4094 {
		renderSaveError(w, fmt.Errorf("VID must be 1–4094"))
		return
	}
	vlan := map[string]any{"vid": vid}
	if untagged := r.Form["untagged"]; len(untagged) > 0 {
		vlan["untagged"] = untagged
	}
	if tagged := r.Form["tagged"]; len(tagged) > 0 {
		vlan["tagged"] = tagged
	}
	body := map[string]any{"infix-interfaces:vlan": []map[string]any{vlan}}
	path := ifacePath(name) + "/infix-interfaces:bridge/vlans/vlan=" + strconv.Itoa(vid)
	if err := h.RC.Put(r.Context(), path, body); err != nil {
		log.Printf("configure interfaces %s vlan add %d: %v", name, vid, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "VLAN added", "/configure/interfaces")
}

// SaveWwan stages the modem, SIM and bearer of a modem interface.
// POST /configure/interfaces/{name}/wwan
func (h *ConfigureInterfacesHandler) SaveWwan(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	target := ifaceTarget(name) + "/infix-interfaces:wwan"
	wwan, bearer, err := wwanFromForm(r)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	bearer["roaming"] = r.FormValue("roaming") == "on"
	pruneDefaults(h.manager(), wwanSchemaPath+"/bearer", bearer)
	wwan["bearer"] = bearer

	p := restconf.NewYangPatch(candidatePath)
	if _, ok := bearer["authentication"]; !ok {
		p.Remove(target + "/bearer/authentication")
	}
	p.Merge(ifaceTarget(name), map[string]any{"ietf-interfaces:interface": []map[string]any{{
		"name": name, "infix-interfaces:wwan": wwan,
	}}})
	removeUnset(p, target, wwan, "modem", "sim")
	removeUnset(p, target+"/bearer", bearer, "apn", "ip-type", "roaming", "route-preference")
	if auth, ok := bearer["authentication"].(map[string]any); ok {
		removeUnset(p, target+"/bearer/authentication", auth, "type")
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s wwan: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, "Modem staged")
}

// wwanFromForm reads the wwan container and its bearer from the modem
// fields, of the interface form or of the Add Interface dialog.
func wwanFromForm(r *http.Request) (wwan, bearer map[string]any, err error) {
	wwan, bearer = map[string]any{}, map[string]any{}
	for _, leaf := range []string{"modem", "sim"} {
		if v := r.FormValue(leaf); v != "" {
			wwan[leaf] = v
		}
	}
	if v := strings.TrimSpace(r.FormValue("apn")); v != "" {
		bearer["apn"] = v
	}
	if v := r.FormValue("ip-type"); v != "" {
		bearer["ip-type"] = v
	}
	if v := strings.TrimSpace(r.FormValue("route-preference")); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return nil, nil, fmt.Errorf("route-preference: %q is not a number", v)
		}
		bearer["route-preference"] = n
	}
	if r.FormValue("auth") == "on" {
		user, secret := strings.TrimSpace(r.FormValue("auth-username")), r.FormValue("auth-password")
		if user == "" || secret == "" {
			return nil, nil, fmt.Errorf("authentication needs a username and a password")
		}
		auth := map[string]any{"username": user, "password": secret}
		if v := r.FormValue("auth-type"); v != "" {
			auth["type"] = v
		}
		bearer["authentication"] = auth
	}
	return wwan, bearer, nil
}

// SaveVLAN updates the untagged/tagged port sets for an existing VLAN.
// POST /configure/interfaces/{name}/bridge/vlans/{vid}
func (h *ConfigureInterfacesHandler) SaveVLAN(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	vidStr := r.PathValue("vid")
	vid, err := strconv.Atoi(vidStr)
	if err != nil {
		http.Error(w, "invalid vid", http.StatusBadRequest)
		return
	}
	untagged := r.Form["untagged"]
	if untagged == nil {
		untagged = []string{}
	}
	tagged := r.Form["tagged"]
	if tagged == nil {
		tagged = []string{}
	}
	vlan := map[string]any{
		"vid":      vid,
		"untagged": untagged,
		"tagged":   tagged,
	}
	body := map[string]any{"infix-interfaces:vlan": []map[string]any{vlan}}
	path := ifacePath(name) + "/infix-interfaces:bridge/vlans/vlan=" + vidStr
	if err := h.RC.Put(r.Context(), path, body); err != nil {
		log.Printf("configure interfaces %s vlan save %d: %v", name, vid, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, "VLAN staged")
}

// DeleteVLAN removes a VLAN from an ieee8021q bridge.
// DELETE /configure/interfaces/{name}/bridge/vlans/{vid}
func (h *ConfigureInterfacesHandler) DeleteVLAN(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	vidStr := r.PathValue("vid")
	path := ifacePath(name) + "/infix-interfaces:bridge/vlans/vlan=" + vidStr
	if err := h.RC.Delete(r.Context(), path); err != nil {
		log.Printf("configure interfaces %s vlan delete %s: %v", name, vidStr, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "VLAN deleted", "/configure/interfaces")
}

// SaveLagPort assigns an interface to a LAG.
// POST /configure/interfaces/{name}/lag-port
func (h *ConfigureInterfacesHandler) SaveLagPort(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	lagName := strings.TrimSpace(r.FormValue("lag"))
	if lagName == "" {
		renderSaveError(w, fmt.Errorf("LAG name is required"))
		return
	}
	body := map[string]any{
		"infix-interfaces:lag-port": map[string]any{"lag": lagName},
	}
	if err := h.RC.Put(r.Context(), ifacePath(name)+"/infix-interfaces:lag-port", body); err != nil {
		log.Printf("configure interfaces %s lag-port: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "LAG port staged", "/configure/interfaces")
}

// SaveBridgeSTP turns STP on with the form's settings, or off.  The stp
// container is a presence container, its existence is what enables STP.
// POST /configure/interfaces/{name}/bridge/stp
func (h *ConfigureInterfacesHandler) SaveBridgeSTP(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	target := ifaceTarget(name) + "/infix-interfaces:bridge"
	p := restconf.NewYangPatch(candidatePath)
	msg := "STP disabled"
	if r.FormValue("stp-enabled") == "on" {
		stp := map[string]any{}
		if v := r.FormValue("stp-force-protocol"); v != "" {
			stp["force-protocol"] = v
		}
		for _, pair := range []struct{ form, yang string }{
			{"stp-hello-time", "hello-time"},
			{"stp-forward-delay", "forward-delay"},
			{"stp-max-age", "max-age"},
			{"stp-transmit-hold-count", "transmit-hold-count"},
			{"stp-max-hops", "max-hops"},
		} {
			if v, err := strconv.Atoi(r.FormValue(pair.form)); err == nil {
				stp[pair.yang] = v
			}
		}
		pruneDefaults(h.manager(), ifSchemaPath+"/infix-interfaces:bridge/stp", stp)
		p.Merge(target, map[string]any{"infix-interfaces:bridge": map[string]any{"stp": stp}})
		removeUnset(p, target+"/stp", stp, "force-protocol", "hello-time", "forward-delay",
			"max-age", "transmit-hold-count", "max-hops")
		msg = "STP staged"
	} else {
		p.Remove(target + "/stp")
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s bridge stp: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, msg)
}

// SaveBridgeMulticast stages the multicast snooping settings of an 802.1D
// bridge.  The multicast container is a presence container in the 802.1D
// case of the bridge type choice, so it is merged from the bridge, and an
// 802.1Q bridge is refused: merging it there would switch the bridge type
// and drop its VLANs.
// POST /configure/interfaces/{name}/bridge/multicast
func (h *ConfigureInterfacesHandler) SaveBridgeMulticast(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	var vlans map[string]any
	err := h.RC.Get(r.Context(), ifacePath(name)+"/infix-interfaces:bridge/vlans", &vlans)
	if err == nil {
		renderSaveError(w, fmt.Errorf("%s is an 802.1Q bridge, multicast snooping is set per VLAN", name))
		return
	}
	if !restconf.IsNotFound(err) {
		renderSaveError(w, err)
		return
	}
	// The container is the switch: snooping is off without it and on,
	// the default of the leaf, with it
	mcTarget := ifaceTarget(name) + "/infix-interfaces:bridge/multicast"
	snooping := r.FormValue("snooping") == "on"
	mc := map[string]any{"snooping": snooping}
	if q := r.FormValue("querier"); q != "" {
		mc["querier"] = q
	}
	if v, err := strconv.Atoi(r.FormValue("query-interval")); err == nil && v > 0 {
		mc["query-interval"] = v
	}
	pruneDefaults(h.manager(), ifSchemaPath+"/infix-interfaces:bridge/multicast", mc)
	p := restconf.NewYangPatch(candidatePath)
	if !snooping && len(mc) == 1 {
		p.Remove(mcTarget)
	} else {
		p.Merge(ifaceTarget(name)+"/infix-interfaces:bridge",
			map[string]any{"infix-interfaces:bridge": map[string]any{"multicast": mc}})
		removeUnset(p, mcTarget, mc, "snooping", "querier", "query-interval")
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s bridge multicast: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, "Multicast staged")
}

// SaveWifi replaces the interface's wifi container whole (radio plus the
// mode container) so unticked presence containers and leaves reverted to
// their defaults actually go away, then PATCHes the mirrored wifi-radio
// component when the form also carried radio fields. Replacing the
// container is also what lets the editor switch an interface between
// station, access-point and mesh-point: the mode left behind goes away
// with the rest.
// POST /configure/interfaces/{name}/wifi
func (h *ConfigureInterfacesHandler) SaveWifi(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	mode := r.FormValue("mode")
	radio := strings.TrimSpace(r.FormValue("radio"))
	if radio == "" {
		renderSaveError(w, fmt.Errorf("a WiFi radio reference is required"))
		return
	}
	var leaf map[string]any
	switch mode {
	case "station", "access-point":
		leaf = map[string]any{"ssid": r.FormValue("ssid")}
		secMode := r.FormValue("sec-mode")
		if secMode != "" {
			sec := map[string]any{"mode": secMode}
			if secret := r.FormValue("secret"); secret != "" {
				sec["secret"] = secret
			}
			pruneDefaults(h.manager(), ifSchemaPath+"/infix-interfaces:wifi/"+mode+"/security", sec)
			if len(sec) > 0 {
				leaf["security"] = sec
			}
		}
		if mode == "access-point" {
			if r.FormValue("hidden") == "on" {
				leaf["hidden"] = true
			}
			if r.FormValue("client-isolation") == "on" {
				leaf["client-isolation"] = true
			}
			roaming, err := wifiRoamingFromForm(r)
			if err != nil {
				renderSaveError(w, err)
				return
			}
			if _, ok := roaming["dot11r"]; ok && secMode == "open" {
				renderSaveError(w, fmt.Errorf("802.11r requires WPA2/WPA3 security, not an open network"))
				return
			}
			pruneDefaults(h.manager(), ifSchemaPath+"/infix-interfaces:wifi/access-point/roaming", roaming)
			if len(roaming) > 0 {
				leaf["roaming"] = roaming
			}
		}
	case "mesh-point":
		var err error
		if leaf, err = wifiMeshPointFromForm(r); err != nil {
			renderSaveError(w, err)
			return
		}
	default:
		renderSaveError(w, fmt.Errorf("mode must be 'station', 'access-point' or 'mesh-point'"))
		return
	}
	// Both halves go in one patch, so a rejected save leaves the
	// candidate untouched.
	p := restconf.NewYangPatch(candidatePath)
	// Hardware half: the radio's band and channel when the form carried
	// them.  A form whose user only touched the WiFi side leaves
	// hardware alone.
	hw := map[string]any{}
	if strings.TrimSpace(r.FormValue("band")) != "" || strings.TrimSpace(r.FormValue("channel")) != "" {
		rc, err := parseWiFiRadio(r)
		if err != nil {
			renderSaveError(w, err)
			return
		}
		hw["component"] = []map[string]any{{
			"name":                      radio,
			"class":                     "infix-hardware:wifi",
			"infix-hardware:wifi-radio": rc,
		}}
	}
	if len(hw) > 0 {
		p.Merge(hwRoot, map[string]any{"ietf-hardware:hardware": hw})
	}
	wifi := map[string]any{"radio": radio, mode: leaf}
	p.Replace(ifaceTarget(name)+"/infix-interfaces:wifi", map[string]any{"infix-interfaces:wifi": wifi})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s wifi: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, "WiFi staged")
}

// wifiMeshPointFromForm builds the mesh-point container from the wizard
// or editor form. Both post the forwarding checkbox with a hidden "false"
// companion, so only an explicit "false" is written; absent means the
// YANG default (true).
func wifiMeshPointFromForm(r *http.Request) (map[string]any, error) {
	meshID := strings.TrimSpace(r.FormValue("mesh-id"))
	if meshID == "" {
		return nil, fmt.Errorf("mesh ID is required")
	}
	secret := strings.TrimSpace(r.FormValue("secret"))
	if secret == "" {
		return nil, fmt.Errorf("a PSK is required for mesh mode (WPA3-SAE)")
	}
	mp := map[string]any{
		"mesh-id":  meshID,
		"security": map[string]any{"secret": secret},
	}
	if r.FormValue("forwarding") == "false" {
		mp["forwarding"] = false
	}
	return mp, nil
}

// wifiRoamingFromForm builds the access-point/roaming container from the
// editor's checkboxes. Leaves at their YANG default (okc, band-steering,
// blank mobility-domain and NAS identifier) are left out so the config
// only carries what the user changed.
func wifiRoamingFromForm(r *http.Request) (map[string]any, error) {
	roaming := map[string]any{}
	if r.FormValue("okc") != "on" {
		roaming["okc"] = false
	}
	if r.FormValue("dot11k") == "on" {
		roaming["dot11k"] = map[string]any{}
	}
	if r.FormValue("dot11r") == "on" {
		dot11r := map[string]any{}
		if key := strings.TrimSpace(r.FormValue("key-holder-secret")); key != "" {
			dot11r["key-holder-secret"] = key
		}
		md := strings.ToLower(strings.TrimSpace(r.FormValue("mobility-domain")))
		if md != "" {
			if md != "hash" && !isHex4(md) {
				return nil, fmt.Errorf("mobility domain must be four hex digits or 'hash'")
			}
			dot11r["mobility-domain"] = md
		}
		if nas := strings.TrimSpace(r.FormValue("nas-identifier")); nas != "" {
			dot11r["nas-identifier"] = nas
		}
		roaming["dot11r"] = dot11r
	}
	if r.FormValue("dot11v") == "on" {
		dot11v := map[string]any{}
		if r.FormValue("band-steering") != "on" {
			dot11v["band-steering"] = false
		}
		roaming["dot11v"] = dot11v
	}
	return roaming, nil
}

func isHex4(s string) bool {
	if len(s) != 4 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// DeleteLagPort detaches an interface from its LAG.
// DELETE /configure/interfaces/{name}/lag-port
func (h *ConfigureInterfacesHandler) DeleteLagPort(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := h.removeInterfaceAugment(r.Context(), name, "infix-interfaces:lag-port"); err != nil {
		log.Printf("configure interfaces %s lag-port delete: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Removed from LAG", "/configure/interfaces")
}

// SaveLAG saves LAG mode and LACP settings.
// POST /configure/interfaces/{name}/lag
func (h *ConfigureInterfacesHandler) SaveLAG(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	lag := map[string]any{
		"mode": r.FormValue("mode"),
	}
	if hash := r.FormValue("hash"); hash != "" {
		lag["hash"] = hash
	}
	target := ifaceTarget(name) + "/infix-interfaces:lag"
	p := restconf.NewYangPatch(candidatePath)
	if r.FormValue("mode") == "lacp" {
		lacp := map[string]any{}
		if v := r.FormValue("lacp-mode"); v != "" {
			lacp["mode"] = v
		}
		if v := r.FormValue("lacp-rate"); v != "" {
			lacp["rate"] = v
		}
		if v, err := strconv.Atoi(r.FormValue("lacp-system-priority")); err == nil {
			lacp["system-priority"] = v
		}
		lag["lacp"] = lacp
	}
	p.Merge(target, map[string]any{"infix-interfaces:lag": lag})
	if r.FormValue("mode") == "lacp" && r.FormValue("lacp-mode") == "" {
		p.Remove(target + "/lacp/mode")
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s lag: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, "LAG staged")
}

// SaveLAGMembers performs a diff-and-write to set the LAG's member ports.
// POST /configure/interfaces/{name}/lag/members
func (h *ConfigureInterfacesHandler) SaveLAGMembers(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	h.saveMembersDiff(w, r, r.PathValue("name"), "lag",
		func(iface ifaceJSON, master string) bool {
			return iface.LagPort != nil && iface.LagPort.LAG == master
		}, "LAG members staged")
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

func ifacePath(name string) string {
	return candidatePath + ifaceTarget(name)
}

// ifaceTarget is the interface's path relative to the datastore, the form
// a YangPatch edit on the candidate takes.
func ifaceTarget(name string) string {
	return ifaceRoot + "/interface=" + restconf.EscapeKey(name)
}

// indexWifiRadios picks WiFi radio components out of the hardware
// candidate tree and returns the minimal subset the WiFi interface
// editor mirrors (name, band, channel, plus the box-wide country).
// Components without a wifi-radio container are skipped.
func indexWifiRadios(comps []hwComponentJSON, country string) map[string]*ifaceRadioMirror {
	out := make(map[string]*ifaceRadioMirror, len(comps))
	for _, c := range comps {
		if c.WiFiRadio == nil {
			continue
		}
		m := &ifaceRadioMirror{
			Name:        c.Name,
			CountryCode: country,
			Band:        c.WiFiRadio.Band,
		}
		if ch, ok := c.WiFiRadio.Channel.(float64); ok && ch > 0 {
			v := int(ch)
			m.Channel = &v
		}
		out[c.Name] = m
	}
	return out
}

// saveMembersDiff syncs bridge/lag membership by diffing submitted form values
// against the current state: add port-kind for new members, remove for ex-members.
// kind is "bridge" or "lag"; it determines the YANG augment path and body key.
func (h *ConfigureInterfacesHandler) saveMembersDiff(w http.ResponseWriter, r *http.Request,
	masterName, kind string, isMember func(ifaceJSON, string) bool, successMsg string) {
	p := restconf.NewYangPatch(candidatePath)
	if err := h.addMembersDiff(r, p, masterName, kind, isMember); err != nil {
		renderSaveError(w, err)
		return
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s %s members: %v", kind, masterName, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, successMsg)
}

// addMembersDiff adds the membership edits to p without sending them, so
// callers that save more than membership (SaveBridge: type + members) can
// put everything in one patch.
func (h *ConfigureInterfacesHandler) addMembersDiff(r *http.Request, p *restconf.YangPatch,
	masterName, kind string, isMember func(ifaceJSON, string) bool) error {

	ifaces, err := h.fetchAllInterfaces(r.Context())
	if err != nil {
		return err
	}

	submitted := make(map[string]bool)
	for _, m := range r.Form["members"] {
		submitted[m] = true
	}

	portKey := "infix-interfaces:" + kind + "-port"
	for _, iface := range ifaces {
		if typeSlug(iface.Type) == kind {
			continue // skip master interface itself
		}
		currentlyMember := isMember(iface, masterName)
		wantMember := submitted[iface.Name]
		portTarget := ifaceTarget(iface.Name) + "/" + portKey

		if wantMember && !currentlyMember {
			p.Replace(portTarget, map[string]any{portKey: map[string]any{kind: masterName}})
		} else if !wantMember && currentlyMember {
			p.Remove(portTarget)
		}
	}
	return nil
}

// unconfiguredPhysical returns physical Ethernet interfaces present in
// operational but absent from running config — the Add Interface row's
// datalist suggestions.
func unconfiguredPhysical(running, oper []ifaceJSON) []string {
	inRunning := make(map[string]bool, len(running))
	for _, iface := range running {
		inRunning[iface.Name] = true
	}
	var out []string
	for _, iface := range oper {
		if inRunning[iface.Name] {
			continue
		}
		if typeSlug(iface.Type) != ifTypeEthernet {
			continue
		}
		out = append(out, iface.Name)
	}
	sort.Strings(out)
	return out
}

func (h *ConfigureInterfacesHandler) fetchAllInterfaces(ctx context.Context) ([]ifaceJSON, error) {
	var wrap interfacesWrapper
	if err := h.RC.Get(ctx, ifaceCandPath, &wrap); err != nil {
		// Fall back to running only on 404 (candidate has no interfaces configured yet).
		// Any other error (validation failure, server error) is surfaced directly to
		// avoid silently showing stale running data while the candidate is in bad shape.
		if !restconf.IsNotFound(err) {
			return nil, err
		}
		log.Printf("configure interfaces: candidate returned 404, using running datastore")
		if err2 := h.RC.Get(ctx, "/data/ietf-interfaces:interfaces", &wrap); err2 != nil {
			return nil, err2
		}
	}
	return wrap.Interfaces.Interface, nil
}

// modemForm is what the modem form of an interface shows: the candidate
// values, and the YANG default where a leaf is unset.
type modemForm struct {
	Modem, SIM, APN       string
	IPType                string
	Roaming               bool
	RoutePreference       string
	Auth                  bool
	AuthType              string
	AuthUser, AuthSecret  string
}

const wwanSchemaPath = ifSchemaPath + "/infix-interfaces:wwan"

func newModemForm(mgr *schema.Manager, w *wwanJSON) *modemForm {
	var f modemForm
	var ipType, roaming, pref, authType string
	if w != nil {
		f.Modem, f.SIM = w.Modem, w.SIM
		if b := w.Bearer; b != nil {
			f.APN = b.APN
			ipType = b.IPType
			if b.Roaming != nil {
				roaming = strconv.FormatBool(*b.Roaming)
			}
			if b.RoutePreference != nil {
				pref = strconv.Itoa(*b.RoutePreference)
			}
			if a := b.Authentication; a != nil {
				f.Auth = true
				authType = a.Type
				f.AuthUser = a.Username
				f.AuthSecret = a.Password
			}
		}
	}
	bearer := wwanSchemaPath + "/bearer"
	f.IPType, _ = shownLeaf(mgr, bearer+"/ip-type", ipType)
	roaming, _ = shownLeaf(mgr, bearer+"/roaming", roaming)
	f.Roaming = roaming == "true"
	f.RoutePreference, _ = shownLeaf(mgr, bearer+"/route-preference", pref)
	f.AuthType, _ = shownLeaf(mgr, bearer+"/authentication/type", authType)
	return &f
}

type membership struct{ kind, master string }

func (h *ConfigureInterfacesHandler) buildRows(ifaces []ifaceJSON, oper []ifaceJSON, profiles []qosProfileJSON) []cfgIfaceRow {
	mgr := h.manager()
	autonegDefault, _ := shownLeaf(mgr, autonegEnablePath, "")
	profByName := make(map[string]qosProfileJSON, len(profiles))
	for _, p := range profiles {
		profByName[p.Name] = p
	}
	// Index operational so each row can pull supported-pmd-types — that
	// leaf is config false, so the candidate read doesn't carry it.
	operByName := make(map[string]*ifaceJSON, len(oper))
	for i := range oper {
		operByName[oper[i].Name] = &oper[i]
	}
	// Build a set of current bridge/lag members for fast lookup.
	memberOf := make(map[string]membership, len(ifaces))
	for _, iface := range ifaces {
		if iface.BridgePort != nil && iface.BridgePort.Bridge != "" {
			memberOf[iface.Name] = membership{"bridge", iface.BridgePort.Bridge}
		} else if iface.LagPort != nil && iface.LagPort.LAG != "" {
			memberOf[iface.Name] = membership{"lag", iface.LagPort.LAG}
		}
	}

	// Pre-compute bridge member sets and a "bridge name → is 802.1Q?"
	// lookup so each port row can hide PVID when its parent isn't
	// VLAN-filtering (PVID only applies in that mode).
	bridgeMembers := make(map[string][]string)
	bridgeIs8021Q := make(map[string]bool)
	for _, iface := range ifaces {
		if typeSlug(iface.Type) == "bridge" && iface.Bridge != nil && iface.Bridge.VLANs != nil {
			bridgeIs8021Q[iface.Name] = true
		}
		if m, ok := memberOf[iface.Name]; ok && m.kind == "bridge" {
			bridgeMembers[m.master] = append(bridgeMembers[m.master], iface.Name)
		}
	}
	lagMembers := make(map[string][]string)
	for _, iface := range ifaces {
		if m, ok := memberOf[iface.Name]; ok && m.kind == "lag" {
			lagMembers[m.master] = append(lagMembers[m.master], iface.Name)
		}
	}

	rows := make([]cfgIfaceRow, 0, len(ifaces))
	for _, iface := range ifaces {
		slug := typeSlug(iface.Type)
		row := cfgIfaceRow{
			ifaceJSON:    iface,
			TypeSlug:     slug,
			TypeDisplay:  slug,
			AdminEnabled: iface.Enabled == nil || *iface.Enabled,
			IsBridge:     slug == "bridge",
			IsBridgePort: iface.BridgePort != nil,
			IsLag:        slug == "lag",
			IsLagPort:    iface.LagPort != nil,
			IsVlan:       slug == "vlan",
			IsWifi:       slug == "wifi",
			IsWireGuard:  slug == "wireguard",
		}
		if op := operByName[iface.Name]; op != nil {
			row.OperStatus = op.OperStatus
		}
		if iface.WiFi != nil {
			switch {
			case iface.WiFi.AccessPoint != nil:
				row.WifiMode = "access-point"
			case iface.WiFi.Station != nil:
				row.WifiMode = "station"
			case iface.WiFi.MeshPoint != nil:
				row.WifiMode = "mesh-point"
			}
		}
		var autoneg *bool
		if iface.Ethernet != nil {
			row.EthDuplex = iface.Ethernet.Duplex
			if iface.Ethernet.AutoNegotiation != nil {
				autoneg = iface.Ethernet.AutoNegotiation.Enable
				row.EthAdvertised = iface.Ethernet.AutoNegotiation.AdvertisedPMDs
			}
			if iface.Ethernet.MDIX != nil {
				if *iface.Ethernet.MDIX {
					row.MDIXState = "true"
				} else {
					row.MDIXState = "false"
				}
			}
		}
		if slug == "modem" {
			row.Modem = newModemForm(mgr, iface.Wwan)
		}
		row.EthAutoneg, row.EthAutonegDefault = autonegDefault == "true", autoneg == nil
		if autoneg != nil {
			row.EthAutoneg = *autoneg
		}
		if op := operByName[iface.Name]; op != nil && op.Ethernet != nil {
			row.EthSupported = op.Ethernet.SupportedPMDs
		}
		if m, ok := memberOf[iface.Name]; ok {
			row.MemberOf = m.master
		}
		if row.IsBridgePort && iface.BridgePort != nil {
			row.ParentBridgeIs8021Q = bridgeIs8021Q[iface.BridgePort.Bridge]
		}
		row.HasIP = !row.IsBridgePort && !row.IsLagPort
		// The DHCP/DHCPv6 foldouts are always rendered so users can
		// discover the settings form before enabling the client. The
		// foldout body iterates .IPv4.DHCP / .IPv6.DHCPv6 — populate
		// placeholders here so the template can use .IPv4.DHCP.X without
		// a forest of nil guards. Whether DHCP is actually configured is
		// captured separately on .DHCPv4Enabled / .DHCPv6Enabled so the
		// checkbox state and foldout-hidden gate still reflect candidate.
		if row.HasIP {
			if row.IPv4 == nil {
				row.IPv4 = &ipCfg{}
			} else {
				row.DHCPv4Enabled = row.IPv4.DHCP != nil
			}
			if row.IPv4.DHCP == nil {
				row.IPv4.DHCP = &dhcpv4CfgJSON{}
			}
			if row.IPv6 == nil {
				row.IPv6 = &ipCfg{}
			} else {
				row.DHCPv6Enabled = row.IPv6.DHCPv6 != nil
			}
			if row.IPv6.DHCPv6 == nil {
				row.IPv6.DHCPv6 = &dhcpv6CfgJSON{}
			}
		}
		row.AddrSummary = addrSummary(iface)
		row.ConfigTags = configSummary(&row)

		if row.IsBridge {
			members := bridgeMembers[iface.Name]
			sort.Strings(members)
			row.BridgeMembers = members
			row.BridgeMemberSet = make(map[string]bool, len(members))
			for _, m := range members {
				row.BridgeMemberSet[m] = true
			}
			row.PortCandidates = portCandidatesFor(mgr, "bridge", iface.Name, ifaces, memberOf)
			if iface.Bridge != nil && iface.Bridge.VLANs != nil {
				row.BridgeIs8021Q = true
				if q := iface.Bridge.VLANs; q != nil {
					for _, v := range q.VLANs {
						untaggedSet := make(map[string]bool, len(v.Untagged))
						for _, u := range v.Untagged {
							untaggedSet[u] = true
						}
						taggedSet := make(map[string]bool, len(v.Tagged))
						for _, t := range v.Tagged {
							taggedSet[t] = true
						}
						row.VLANRows = append(row.VLANRows, cfgVLANRow{
							VID:         v.VID,
							UntaggedTxt: strings.Join(v.Untagged, ", "),
							TaggedTxt:   strings.Join(v.Tagged, ", "),
							UntaggedSet: untaggedSet,
							TaggedSet:   taggedSet,
						})
					}
				}
			}
		}

		if row.IsLag {
			members := lagMembers[iface.Name]
			sort.Strings(members)
			row.BridgeMembers = members // reuse field — LAG members shown same way
			row.BridgeMemberSet = make(map[string]bool, len(members))
			for _, m := range members {
				row.BridgeMemberSet[m] = true
			}
			row.PortCandidates = portCandidatesFor(mgr, "lag", iface.Name, ifaces, memberOf)
		}

		if iface.QoS != nil {
			row.QoSProfile = iface.QoS.Profile
			row.QoSCustom = iface.QoS.Custom()
			if iface.QoS.Shaper != nil && iface.QoS.Shaper.Rate > 0 {
				row.QoSShaperMbit = mbitText(int64(iface.QoS.Shaper.Rate))
			}
		}
		if row.TypeSlug != "loopback" {
			op := operByName[iface.Name]
			row.QoSShapers = qosShaperRows(&iface, op, qosEgressOf(&iface, profByName))
			row.QoSOver = reservedOver(op, qosAdminSlopes(&iface))
			row.QoSGates = qosGatesRowOf(&iface, op)
		}
		rows = append(rows, row)
	}

	sort.Slice(rows, func(i, j int) bool {
		ri, rj := rows[i], rows[j]
		// Sort order: bridge/lag first, then by type, then by name.
		orderI, orderJ := typeOrder(ri.TypeSlug), typeOrder(rj.TypeSlug)
		if orderI != orderJ {
			return orderI < orderJ
		}
		return ri.Name < rj.Name
	})
	return rows
}

// portCandidatesFor returns the sorted names that can be ports of the
// bridge or LAG masterName, kind "bridge" or "lag": the free ones and its
// current members, of a type the model allows as a port, and not stacked
// on masterName itself.  An empty masterName lists the free ones.
func portCandidatesFor(mgr *schema.Manager, kind, masterName string, ifaces []ifaceJSON, memberOf map[string]membership) []string {
	when := portWhen(mgr, kind)
	lower := make(map[string]string, len(ifaces))
	for _, iface := range ifaces {
		if iface.Vlan != nil {
			lower[iface.Name] = iface.Vlan.LowerLayerIf
		}
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Name == masterName || typeSlug(iface.Type) == "bridge" {
			continue
		}
		if when != "" {
			if !schema.EvaluateWhen(mgr, when, map[string]string{"type": iface.Type}) {
				continue
			}
		} else {
			switch typeSlug(iface.Type) {
			case "lag", "loopback", "dummy", "wireguard", "gre", "gretap", "vxlan":
				continue
			}
		}
		if stackedOn(iface.Name, masterName, lower) {
			continue
		}
		m := memberOf[iface.Name]
		if m.master == masterName && masterName != "" {
			out = append(out, iface.Name)
			continue
		}
		if m.master != "" {
			continue
		}
		// A station is a port only with 4-address mode
		if w := iface.WiFi; w != nil && w.Station != nil && !w.Station.WDS {
			continue
		}
		out = append(out, iface.Name)
	}
	sort.Strings(out)
	return out
}

// portWhen returns the when of the bridge-port or lag-port container, the
// interface types the model accepts as a port of that kind.
func portWhen(mgr *schema.Manager, kind string) string {
	if mgr == nil {
		return ""
	}
	nodes, err := mgr.Children(ifaceRoot + "/interface")
	if err != nil {
		return ""
	}
	for _, n := range nodes {
		if n.Name == kind+"-port" {
			return n.When
		}
	}
	return ""
}

// stackedOn reports whether name sits on top of master, directly or
// through other VLANs.
func stackedOn(name, master string, lower map[string]string) bool {
	if master == "" {
		return false
	}
	for i := 0; i < len(lower); i++ {
		next, ok := lower[name]
		if !ok || next == "" {
			return false
		}
		if next == master {
			return true
		}
		name = next
	}
	return false
}

func (h *ConfigureInterfacesHandler) addAddr(w http.ResponseWriter, r *http.Request, family, famCap, frag string) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	ip := strings.TrimSpace(r.FormValue("ip"))
	prefixStr := r.FormValue("prefix-length")
	prefix, err := strconv.Atoi(prefixStr)
	if err != nil || ip == "" {
		renderSaveError(w, fmt.Errorf("valid IP address and prefix length required"))
		return
	}
	// A PUT to a list element needs the entry wrapped in a single-element
	// array, not a bare object — a bare object fails YANG validation (LY_EVALID).
	body := map[string]any{
		"ietf-ip:address": []map[string]any{{
			"ip":            ip,
			"prefix-length": prefix,
		}},
	}
	path := ifacePath(name) + "/ietf-ip:" + family + "/address=" + restconf.EscapeKey(ip)
	if err := h.RC.Put(r.Context(), path, body); err != nil {
		log.Printf("configure interfaces %s add %s addr: %v", name, family, err)
		renderSaveError(w, err)
		return
	}
	// Re-render the IP block in place so the new address appears without
	// collapsing the interface foldout — ready to add another straight away.
	h.renderIPBlock(w, r, name, famCap, frag, "Address added")
}

func (h *ConfigureInterfacesHandler) deleteAddr(w http.ResponseWriter, r *http.Request, family, famCap, frag string) {
	name := r.PathValue("name")
	ip := r.PathValue("ip")
	path := ifacePath(name) + "/ietf-ip:" + family + "/address=" + restconf.EscapeKey(ip)
	if err := h.RC.Delete(r.Context(), path); err != nil {
		log.Printf("configure interfaces %s delete %s addr %s: %v", name, family, ip, err)
		renderSaveError(w, err)
		return
	}
	h.renderIPBlock(w, r, name, famCap, frag, "Address removed")
}

// SaveIPv4Settings saves the per-interface IPv4 group settings: the
// forwarding leaf plus the DHCP-client and link-local autoconf presence
// containers, one patch from the IPv4 settings form.
// POST /configure/interfaces/{name}/ipv4/settings
func (h *ConfigureInterfacesHandler) SaveIPv4Settings(w http.ResponseWriter, r *http.Request) {
	h.saveIPSettings(w, r, "ietf-ip:ipv4", "IPv4", "iface-ipv4-block", map[string]string{
		"dhcp":     "infix-dhcp-client:dhcp",
		"autoconf": "infix-ip:autoconf",
	})
}

// SaveIPv6Settings is the IPv6 counterpart of SaveIPv4Settings. SLAAC lives at
// the standard ietf-ip "autoconf" container; DHCPv6 is the Infix augment.
// POST /configure/interfaces/{name}/ipv6/settings
func (h *ConfigureInterfacesHandler) SaveIPv6Settings(w http.ResponseWriter, r *http.Request) {
	h.saveIPSettings(w, r, "ietf-ip:ipv6", "IPv6", "iface-ipv6-block", map[string]string{
		"dhcp":  "infix-dhcpv6-client:dhcp",
		"slaac": "ietf-ip:autoconf",
	})
}

// saveIPSettings is the shared body of SaveIPv4Settings / SaveIPv6Settings.
// presenceMap maps form-field names (e.g. "dhcp") to their YANG presence
// container key (e.g. "infix-dhcp-client:dhcp"); each one is created when
// checked and removed otherwise.
func (h *ConfigureInterfacesHandler) saveIPSettings(w http.ResponseWriter, r *http.Request, container, family, fragName string, presenceMap map[string]string) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	base := ifaceTarget(name) + "/" + container

	forwarding := r.FormValue("forwarding") == "true"
	// The family container is merged nested inside its interface as a
	// single-element array: rousette rejects the bare-object form with
	// LY_EVALID once an augmented container (ietf-ip:ipv4) is nested inside.
	p := restconf.NewYangPatch(candidatePath).Merge(ifaceTarget(name), map[string]any{
		"ietf-interfaces:interface": []any{
			map[string]any{
				"name":    name,
				container: map[string]any{"forwarding": forwarding},
			},
		},
	})
	for field, child := range presenceMap {
		target := base + "/" + child
		if r.FormValue(field) == "true" {
			p.Merge(target, map[string]any{child: map[string]any{}})
		} else {
			p.Remove(target)
		}
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s %s settings: %v", name, family, err)
		renderSaveError(w, err)
		return
	}

	// Re-render just this interface's IP block from the fresh candidate so
	// confd-inferred values (the DHCP option list, etc.) appear in place,
	// without collapsing the page.  fragName empty → fall back to a toast
	// (e.g. families whose block fragment isn't wired up yet).
	if fragName != "" {
		h.renderIPBlock(w, r, name, family, fragName, family+" settings staged")
		return
	}
	renderSaved(w, family+" settings staged")
}

// renderIPBlock re-renders one interface's IPv4/IPv6 block fragment from the
// fresh candidate.  Falls back to a plain saved-toast if the interface or
// schema can't be read, so a save is never reported as failed just because
// the in-place refresh couldn't be built.
func (h *ConfigureInterfacesHandler) renderIPBlock(w http.ResponseWriter, r *http.Request, name, family, fragName, savedMsg string) {
	ifaces, err := h.fetchAllInterfaces(r.Context())
	if err != nil {
		renderSaved(w, savedMsg)
		return
	}
	rows := h.buildRows(ifaces, nil, nil)
	var row *cfgIfaceRow
	for i := range rows {
		if rows[i].Name == name {
			row = &rows[i]
			break
		}
	}
	if row == nil {
		renderSaved(w, savedMsg)
		return
	}
	if mgr := h.Schema.Manager(); mgr != nil {
		ifPath := ifSchemaPath
		ip4, ip6 := "/ietf-ip:ipv4", "/ietf-ip:ipv6"
		row.DHCPv4Options = schema.OptionsFor(mgr, ifPath+ip4+"/infix-dhcp-client:dhcp/option/id")
		row.DHCPv6Options = schema.OptionsFor(mgr, ifPath+ip6+"/infix-dhcpv6-client:dhcp/option/id")
		row.Desc = map[string]string{
			"ipv4-address":    schema.DescriptionOf(mgr, ifPath+ip4+"/address/ip"),
			"ipv4-dhcp":       schema.DescriptionOf(mgr, ifPath+ip4+"/infix-dhcp-client:dhcp"),
			"ipv4-autoconf":   schema.DescriptionOf(mgr, ifPath+ip4+"/infix-ip:autoconf"),
			"ipv4-forwarding": schema.DescriptionOf(mgr, ifPath+ip4+"/forwarding"),
			"ipv6-address":    schema.DescriptionOf(mgr, ifPath+ip6+"/address/ip"),
			"ipv6-dhcp":       schema.DescriptionOf(mgr, ifPath+ip6+"/infix-dhcpv6-client:dhcp"),
			"ipv6-slaac":      schema.DescriptionOf(mgr, ifPath+ip6+"/autoconf"),
			"ipv6-forwarding": schema.DescriptionOf(mgr, ifPath+ip6+"/forwarding"),
		}
	}
	row.JustSaved = true // expand the DHCP foldout to reveal inferred options
	row.SavedMsg = savedMsg
	// The block is swapped via outerHTML, so the confirmation is rendered into
	// the block footer (above) rather than chased by JS across the swap; the
	// log-only event just records it in the Configure activity panel.
	hxTrigger(w, "cfgLogged", savedMsg)
	if err := h.Template.ExecuteTemplate(w, fragName, row); err != nil {
		log.Printf("configure interfaces %s: render %s: %v", name, fragName, err)
	}
}

func (h *ConfigureInterfacesHandler) SaveIPv4DHCPSettings(w http.ResponseWriter, r *http.Request) {
	h.saveDHCPSettings(w, r, "ietf-ip:ipv4/infix-dhcp-client:dhcp", "client-id", "arping", "DHCP settings staged")
}

// saveDHCPSettings stages the DHCP client form, which always posts every
// field: an empty text field or an unticked box is a cleared setting.
func (h *ConfigureInterfacesHandler) saveDHCPSettings(w http.ResponseWriter, r *http.Request, node, text, flag, saved string) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	target := ifaceTarget(name) + "/" + node
	body := map[string]any{flag: r.FormValue(flag) == "true"}
	p := restconf.NewYangPatch(candidatePath)
	if v := strings.TrimSpace(r.FormValue(text)); v != "" {
		body[text] = v
	} else {
		p.Remove(target + "/" + text)
	}
	if v := strings.TrimSpace(r.FormValue("route-preference")); v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			renderSaveError(w, fmt.Errorf("route preference must be a whole number"))
			return
		}
		body["route-preference"] = n
	} else {
		p.Remove(target + "/route-preference")
	}
	module := node[strings.LastIndex(node, "/")+1:]
	p.Merge(target, map[string]any{module: body})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s %s: %v", name, node, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, saved)
}

func (h *ConfigureInterfacesHandler) addDHCPOption(w http.ResponseWriter, r *http.Request, ipPath, bodyKey string) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		renderSaveError(w, fmt.Errorf("option id is required"))
		return
	}
	entry := map[string]any{"id": id}
	if v := strings.TrimSpace(r.FormValue("value")); v != "" {
		entry["value"] = v
	}
	path := ifacePath(name) + "/" + ipPath + "/option=" + restconf.EscapeKey(id)
	if err := h.RC.Put(r.Context(), path, map[string]any{bodyKey: []map[string]any{entry}}); err != nil {
		log.Printf("configure interfaces dhcp option add %q/%q: %v", name, id, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Option added", "/configure/interfaces")
}

func (h *ConfigureInterfacesHandler) deleteDHCPOption(w http.ResponseWriter, r *http.Request, ipPath string) {
	name := r.PathValue("name")
	id := r.PathValue("id")
	path := ifacePath(name) + "/" + ipPath + "/option=" + restconf.EscapeKey(id)
	if err := h.RC.Delete(r.Context(), path); err != nil {
		log.Printf("configure interfaces dhcp option delete %q/%q: %v", name, id, err)
		renderSaveError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ConfigureInterfacesHandler) AddIPv4DHCPOption(w http.ResponseWriter, r *http.Request) {
	h.addDHCPOption(w, r, "ietf-ip:ipv4/infix-dhcp-client:dhcp", "infix-dhcp-client:option")
}

func (h *ConfigureInterfacesHandler) DeleteIPv4DHCPOption(w http.ResponseWriter, r *http.Request) {
	h.deleteDHCPOption(w, r, "ietf-ip:ipv4/infix-dhcp-client:dhcp")
}

func (h *ConfigureInterfacesHandler) SaveIPv6DHCPSettings(w http.ResponseWriter, r *http.Request) {
	h.saveDHCPSettings(w, r, "ietf-ip:ipv6/infix-dhcpv6-client:dhcp", "duid", "information-only", "DHCPv6 settings staged")
}

func (h *ConfigureInterfacesHandler) AddIPv6DHCPOption(w http.ResponseWriter, r *http.Request) {
	h.addDHCPOption(w, r, "ietf-ip:ipv6/infix-dhcpv6-client:dhcp", "infix-dhcpv6-client:option")
}

func (h *ConfigureInterfacesHandler) DeleteIPv6DHCPOption(w http.ResponseWriter, r *http.Request) {
	h.deleteDHCPOption(w, r, "ietf-ip:ipv6/infix-dhcpv6-client:dhcp")
}

func typeSlug(yangType string) string {
	s := schema.StripModulePrefix(yangType)
	// Normalise iana-if-type identities to infix slugs where relevant.
	switch s {
	case "bridge":
		return "bridge"
	case "ieee8023adLag":
		return "lag"
	case "ethernetCsmacd":
		return "ethernet"
	case "l2vlan":
		return "vlan"
	case "softwareLoopback":
		return "loopback"
	}
	return s
}

func typeOrder(slug string) int {
	switch slug {
	case "bridge":
		return 0
	case "lag":
		return 1
	case "ethernet":
		return 2
	case "vlan":
		return 3
	default:
		return 4
	}
}

// ifaceTypeOption is one option in the Add Interface modal's type pulldown.
type ifaceTypeOption struct {
	Slug  string
	Value string // YANG-qualified identity, e.g. "infix-if-type:bridge"
	Label string
}

// symKeyEntry is one option in the wizard's WiFi PSK picker. Value is
// the decoded cleartext (decoded from the keystore's base64-encoded
// cleartext-symmetric-key) so the Edit affordance can pre-fill the
// passphrase input. Empty when the key isn't printable ASCII (e.g. a
// raw octet-string secret).
type symKeyEntry struct {
	Name  string
	Value string
}

// wifiRadioOption is one entry in the wizard's WiFi radio picker. APReady
// reflects the YANG must-clauses that require band+channel+country-code on
// the radio component before an access-point interface can be attached.
// Country/Band/Channel are surfaced as data-* attributes so the Edit
// affordance can pre-fill the inline form from the currently-selected
// option.
type wifiRadioOption struct {
	Name    string
	Label   string // e.g. "phy0 — 5GHz ch36 SE"
	Country string
	Band    string
	Channel string
	APReady bool
}

// buildIfaceTypeList returns all identities derived from
// infix-if-type:infix-interface-type for the Add Interface modal's
// pulldown. Sorted by typeOrder then alphabetical. Includes types whose
// Create path is not yet implemented (gre, gretap, vxlan, wireguard,
// wifi, …) — the modal's "unsupported" panel handles those by pointing
// the user at the Edit-all YANG tree.
// buildWifiRadioOptions filters detected hardware components down to
// configured WiFi radios (class=wifi with a wifi-radio container present
// in running config) and returns picker entries with a label that hints
// at band/channel/country. APReady reflects the YANG must-clauses on
// access-point — band and channel set on the radio and the box-wide
// country code set to something other than "00" (the world regulatory
// domain is rejected for AP mode).
func buildWifiRadioOptions(comps []hwComponentJSON, country string) []wifiRadioOption {
	var out []wifiRadioOption
	for _, c := range comps {
		if shortClass(c.Class) != classWiFi || c.WiFiRadio == nil {
			continue
		}
		ch := wifiChannelString(c.WiFiRadio.Channel)
		opt := wifiRadioOption{
			Name:    c.Name,
			Country: country,
			Band:    c.WiFiRadio.Band,
			Channel: ch,
		}
		var bits []string
		if opt.Band != "" {
			bits = append(bits, opt.Band)
		}
		if ch != "" {
			bits = append(bits, "ch"+ch)
		}
		if opt.Country != "" {
			bits = append(bits, opt.Country)
		}
		if len(bits) > 0 {
			opt.Label = c.Name + " — " + strings.Join(bits, " ")
		} else {
			opt.Label = c.Name
		}
		opt.APReady = opt.Band != "" && ch != "" && opt.Country != "" && opt.Country != "00"
		out = append(out, opt)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// descOr returns the YANG description at path, falling back to the
// given literal when the schema lookup returns an empty string (which
// today happens for any leaf reached through an infix-interfaces:*
// augment — goyang doesn't currently traverse the augment into the
// ietf-interfaces:interface Entry tree).
func descOr(mgr *schema.Manager, path, fallback string) string {
	if d := schema.DescriptionOf(mgr, path); d != "" {
		return d
	}
	return fallback
}

func buildIfaceTypeList(mgr *schema.Manager) []ifaceTypeOption {
	names := mgr.IdentitiesOf("infix-interface-type")
	opts := make([]ifaceTypeOption, 0, len(names))
	for _, name := range names {
		if name == "loopback" || name == "other" {
			continue // the device makes these itself, they cannot be added
		}
		opts = append(opts, ifaceTypeOption{
			Slug:  name,
			Value: ifTypePrefix + name,
			Label: name,
		})
	}
	sort.SliceStable(opts, func(i, j int) bool {
		oa, ob := typeOrder(opts[i].Slug), typeOrder(opts[j].Slug)
		if oa != ob {
			return oa < ob
		}
		return opts[i].Slug < opts[j].Slug
	})
	return opts
}

// buildWizardNames precomputes the next-free name suggestion for every
// type whose name has a natural numeric prefix. The veth peer suggestion
// lives under key "veth-peer" so callers see a single uniform map.
// Ethernet is intentionally absent — its name comes from the datalist
// of unconfigured interfaces, not a numeric prefix.
func buildWizardNames(taken map[string]bool) map[string]string {
	vethA, vethB := nextFreeVethPair(taken)
	return map[string]string{
		"bridge":    nextFreeName("br", taken),
		"lag":       nextFreeName("lag", taken),
		"vlan":      nextFreeName("vlan", taken),
		"dummy":     nextFreeName("dummy", taken),
		"veth":      vethA,
		"veth-peer": vethB,
		"wireguard": nextFreeName("wg", taken),
		"gre":       nextFreeName("gre", taken),
		"gretap":    nextFreeName("gretap", taken),
		"vxlan":     nextFreeName("vxlan", taken),
		"wifi":      nextFreeName("wifi", taken),
		"pppoe":     nextFreeName("ppp", taken),
		"modem":     nextFreeName("wwan", taken),
	}
}

// nextFreeName returns the smallest N (starting at 0) where <prefix><N>
// is not in `taken`. Used by the wizard to pre-fill the Name field with
// a sensible default.
func nextFreeName(prefix string, taken map[string]bool) string {
	for i := 0; i < 1000; i++ {
		name := fmt.Sprintf("%s%d", prefix, i)
		if !taken[name] {
			return name
		}
	}
	return prefix + "0"
}

// nextFreeVethPair returns (veth<N>a, veth<N>b) for the smallest N where
// neither side is taken. Matches the user's preferred a/b suffix
// convention for VETH pairs.
func nextFreeVethPair(taken map[string]bool) (string, string) {
	for i := 0; i < 1000; i++ {
		a := fmt.Sprintf("veth%da", i)
		b := fmt.Sprintf("veth%db", i)
		if !taken[a] && !taken[b] {
			return a, b
		}
	}
	return "veth0a", "veth0b"
}

func addrSummary(iface ifaceJSON) string {
	var addrs []string
	if iface.IPv4 != nil {
		for _, a := range iface.IPv4.Address {
			addrs = append(addrs, fmt.Sprintf("%s/%d", a.IP, int(a.PrefixLength)))
		}
	}
	if iface.IPv6 != nil {
		for _, a := range iface.IPv6.Address {
			addrs = append(addrs, fmt.Sprintf("%s/%d", a.IP, int(a.PrefixLength)))
		}
	}
	switch len(addrs) {
	case 0:
		return ""
	case 1:
		return addrs[0]
	default:
		return fmt.Sprintf("%d addresses", len(addrs))
	}
}

// configSummary builds the type-aware overview pills for an interface in the
// Configure list. It mirrors the Status > Interfaces "Data" column but is
// slanted to configured intent rather than operational result: each role
// contributes the properties worth seeing without unfolding the row — IP
// acquisition (DHCP, SLAAC, zeroconf) for L3 interfaces, the tag id for VLANs,
// the radio mode for WiFi, and 802.1Q for VLAN-filtering bridges. Static
// addresses are rendered separately via AddrSummary.
func configSummary(row *cfgIfaceRow) []string {
	var tags []string

	if row.IsVlan && row.Vlan != nil {
		tags = append(tags, fmt.Sprintf("vid %d", row.Vlan.ID))
	}
	if row.IsWifi && row.WifiMode != "" {
		tags = append(tags, row.WifiMode)
		if ap := row.WiFi.AccessPoint; ap != nil && wifiRoamingSummary(ap.Roaming) != "" {
			tags = append(tags, "roaming")
		}
	}
	if row.IsBridge && row.BridgeIs8021Q {
		tags = append(tags, "802.1Q")
	}
	if row.HasIP {
		if row.DHCPv4Enabled {
			tags = append(tags, "DHCPv4")
		}
		if row.IPv4 != nil && row.IPv4.Autoconf != nil {
			tags = append(tags, "Zeroconf")
		}
		if row.DHCPv6Enabled {
			tags = append(tags, "DHCPv6")
		}
		if row.IPv6 != nil && row.IPv6.SLAACv6 != nil {
			tags = append(tags, "SLAAC")
		}
	}

	return tags
}
