// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

// RESTCONF JSON structures for ietf-interfaces:interfaces.

type interfacesWrapper struct {
	Interfaces struct {
		Interface []ifaceJSON `json:"interface"`
	} `json:"ietf-interfaces:interfaces"`
}

type ifaceJSON struct {
	Name              string             `json:"name"`
	Description       string             `json:"description"`
	Type              string             `json:"type"`
	Enabled           *bool              `json:"enabled"`
	OperStatus        string             `json:"oper-status"`
	LastChange        string             `json:"last-change"`
	HigherLayerIf     []string           `json:"higher-layer-if"`
	LowerLayerIf      []string           `json:"lower-layer-if"`
	PhysAddress       string             `json:"phys-address"`
	CustomPhysAddress *customPhysAddress `json:"infix-interfaces:custom-phys-address"`
	IfIndex           int                `json:"if-index"`
	// Operational link rate from ietf-interfaces (yang:gauge64 bits/s).
	// The same-named leaf inside the ethernet container is obsolete.
	Speed      yangInt64       `json:"speed"`
	IPv4       *ipCfg          `json:"ietf-ip:ipv4"`
	IPv6       *ipCfg          `json:"ietf-ip:ipv6"`
	Statistics *ifaceStats     `json:"statistics"`
	Ethernet   *ethernetJSON   `json:"ieee802-ethernet-interface:ethernet"`
	Bridge     *bridgeCfgJSON  `json:"infix-interfaces:bridge"`
	BridgePort *bridgePortJSON `json:"infix-interfaces:bridge-port"`
	Lag        *lagCfgJSON     `json:"infix-interfaces:lag"`
	LagPort    *lagPortCfgJSON `json:"infix-interfaces:lag-port"`
	Vlan       *vlanCfgJSON    `json:"infix-interfaces:vlan"`
	WiFi       *wifiJSON       `json:"infix-interfaces:wifi"`
	WireGuard  *wireGuardJSON  `json:"infix-interfaces:wireguard"`
	Wwan       *wwanJSON       `json:"infix-interfaces:wwan"`
	QoS        *qosIfaceJSON   `json:"infix-interfaces:qos"`
	CBSA       *cbsaJSON       `json:"ieee802-dot1dc-cbsa-if:cbsa"`
	Gates      *gatesJSON      `json:"ieee802-dot1dc-sched-if:gate-parameter-table"`
}

// qosIfaceJSON mirrors infix-interfaces:qos.  In configuration the port
// holds either a profile reference or the inline ingress and egress
// containers, a YANG choice; operational data carries the profile the
// port runs as active-profile, the settings read back from the port,
// the egress shaper in effect and the capabilities.
type qosIfaceJSON struct {
	Profile       string          `json:"profile"`
	ActiveProfile string          `json:"active-profile"`
	Ingress       *qosIngressJSON `json:"ingress"`
	Egress        *qosEgressJSON  `json:"egress"`
	Shaper        *qosShaperJSON  `json:"egress-shaper"`
	Capabilities  *qosCapsJSON    `json:"capabilities"`
}

type qosShaperJSON struct {
	Rate  yangInt64 `json:"rate"`
	Burst int       `json:"burst"`
}

type qosCapsJSON struct {
	MaxTrafficClasses   int      `json:"max-traffic-classes"`
	Offload             []string `json:"offload"`
	SupportedTrustOrder []string `json:"supported-trust-order"`
}

// Custom reports a port configured inline, without a profile.  The
// candidate holds the inline containers even when nothing is set in
// them, so it is what they hold that counts.
func (q *qosIfaceJSON) Custom() bool {
	return q != nil && q.Profile == "" && (holdsData(q.Ingress) || holdsData(q.Egress))
}

// holdsData reports whether v, encoded as JSON, has a value anywhere
// below its containers.
func holdsData(v any) bool {
	b, _ := json.Marshal(v)
	var tree any
	json.Unmarshal(b, &tree) //nolint:errcheck
	return holdsValue(tree)
}

func holdsValue(n any) bool {
	switch n := n.(type) {
	case nil:
		return false
	case map[string]any:
		for _, c := range n {
			if holdsValue(c) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

// IEEE 802.1DC per-port shaper and gate tables.  The admin leaves are
// what the candidate holds, the oper ones what the port runs.
type cbsaJSON struct {
	Table []cbsaEntryJSON `json:"cbsa-parameter-table"`
}

type cbsaEntryJSON struct {
	TrafficClass   int       `json:"traffic-class"`
	AdminIdleSlope yangInt64 `json:"admin-idle-slope,omitempty"`
	OperIdleSlope  yangInt64 `json:"oper-idle-slope,omitempty"`
}

type gatesJSON struct {
	GateEnabled    *bool         `json:"gate-enabled,omitempty"`
	AdminCycleTime *rationalJSON `json:"admin-cycle-time,omitempty"`
	AdminBaseTime  *ptpTimeJSON  `json:"admin-base-time,omitempty"`
	AdminList      *gateListJSON `json:"admin-control-list,omitempty"`
	AdminExtension int64         `json:"admin-cycle-time-extension,omitempty"`
	QueueMaxSDU    []maxSDUJSON  `json:"queue-max-sdu-table,omitempty"`
	OperCycleTime  *rationalJSON `json:"oper-cycle-time,omitempty"`
	OperBaseTime   *ptpTimeJSON  `json:"oper-base-time,omitempty"`
	OperList       *gateListJSON `json:"oper-control-list,omitempty"`
	ConfigPending  bool          `json:"config-pending,omitempty"`
}

type rationalJSON struct {
	Numerator   int64 `json:"numerator"`
	Denominator int64 `json:"denominator"`
}

type ptpTimeJSON struct {
	Seconds     yangInt64 `json:"seconds"`
	Nanoseconds int       `json:"nanoseconds"`
}

type gateListJSON struct {
	Entries []gateEntryJSON `json:"gate-control-entry"`
}

type gateEntryJSON struct {
	Index         int    `json:"index"`
	OperationName string `json:"operation-name"`
	GateStates    int    `json:"gate-states-value"`
	TimeInterval  int64  `json:"time-interval-value"`
}

type maxSDUJSON struct {
	TrafficClass int `json:"traffic-class"`
	QueueMaxSDU  int `json:"queue-max-sdu"`
}

// customPhysAddress mirrors infix-interfaces:custom-phys-address. Only the
// static-MAC case is exposed in the WebUI; chassis-derived addresses are
// uncommon and editable from the Advanced YANG tree.
type customPhysAddress struct {
	Static string `json:"static"`
}

type vlanCfgJSON struct {
	ID           int    `json:"id"`
	TagType      string `json:"tag-type"`
	LowerLayerIf string `json:"lower-layer-if"`
}

type bridgePortJSON struct {
	Bridge    string           `json:"bridge"`
	PVID      *int             `json:"pvid"`
	Flood     *bridgePortFlood `json:"flood"`
	Multicast *bridgePortMcast `json:"multicast"`
	STP       *struct {
		CIST *struct {
			State string `json:"state"`
		} `json:"cist"`
	} `json:"stp"`
}

type bridgePortFlood struct {
	Broadcast *bool `json:"broadcast"`
	Unicast   *bool `json:"unicast"`
	Multicast *bool `json:"multicast"`
}

type bridgePortMcast struct {
	FastLeave *bool  `json:"fast-leave"`
	Router    string `json:"router"`
}

type wifiJSON struct {
	Radio       string           `json:"radio"`
	AccessPoint *wifiAPJSON      `json:"access-point"`
	Station     *wifiStationJSON `json:"station"`
	MeshPoint   *wifiMeshJSON    `json:"mesh-point"`
	WDSLink     *wifiWDSJSON     `json:"wds-link"`
}

// wifiWDSJSON mirrors the wds-link container: a 4-address station bound
// to this port of a local access point.
type wifiWDSJSON struct {
	AccessPoint    string `json:"access-point"`
	PeerAddress    string `json:"peer-address"`
	Connected      *bool  `json:"connected"`
	SignalStrength *int   `json:"signal-strength"`
	RxSpeed        int    `json:"rx-speed"`
	TxSpeed        int    `json:"tx-speed"`
}

type wifiAPJSON struct {
	SSID     string           `json:"ssid"`
	Hidden   *bool            `json:"hidden"`
	Isolate  *bool            `json:"client-isolation"`
	Security *wifiSecJSON     `json:"security"`
	Roaming  *wifiRoamingJSON `json:"roaming"`
	Stations struct {
		Station []wifiStaJSON `json:"station"`
	} `json:"stations"`
}

// wifiRoamingJSON mirrors access-point/roaming. dot11k/r/v are presence
// containers, so a non-nil pointer means "enabled" even when the object
// is empty.
type wifiRoamingJSON struct {
	Dot11k *struct{}       `json:"dot11k"`
	Dot11r *wifiDot11rJSON `json:"dot11r"`
	Dot11v *wifiDot11vJSON `json:"dot11v"`
	OKC    *bool           `json:"okc"`
}

type wifiDot11rJSON struct {
	KeyHolderSecret string `json:"key-holder-secret"`
	MobilityDomain  string `json:"mobility-domain"`
	NASIdentifier   string `json:"nas-identifier"`
}

type wifiDot11vJSON struct {
	BandSteering *bool `json:"band-steering"`
}

// wifiMeshJSON mirrors the 802.11s mesh-point container. Peers reuse the
// station shape since the YANG leaves are identical.
type wifiMeshJSON struct {
	MeshID     string           `json:"mesh-id"`
	Forwarding *bool            `json:"forwarding"`
	Security   *wifiMeshSecJSON `json:"security"`
	Peers      struct {
		Peer []wifiStaJSON `json:"peer"`
	} `json:"peers"`
}

type wifiMeshSecJSON struct {
	Secret string `json:"secret"`
}

type wifiSecJSON struct {
	Mode   string `json:"mode"`
	Secret string `json:"secret"`
}

type wifiStaJSON struct {
	MACAddress     string    `json:"mac-address"`
	Standard       string    `json:"standard"`
	SignalStrength *int      `json:"signal-strength"`
	ConnectedTime  yangInt64 `json:"connected-time"`
	RxPackets      yangInt64 `json:"rx-packets"`
	TxPackets      yangInt64 `json:"tx-packets"`
	RxBytes        yangInt64 `json:"rx-bytes"`
	TxBytes        yangInt64 `json:"tx-bytes"`
	RxSpeed        yangInt64 `json:"rx-speed"`
	TxSpeed        yangInt64 `json:"tx-speed"`
}

type wifiStationJSON struct {
	SSID           string       `json:"ssid"`
	BSSID          string       `json:"bssid"`
	Standard       string       `json:"standard"`
	Security       *wifiSecJSON `json:"security"`
	WDS            bool         `json:"wds"`
	SignalStrength *int         `json:"signal-strength"`
	RxSpeed        yangInt64    `json:"rx-speed"`
	TxSpeed        yangInt64    `json:"tx-speed"`
}

// WiFi network scan, the output of the infix-hardware scan action on a
// radio: one entry per access point heard.

type wifiNetworkJSON struct {
	BSSID          string   `json:"bssid"`
	SSID           string   `json:"ssid"`
	Frequency      int      `json:"frequency"`
	Channel        int      `json:"channel"`
	SignalStrength *int     `json:"signal-strength"`
	Encryption     []string `json:"encryption"`
}

// WiFi channel survey, the output of the infix-hardware channel-survey
// action on a radio.

type surveyChanJSON struct {
	Frequency    int      `json:"frequency"`
	InUse        yangBool `json:"in-use"`
	Noise        int      `json:"noise"`
	ActiveTime   int      `json:"active-time"`
	BusyTime     int      `json:"busy-time"`
	ReceiveTime  int      `json:"receive-time"`
	TransmitTime int      `json:"transmit-time"`
}

type wireGuardJSON struct {
	ListenPort *uint16          `json:"listen-port,omitempty"`
	PrivateKey string           `json:"private-key,omitempty"`
	Peers      []wgPeersCfgJSON `json:"peers,omitempty"`
	PeerStatus *struct {
		Peer []wgPeerJSON `json:"peer"`
	} `json:"peer-status"`
}

// wgPeersCfgJSON is the configuration shared by the peers of one public
// key bag.
type wgPeersCfgJSON struct {
	PublicKeyBag        string   `json:"public-key-bag"`
	Endpoint            string   `json:"endpoint,omitempty"`
	EndpointPort        *uint16  `json:"endpoint-port,omitempty"`
	AllowedIPs          []string `json:"allowed-ips,omitempty"`
	PersistentKeepalive *uint16  `json:"persistent-keepalive,omitempty"`
	PresharedKey        string   `json:"preshared-key,omitempty"`
	Peer                []struct {
		PublicKey string `json:"public-key"`
	} `json:"peer,omitempty"`
}

type wgPeerJSON struct {
	PublicKey        string `json:"public-key"`
	ConnectionStatus string `json:"connection-status"`
	EndpointAddress  string `json:"endpoint-address"`
	EndpointPort     int    `json:"endpoint-port"`
	LatestHandshake  string `json:"latest-handshake"`
	Transfer         *struct {
		TxBytes yangInt64 `json:"tx-bytes"`
		RxBytes yangInt64 `json:"rx-bytes"`
	} `json:"transfer"`
}

type dhcpOptionJSON struct {
	ID    string `json:"id"`
	Value string `json:"value,omitempty"`
	Hex   string `json:"hex,omitempty"`
}

type dhcpv4CfgJSON struct {
	ClientID        string           `json:"client-id,omitempty"`
	Arping          *bool            `json:"arping,omitempty"`
	RoutePreference *uint32          `json:"route-preference,omitempty"`
	Options         []dhcpOptionJSON `json:"option,omitempty"`
	Lease           *dhcpLeaseJSON   `json:"lease,omitempty"`
}

type dhcpv6CfgJSON struct {
	DUID            string           `json:"duid,omitempty"`
	InformationOnly *bool            `json:"information-only,omitempty"`
	RoutePreference *uint32          `json:"route-preference,omitempty"`
	Options         []dhcpOptionJSON `json:"option,omitempty"`
	Lease           *dhcpLeaseJSON   `json:"lease,omitempty"`
}

// dhcpLeaseJSON is the operational lease of a DHCP or DHCPv6 client.
type dhcpLeaseJSON struct {
	State     string   `json:"state"`
	Server    string   `json:"server"`
	LeaseTime uint32   `json:"lease-time"`
	Acquired  string   `json:"acquired"`
	Renewed   string   `json:"renewed"`
	Expires   string   `json:"expires"`
	Updated   string   `json:"updated"`
	Router    []string `json:"router"`
	DNS       []string `json:"dns-server"`
	Search    []string `json:"search"`
	NTP       []string `json:"ntp-server"`
	Hostname  string   `json:"hostname"`
	Prefixes  []struct {
		Prefix     string `json:"prefix"`
		ValidUntil string `json:"valid-until"`
	} `json:"delegated-prefix"`
}

type ipCfg struct {
	Address    []ipAddr       `json:"address"`
	MTU        int            `json:"mtu"`
	Forwarding bool           `json:"forwarding"`
	DHCP       *dhcpv4CfgJSON `json:"infix-dhcp-client:dhcp"`
	Autoconf   *struct{}      `json:"infix-ip:autoconf"`
	SLAACv6    *struct{}      `json:"autoconf"`
	DHCPv6     *dhcpv6CfgJSON `json:"infix-dhcpv6-client:dhcp"`
}

type ipAddr struct {
	IP           string    `json:"ip"`
	PrefixLength yangInt64 `json:"prefix-length"`
	Origin       string    `json:"origin"`
}

// ifaceStats are the interface counters, a nil counter is one the
// device does not report.
type ifaceStats struct {
	InOctets         yangInt64  `json:"in-octets"`
	OutOctets        yangInt64  `json:"out-octets"`
	InUnicastPkts    *yangInt64 `json:"in-unicast-pkts"`
	InBroadcastPkts  *yangInt64 `json:"in-broadcast-pkts"`
	InMulticastPkts  *yangInt64 `json:"in-multicast-pkts"`
	InDiscards       *yangInt64 `json:"in-discards"`
	InErrors         *yangInt64 `json:"in-errors"`
	OutUnicastPkts   *yangInt64 `json:"out-unicast-pkts"`
	OutBroadcastPkts *yangInt64 `json:"out-broadcast-pkts"`
	OutMulticastPkts *yangInt64 `json:"out-multicast-pkts"`
	OutDiscards      *yangInt64 `json:"out-discards"`
	OutErrors        *yangInt64 `json:"out-errors"`
}

type ethernetJSON struct {
	Duplex        string   `json:"duplex"`
	PhyType       string   `json:"phy-type"`
	PMDType       string   `json:"pmd-type"`
	SupportedPMDs []string `json:"infix-ethernet-interface:supported-pmd-types"`
	// *bool because the YANG model uses absent as the Auto-MDIX signal —
	// collapsing nil and false here would lose the tri-state.
	MDIX            *bool `json:"infix-ethernet-interface:mdi-x"`
	AutoNegotiation *struct {
		Enable         *bool    `json:"enable"`
		AdvertisedPMDs []string `json:"infix-ethernet-interface:advertised-pmd-types"`
	} `json:"auto-negotiation"`
}

// ethFrameStats is the output of the get-statistics action on an
// Ethernet port, the IEEE 802.3 frame counters.
type ethFrameStats struct {
	InTotalFrames      yangInt64 `json:"in-total-frames"`
	InFrames           yangInt64 `json:"in-frames"`
	InMulticastFrames  yangInt64 `json:"in-multicast-frames"`
	InBroadcastFrames  yangInt64 `json:"in-broadcast-frames"`
	InErrorFCS         yangInt64 `json:"in-error-fcs-frames"`
	InErrorUndersize   yangInt64 `json:"in-error-undersize-frames"`
	InErrorOversize    yangInt64 `json:"in-error-oversize-frames"`
	InErrorMACInternal yangInt64 `json:"in-error-mac-internal-frames"`
	InGoodOctets       yangInt64 `json:"in-good-octets"`
	OutFrames          yangInt64 `json:"out-frames"`
	OutMulticastFrames yangInt64 `json:"out-multicast-frames"`
	OutBroadcastFrames yangInt64 `json:"out-broadcast-frames"`
	OutGoodOctets      yangInt64 `json:"out-good-octets"`
}

// Template data structures.

type interfacesData struct {
	PageData
	Interfaces []ifaceEntry
	Error      string
}

type ifaceEntry struct {
	HasMembers   bool   // is a bridge/LAG master with child ports
	IsMember     bool   // is a bridge port or LAG member
	IsLastMember bool   // is the last child in its group
	Forwarding   bool   // IP forwarding enabled (⇅ flag)
	GroupID      string // bridge/LAG name — set on parent and all its members
	Name         string
	Type         string
	Status       string
	StatusUp     bool
	PhysAddr     string
	Addresses    []addrEntry
	Detail       string // extra info: wifi AP, wireguard peers, etc.
	Link         string // ethernet speed + duplex e.g. "1 Gbps full"; empty for non-ethernet
	RxBytes      string
	TxBytes      string
}

type addrEntry struct {
	Address string
	Origin  string
}

// dhcpLease is one client's lease on the interface detail page.
type dhcpLease struct {
	Title string
	Rows  []dhcpLeaseRow
}

// dhcpLeaseRow names its schema description with Key, see fieldDescriptions.
type dhcpLeaseRow struct {
	Label string
	Key   string
	Value string
}

// InterfacesHandler serves the interfaces pages.
type InterfacesHandler struct {
	Template         *template.Template
	DetailTemplate   *template.Template
	CountersTemplate *template.Template
	RC               *restconf.Client
	Schema           *schema.Cache
}

// Overview renders the interfaces page (GET /interfaces).
func (h *InterfacesHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := interfacesData{
		PageData: newPageData(w, r, "interfaces", "Interfaces"),
	}

	var (
		ifaces interfacesWrapper
		ri     struct {
			Routing struct {
				Interfaces struct {
					Interface []string `json:"interface"`
				} `json:"interfaces"`
			} `json:"ietf-routing:routing"`
		}
		ifaceErr error
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		ifaceErr = h.RC.Get(r.Context(), "/data/ietf-interfaces:interfaces", &ifaces)
	}()
	go func() {
		defer wg.Done()
		// Best-effort: ignore errors (routing may not be configured).
		// Fetch the full routing object — the /interfaces sub-path returns empty
		// on Infix even when the data is present in the parent resource.
		h.RC.Get(r.Context(), "/data/ietf-routing:routing", &ri) //nolint:errcheck
	}()
	wg.Wait()

	if ifaceErr != nil {
		log.Printf("restconf interfaces: %v", ifaceErr)
		data.Error = "Could not fetch interface information"
	} else {
		fwdSet := make(map[string]bool, len(ri.Routing.Interfaces.Interface))
		for _, name := range ri.Routing.Interfaces.Interface {
			fwdSet[name] = true
		}
		data.Interfaces = buildIfaceList(ifaces.Interfaces.Interface, fwdSet)
	}

	tmplName := "interfaces.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

const (
	ifTypeEthernet = "ethernet"
	ifTypeLoopback = "loopback"
	ifTypePrefix   = "infix-if-type:" // YANG module prefix for short-slug identities
)

// prettyIfType converts a YANG interface type identity to the display
// name used by the Infix CLI (cli_pretty).
func prettyIfType(full string) string {
	pretty := map[string]string{
		"bridge":           "bridge",
		"dummy":            "dummy",
		"ethernet":         "ethernet",
		"gre":              "gre",
		"gretap":           "gretap",
		"vxlan":            "vxlan",
		"wireguard":        "wireguard",
		"lag":              "lag",
		"loopback":         "loopback",
		"veth":             "veth",
		"vlan":             "vlan",
		"wifi":             "wifi",
		"other":            "other",
		"ethernetCsmacd":   "ethernet",
		"softwareLoopback": "loopback",
		"l2vlan":           "vlan",
		"ieee8023adLag":    "lag",
		"ieee80211":        "wifi",
		"ilan":             "veth",
	}

	if i := strings.LastIndex(full, ":"); i >= 0 {
		full = full[i+1:]
	}
	if name, ok := pretty[full]; ok {
		return name
	}
	return full
}

// buildIfaceList converts raw RESTCONF interface data into a flat,
// hierarchically ordered display list. Bridge/LAG members are grouped
// under their parent. fwdSet contains the names of interfaces with IP
// forwarding enabled (the ⇅ flag).
func buildIfaceList(raw []ifaceJSON, fwdSet map[string]bool) []ifaceEntry {
	byName := map[string]*ifaceJSON{}
	children := map[string][]string{}
	childSet := map[string]bool{}

	for i := range raw {
		iface := &raw[i]
		byName[iface.Name] = iface
		if iface.BridgePort != nil && iface.BridgePort.Bridge != "" {
			parent := iface.BridgePort.Bridge
			children[parent] = append(children[parent], iface.Name)
			childSet[iface.Name] = true
		}
	}

	// Collect top-level interfaces (not bridge/LAG members) and sort them:
	// loopback first, then alphabetically.
	var topLevel []ifaceJSON
	for _, iface := range raw {
		if !childSet[iface.Name] {
			topLevel = append(topLevel, iface)
		}
	}
	sort.Slice(topLevel, func(i, j int) bool {
		li := prettyIfType(topLevel[i].Type) == ifTypeLoopback
		lj := prettyIfType(topLevel[j].Type) == ifTypeLoopback
		if li != lj {
			return li
		}
		return topLevel[i].Name < topLevel[j].Name
	})

	// Sort children of each bridge/LAG alphabetically.
	for parent := range children {
		sort.Strings(children[parent])
	}

	var result []ifaceEntry

	for _, iface := range topLevel {
		e := makeIfaceEntry(iface, fwdSet)
		members := children[iface.Name]
		e.HasMembers = len(members) > 0
		if e.HasMembers {
			e.GroupID = iface.Name
		}
		result = append(result, e)

		for i, childName := range members {
			child, ok := byName[childName]
			if !ok {
				continue
			}
			me := makeIfaceEntry(*child, fwdSet)
			me.IsMember = true
			me.IsLastMember = i == len(members)-1
			me.GroupID = iface.Name
			if child.OperStatus == "up" && child.BridgePort != nil && child.BridgePort.STP != nil &&
				child.BridgePort.STP.CIST != nil && child.BridgePort.STP.CIST.State != "" {
				me.Status = child.BridgePort.STP.CIST.State
				me.StatusUp = me.Status == "forwarding"
			}
			result = append(result, me)
		}
	}

	return result
}

func makeIfaceEntry(iface ifaceJSON, fwdSet map[string]bool) ifaceEntry {
	e := ifaceEntry{
		Forwarding: fwdSet[iface.Name],
		Name:       iface.Name,
		Type:       prettyIfType(iface.Type),
		Status:     iface.OperStatus,
		StatusUp:   iface.OperStatus == "up",
		PhysAddr:   iface.PhysAddress,
	}

	if prettyIfType(iface.Type) == ifTypeEthernet {
		duplex := ""
		if iface.Ethernet != nil {
			duplex = iface.Ethernet.Duplex
		}
		e.Link = formatEthernetLink(uint64(iface.Speed), duplex)
	}

	if iface.Statistics != nil {
		e.RxBytes = humanBytes(int64(iface.Statistics.InOctets))
		e.TxBytes = humanBytes(int64(iface.Statistics.OutOctets))
	}

	if iface.IPv4 != nil {
		for _, a := range iface.IPv4.Address {
			e.Addresses = append(e.Addresses, addrEntry{
				Address: fmt.Sprintf("%s/%d", a.IP, int(a.PrefixLength)),
				Origin:  a.Origin,
			})
		}
	}
	if iface.IPv6 != nil {
		for _, a := range iface.IPv6.Address {
			e.Addresses = append(e.Addresses, addrEntry{
				Address: fmt.Sprintf("%s/%d", a.IP, int(a.PrefixLength)),
				Origin:  a.Origin,
			})
		}
	}

	if v := iface.Vlan; v != nil {
		if v.LowerLayerIf != "" {
			e.Detail = fmt.Sprintf("vid %d (%s)", v.ID, v.LowerLayerIf)
		} else {
			e.Detail = fmt.Sprintf("vid %d", v.ID)
		}
	}

	if iface.WiFi != nil {
		if ap := iface.WiFi.AccessPoint; ap != nil {
			n := len(ap.Stations.Station)
			e.Detail = fmt.Sprintf("AP, ssid: %s, stations: %d", ap.SSID, n)
		} else if st := iface.WiFi.Station; st != nil {
			e.Detail = fmt.Sprintf("Station, ssid: %s", st.SSID)
		} else if mp := iface.WiFi.MeshPoint; mp != nil {
			n := len(mp.Peers.Peer)
			e.Detail = fmt.Sprintf("Mesh, mesh-id: %s, peers: %d", mp.MeshID, n)
		} else if wds := iface.WiFi.WDSLink; wds != nil {
			if wds.Connected != nil && *wds.Connected {
				e.Detail = "WDS, connected"
			} else {
				e.Detail = "WDS, not connected"
			}
		}
	}

	if wg := iface.WireGuard; wg != nil && wg.PeerStatus != nil {
		total := len(wg.PeerStatus.Peer)
		up := 0
		for _, p := range wg.PeerStatus.Peer {
			if p.ConnectionStatus == "up" {
				up++
			}
		}
		e.Detail = fmt.Sprintf("%d peers (%d up)", total, up)
	}

	return e
}

// Template data for the interface detail page.
type ifaceDetailData struct {
	PageData
	Name             string
	Type             string
	Status           string
	StatusUp         bool
	LastChange       string   // local time with age, "" if unknown
	HigherLayer      []string // interfaces stacked on top of this one
	LowerLayer       []string // interfaces this one is stacked on
	PhysAddr         string
	IfIndex          int
	MTU              int
	Speed            string
	Duplex           string
	AutoNeg          string
	PhyType          string   // e.g. "1000BASE-T"
	PMDType          string   // e.g. "1000BASE-T"
	SupportedPMDs    []string // short names (what the PHY can do)
	AdvertisedPMDs   []string // short names (what autoneg announces)
	Addresses        []addrEntry
	Leases           []dhcpLease
	WiFiMode         string // "Access Point", "Station" or "Mesh Point"
	WiFiSSID         string
	WiFiBSSID        string // station: AP currently associated to
	WiFiMeshID       string
	WiFiForwarding   string // mesh: kernel mesh_fwding, "" if unreported
	WiFiSignal       string
	WiFiRxSpeed      string
	WiFiTxSpeed      string
	WiFiStationCount string // e.g. "3" for AP mode
	WiFiPeerCount    string // mesh mode
	WiFiStaTitle     string // "Connected Stations" or "Mesh Peers"
	Cellular         *modemSummary // modem of a wwan interface
	BearerConnected  string        // how long the data connection has been up
	BearerFailure    string        // why it is not
	WGPeerSummary    string // e.g. "3 peers (2 up)"
	Counters         ifaceCounters
	EthFrameStats    []kvEntry
	TSN              *ifaceTSNStatus // what the port's shapers run, nil for none
	WGPeers          []wgPeerEntry
	WiFiStations     []wifiStaEntry
	WiFiMeshPaths    []meshPathEntry
	Desc             map[string]string
}

type ifaceCounters struct {
	RxBytes     string
	RxUnicast   string
	RxBroadcast string
	RxMulticast string
	RxDiscards  string
	RxErrors    string
	TxBytes     string
	TxUnicast   string
	TxBroadcast string
	TxMulticast string
	TxDiscards  string
	TxErrors    string
}

type kvEntry struct {
	Key   string
	Value string
}

type wgPeerEntry struct {
	PublicKey string
	Status    string
	StatusUp  bool
	Endpoint  string
	Handshake string
	TxBytes   string
	RxBytes   string
}

type wifiStaEntry struct {
	MAC       string
	Signal    string
	SignalCSS string // see wifiSignalCSS
	Time      string
	RxPkts    string
	TxPkts    string
	RxBytes   string
	TxBytes   string
	RxSpeed   string
	TxSpeed   string
}

// fetchInterface retrieves a single interface by name from RESTCONF.
func (h *InterfacesHandler) fetchInterface(r *http.Request, name string) (*ifaceJSON, error) {
	var all interfacesWrapper
	if err := h.RC.Get(r.Context(), "/data/ietf-interfaces:interfaces", &all); err != nil {
		return nil, err
	}
	for i := range all.Interfaces.Interface {
		if all.Interfaces.Interface[i].Name == name {
			return &all.Interfaces.Interface[i], nil
		}
	}
	return nil, fmt.Errorf("interface %q not found", name)
}

// buildDetailData converts raw RESTCONF interface data to template data.
//
// Only operational data is rendered here. Mesh forwarding and AP roaming
// are config-only leaves that never reach the operational datastore, and
// a status page has no business restating running config as if it were
// state, so they live on the configure page alone.
func buildDetailData(r *http.Request, iface *ifaceJSON) ifaceDetailData {
	d := ifaceDetailData{
		Name:        iface.Name,
		Type:        prettyIfType(iface.Type),
		Status:      iface.OperStatus,
		StatusUp:    iface.OperStatus == "up",
		PhysAddr:    iface.PhysAddress,
		IfIndex:     iface.IfIndex,
		LastChange:  formatLastChange(iface.LastChange),
		HigherLayer: iface.HigherLayerIf,
		LowerLayer:  iface.LowerLayerIf,
	}

	if iface.IPv4 != nil {
		if iface.IPv4.MTU > 0 {
			d.MTU = iface.IPv4.MTU
		}
		for _, a := range iface.IPv4.Address {
			d.Addresses = append(d.Addresses, addrEntry{
				Address: fmt.Sprintf("%s/%d", a.IP, int(a.PrefixLength)),
				Origin:  a.Origin,
			})
		}
	}
	if iface.IPv6 != nil {
		for _, a := range iface.IPv6.Address {
			d.Addresses = append(d.Addresses, addrEntry{
				Address: fmt.Sprintf("%s/%d", a.IP, int(a.PrefixLength)),
				Origin:  a.Origin,
			})
		}
	}

	if iface.IPv4 != nil && iface.IPv4.DHCP != nil {
		d.Leases = appendLease(d.Leases, "DHCP Client", "dhcp", iface.IPv4.DHCP.Lease)
	}
	if iface.IPv6 != nil && iface.IPv6.DHCPv6 != nil {
		d.Leases = appendLease(d.Leases, "DHCPv6 Client", "dhcpv6", iface.IPv6.DHCPv6.Lease)
	}

	if prettyIfType(iface.Type) == ifTypeEthernet {
		d.Speed = formatEthernetLink(uint64(iface.Speed), "")
	}
	if iface.Ethernet != nil && prettyIfType(iface.Type) == ifTypeEthernet {
		d.Duplex = iface.Ethernet.Duplex
		d.PhyType = ShortenPMD(iface.Ethernet.PhyType)
		d.PMDType = ShortenPMD(iface.Ethernet.PMDType)
		d.SupportedPMDs = shortenPMDs(iface.Ethernet.SupportedPMDs)
		if iface.Ethernet.AutoNegotiation != nil {
			if en := iface.Ethernet.AutoNegotiation.Enable; en != nil && *en {
				d.AutoNeg = "on"
			} else if en != nil {
				d.AutoNeg = "off"
			}
			d.AdvertisedPMDs = shortenPMDs(iface.Ethernet.AutoNegotiation.AdvertisedPMDs)
		}
	}

	if iface.Statistics != nil {
		d.Counters = buildCounters(iface.Statistics)
	}

	if iface.WiFi != nil {
		if ap := iface.WiFi.AccessPoint; ap != nil {
			d.WiFiMode = "Access Point"
			d.WiFiSSID = ap.SSID
			d.WiFiStationCount = fmt.Sprintf("%d", len(ap.Stations.Station))
			d.WiFiStaTitle = "Connected Stations"
			for _, s := range ap.Stations.Station {
				d.WiFiStations = append(d.WiFiStations, buildWifiStaEntry(s))
			}
		} else if mp := iface.WiFi.MeshPoint; mp != nil {
			d.WiFiMode = "Mesh Point"
			d.WiFiMeshID = mp.MeshID
			d.WiFiForwarding = wifiForwardingLabel(mp.Forwarding)
			d.WiFiPeerCount = fmt.Sprintf("%d", len(mp.Peers.Peer))
			d.WiFiStaTitle = "Mesh Peers"
			for _, p := range mp.Peers.Peer {
				d.WiFiStations = append(d.WiFiStations, buildWifiStaEntry(p))
			}
		} else if wds := iface.WiFi.WDSLink; wds != nil {
			d.WiFiMode = "WDS Link"
			if wds.SignalStrength != nil {
				d.WiFiSignal = fmt.Sprintf("%d dBm", *wds.SignalStrength)
			}
			if wds.RxSpeed > 0 {
				d.WiFiRxSpeed = fmt.Sprintf("%.1f Mbps", float64(wds.RxSpeed)/10)
			}
			if wds.TxSpeed > 0 {
				d.WiFiTxSpeed = fmt.Sprintf("%.1f Mbps", float64(wds.TxSpeed)/10)
			}
		} else if st := iface.WiFi.Station; st != nil {
			d.WiFiMode = "Station"
			d.WiFiSSID = st.SSID
			d.WiFiBSSID = st.BSSID
			if st.SignalStrength != nil {
				d.WiFiSignal = fmt.Sprintf("%d dBm", *st.SignalStrength)
			}
			if st.RxSpeed > 0 {
				d.WiFiRxSpeed = fmt.Sprintf("%.1f Mbps", float64(st.RxSpeed)/10)
			}
			if st.TxSpeed > 0 {
				d.WiFiTxSpeed = fmt.Sprintf("%.1f Mbps", float64(st.TxSpeed)/10)
			}
		}
	}

	if wg := iface.WireGuard; wg != nil && wg.PeerStatus != nil {
		total := len(wg.PeerStatus.Peer)
		up := 0
		for _, p := range wg.PeerStatus.Peer {
			pe := wgPeerEntry{
				PublicKey: p.PublicKey,
				Status:    p.ConnectionStatus,
				StatusUp:  p.ConnectionStatus == "up",
			}
			if p.EndpointAddress != "" {
				pe.Endpoint = fmt.Sprintf("%s:%d", p.EndpointAddress, p.EndpointPort)
			}
			if p.LatestHandshake != "" {
				pe.Handshake = p.LatestHandshake
			}
			if p.Transfer != nil {
				pe.TxBytes = humanBytes(int64(p.Transfer.TxBytes))
				pe.RxBytes = humanBytes(int64(p.Transfer.RxBytes))
			}
			if p.ConnectionStatus == "up" {
				up++
			}
			d.WGPeers = append(d.WGPeers, pe)
		}
		d.WGPeerSummary = fmt.Sprintf("%d peers (%d up)", total, up)
	}

	return d
}

func buildCounters(s *ifaceStats) ifaceCounters {
	return ifaceCounters{
		RxBytes:     humanBytes(int64(s.InOctets)),
		RxUnicast:   formatOptCount(s.InUnicastPkts),
		RxBroadcast: formatOptCount(s.InBroadcastPkts),
		RxMulticast: formatOptCount(s.InMulticastPkts),
		RxDiscards:  formatOptCount(s.InDiscards),
		RxErrors:    formatOptCount(s.InErrors),
		TxBytes:     humanBytes(int64(s.OutOctets)),
		TxUnicast:   formatOptCount(s.OutUnicastPkts),
		TxBroadcast: formatOptCount(s.OutBroadcastPkts),
		TxMulticast: formatOptCount(s.OutMulticastPkts),
		TxDiscards:  formatOptCount(s.OutDiscards),
		TxErrors:    formatOptCount(s.OutErrors),
	}
}

// formatOptCount is formatCount for a counter that may not be reported.
func formatOptCount(n *yangInt64) string {
	if n == nil {
		return "—"
	}
	return formatCount(int64(*n))
}

// meshPathJSON is one path in the output of the get-mesh-paths action.
type meshPathJSON struct {
	Destination string  `json:"destination"`
	NextHop     string  `json:"next-hop"`
	HopCount    *int    `json:"hop-count"`
	Metric      *uint32 `json:"metric"`
	Active      bool    `json:"active"`
	Expires     *uint32 `json:"expires"`
}

type meshPathEntry struct {
	Destination string
	NextHop     string
	Hops        string
	Metric      string
	Active      bool
	Expires     string
}

// meshPaths runs the get-mesh-paths action on a mesh point.  A mesh
// point that is down, or an action that fails, gives no card rather
// than a page error.
func (h *InterfacesHandler) meshPaths(r *http.Request, name string) []meshPathEntry {
	var reply struct {
		Output struct {
			Path []meshPathJSON `json:"path"`
		} `json:"infix-interfaces:output"`
	}

	path := "/data/ietf-interfaces:interfaces/interface=" + restconf.EscapeKey(name) +
		"/infix-interfaces:wifi/mesh-point/get-mesh-paths"
	if err := h.RC.CallRPC(r.Context(), path, nil, &reply); err != nil {
		log.Printf("interface %s: get-mesh-paths: %v", name, err)
		return nil
	}

	paths := make([]meshPathEntry, 0, len(reply.Output.Path))
	for _, p := range reply.Output.Path {
		e := meshPathEntry{Destination: p.Destination, NextHop: p.NextHop, Active: p.Active}
		if p.HopCount != nil {
			e.Hops = fmt.Sprintf("%d", *p.HopCount)
		}
		if p.Metric != nil {
			e.Metric = fmt.Sprintf("%d", *p.Metric)
		}
		if p.Expires != nil {
			e.Expires = fmt.Sprintf("%.1f s", float64(*p.Expires)/1000)
		}
		paths = append(paths, e)
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i].Destination < paths[j].Destination })
	return paths
}

// ethFrameStats runs the get-statistics action on an Ethernet port.
// A port without IEEE 802.3 counters, or an action that fails, gives
// no card rather than a page error.
func (h *InterfacesHandler) ethFrameStats(r *http.Request, name string) []kvEntry {
	var reply struct {
		Output struct {
			Frame *ethFrameStats `json:"frame"`
		} `json:"infix-ethernet-interface:output"`
	}

	path := "/data/ietf-interfaces:interfaces/interface=" + restconf.EscapeKey(name) +
		"/ieee802-ethernet-interface:ethernet/infix-ethernet-interface:get-statistics"
	if err := h.RC.CallRPC(r.Context(), path, nil, &reply); err != nil {
		log.Printf("interface %s: get-statistics: %v", name, err)
		return nil
	}
	if reply.Output.Frame == nil {
		return nil
	}
	return buildEthFrameStats(reply.Output.Frame)
}

func buildEthFrameStats(f *ethFrameStats) []kvEntry {
	return []kvEntry{
		{"in-total-frames", formatCount(int64(f.InTotalFrames))},
		{"in-frames", formatCount(int64(f.InFrames))},
		{"in-multicast-frames", formatCount(int64(f.InMulticastFrames))},
		{"in-broadcast-frames", formatCount(int64(f.InBroadcastFrames))},
		{"in-error-fcs-frames", formatCount(int64(f.InErrorFCS))},
		{"in-error-undersize-frames", formatCount(int64(f.InErrorUndersize))},
		{"in-error-oversize-frames", formatCount(int64(f.InErrorOversize))},
		{"in-error-mac-internal-frames", formatCount(int64(f.InErrorMACInternal))},
		{"in-good-octets", humanBytes(int64(f.InGoodOctets))},
		{"out-frames", formatCount(int64(f.OutFrames))},
		{"out-multicast-frames", formatCount(int64(f.OutMulticastFrames))},
		{"out-broadcast-frames", formatCount(int64(f.OutBroadcastFrames))},
		{"out-good-octets", humanBytes(int64(f.OutGoodOctets))},
	}
}

// ShortenPMD turns a PHY/PMD identityref into its IEEE shorthand,
// e.g. "ieee802-ethernet-phy-type:pmd-type-1000BASE-T" → "1000BASE-T".
// Exported so the configure-interfaces template can call it via funcmap.
func ShortenPMD(s string) string {
	s = schema.StripModulePrefix(s)
	for _, prefix := range []string{"pmd-type-", "phy-type-"} {
		if strings.HasPrefix(s, prefix) {
			return s[len(prefix):]
		}
	}
	return s
}

func shortenPMDs(pmds []string) []string {
	if len(pmds) == 0 {
		return nil
	}
	out := make([]string, len(pmds))
	for i, p := range pmds {
		out[i] = ShortenPMD(p)
	}
	// Sort by line rate so Supported and Advertised line up
	// row-by-row in the comparison view — ethtool --json doesn't
	// guarantee a consistent order between the two lists.
	slices.SortStableFunc(out, func(a, b string) int {
		return pmdSpeedMbps(a) - pmdSpeedMbps(b)
	})
	return out
}

// pmdSpeedMbps extracts the line rate in megabits per second from a short
// PMD name like "10BASE-T", "2.5GBASE-T", or "100GBASE-CR4". Unknown
// strings sort as 0.
func pmdSpeedMbps(name string) int {
	i := 0
	for i < len(name) && (name[i] >= '0' && name[i] <= '9' || name[i] == '.') {
		i++
	}
	if i == 0 {
		return 0
	}
	n, err := strconv.ParseFloat(name[:i], 64)
	if err != nil {
		return 0
	}
	if i < len(name) && name[i] == 'G' {
		n *= 1000
	}
	return int(n)
}

// formatBitRate renders bits per second as "1 Gbps", "100 Mbps",
// "64 kbps".
func formatBitRate(bps uint64) string {
	switch {
	case bps >= 1_000_000_000:
		return strconv.FormatFloat(float64(bps)/1_000_000_000, 'f', -1, 64) + " Gbps"
	case bps >= 1_000_000:
		return strconv.FormatFloat(float64(bps)/1_000_000, 'f', -1, 64) + " Mbps"
	default:
		return strconv.FormatUint(bps/1_000, 10) + " kbps"
	}
}

// formatEthernetLink renders the ietf-interfaces:speed (yang:gauge64 bits/s)
// plus duplex as "1 Gbps full"; empty when speed is 0.
func formatEthernetLink(bps uint64, duplex string) string {
	if bps == 0 {
		return ""
	}
	s := formatBitRate(bps)
	if duplex != "" {
		s += " " + duplex
	}
	return s
}

// wifiForwardingLabel renders the mesh forwarding flag statd reads back
// from the kernel. Absent means the driver did not report it, which is
// not the same as off, so it renders as nothing at all.
func wifiForwardingLabel(fwd *bool) string {
	if fwd == nil {
		return ""
	}
	if *fwd {
		return "Enabled"
	}
	return "Disabled"
}

// wifiRoamingSummary renders the non-default roaming settings as one
// line, e.g. "802.11k, 802.11r (domain 4f57), 802.11v (band steering)"
// or "no OKC". Empty when everything is at its default.
func wifiRoamingSummary(rm *wifiRoamingJSON) string {
	if rm == nil {
		return ""
	}
	var parts []string
	if rm.Dot11k != nil {
		parts = append(parts, "802.11k")
	}
	if rm.Dot11r != nil {
		// GETs omit default leaves, so an absent domain is the YANG
		// default, the same value the editor shows.
		md := rm.Dot11r.MobilityDomain
		if md == "" {
			md = "4f57"
		}
		parts = append(parts, "802.11r (domain "+md+")")
	}
	if rm.Dot11v != nil {
		s := "802.11v"
		if bs := rm.Dot11v.BandSteering; bs == nil || *bs {
			s += " (band steering)"
		}
		parts = append(parts, s)
	}
	if rm.OKC != nil && !*rm.OKC {
		parts = append(parts, "no OKC")
	}
	return strings.Join(parts, ", ")
}

func buildWifiStaEntry(s wifiStaJSON) wifiStaEntry {
	e := wifiStaEntry{
		MAC:     s.MACAddress,
		Time:    formatDuration(int64(s.ConnectedTime)),
		RxPkts:  formatCount(int64(s.RxPackets)),
		TxPkts:  formatCount(int64(s.TxPackets)),
		RxBytes: humanBytes(int64(s.RxBytes)),
		TxBytes: humanBytes(int64(s.TxBytes)),
		RxSpeed: wifiSpeed(s.RxSpeed),
		TxSpeed: wifiSpeed(s.TxSpeed),
	}
	if s.SignalStrength != nil {
		e.Signal = fmt.Sprintf("%d dBm", *s.SignalStrength)
		e.SignalCSS = wifiSignalCSS(*s.SignalStrength)
	}
	return e
}

// appendLease adds the lease of a client, rows without a value left out.
func appendLease(leases []dhcpLease, title, key string, l *dhcpLeaseJSON) []dhcpLease {
	if l == nil {
		return leases
	}
	lease := dhcpLease{Title: title}
	row := func(label, leaf, value string) {
		if value != "" {
			lease.Rows = append(lease.Rows, dhcpLeaseRow{label, key + "-" + leaf, value})
		}
	}
	row("State", "state", l.State)
	row("Server", "server", l.Server)
	if l.LeaseTime > 0 {
		row("Lease time", "lease-time", formatDuration(int64(l.LeaseTime)))
	}
	row("Acquired", "acquired", formatLeaseTime(l.Acquired))
	row("Renewed", "renewed", formatLeaseTime(l.Renewed))
	row("Expires", "expires", formatLeaseTime(l.Expires))
	row("Updated", "updated", formatLeaseTime(l.Updated))
	for _, p := range l.Prefixes {
		v := p.Prefix
		if until := formatLeaseTime(p.ValidUntil); until != "" {
			v += ", valid until " + until
		}
		row("Delegated prefix", "delegated-prefix", v)
	}
	row("Router", "router", strings.Join(l.Router, ", "))
	row("DNS server", "dns-server", strings.Join(l.DNS, ", "))
	row("Search", "search", strings.Join(l.Search, ", "))
	row("NTP server", "ntp-server", strings.Join(l.NTP, ", "))
	row("Hostname", "hostname", l.Hostname)
	return append(leases, lease)
}

// formatLeaseTime renders a YANG date-and-time as local time with how
// long ago, or how far ahead, it is.
func formatLeaseTime(s string) string {
	if s == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	local := t.Local().Format("2006-01-02 15:04:05")
	if d := time.Until(t); d > 0 {
		return fmt.Sprintf("%s (in %s)", local, formatRelDuration(d))
	}
	return fmt.Sprintf("%s (%s ago)", local, formatRelDuration(time.Since(t)))
}

// formatLastChange renders a YANG date-and-time as local time with its age.
func formatLastChange(s string) string {
	if s == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return fmt.Sprintf("%s (%s ago)", t.Local().Format("2006-01-02 15:04:05"),
		formatRelDuration(time.Since(t)))
}

func formatDuration(secs int64) string {
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	if secs < 3600 {
		return fmt.Sprintf("%dm %ds", secs/60, secs%60)
	}
	h := secs / 3600
	m := (secs % 3600) / 60
	return fmt.Sprintf("%dh %dm", h, m)
}

// formatCount formats a packet/frame count with thousand separators.
func formatCount(n int64) string {
	if n == 0 {
		return "0"
	}
	s := fmt.Sprintf("%d", n)
	// Insert thousand separators from the right.
	var result []byte
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			result = append(result, ',')
		}
		result = append(result, byte(c))
	}
	return string(result)
}

// Detail renders the interface detail page (GET /interfaces/{name}).
func (h *InterfacesHandler) Detail(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	iface, err := h.fetchInterface(r, name)
	if err != nil {
		log.Printf("restconf interface %s: %v", name, err)
		http.Error(w, "Interface not found", http.StatusNotFound)
		return
	}

	data := buildDetailData(r, iface)
	data.PageData = newPageData(w, r, "interfaces", name)
	data.TSN = tsnStatusOf(iface)
	data.Desc = h.fieldDescriptions()
	if iface.Type == "infix-if-type:ethernet" {
		data.EthFrameStats = h.ethFrameStats(r, name)
	}
	if iface.WiFi != nil && iface.WiFi.MeshPoint != nil {
		data.WiFiMeshPaths = h.meshPaths(r, name)
	}
	if iface.Wwan != nil {
		h.cellularDetail(r, iface.Wwan, &data)
	}

	tmplName := "iface-detail.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.DetailTemplate.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// cellularDetail adds the modem and bearer of a wwan interface.
func (h *InterfacesHandler) cellularDetail(r *http.Request, w *wwanJSON, d *ifaceDetailData) {
	if bs := w.BearerState; bs != nil {
		if bs.Connected && bs.TotalDuration > 0 {
			d.BearerConnected = formatUptime(uint32(bs.TotalDuration))
		}
		if !bs.Connected {
			d.BearerFailure = bs.FailedReason
		}
	}
	if w.Modem == "" {
		return
	}
	var hw hardwareWrapper
	if err := h.RC.Get(r.Context(), "/data/ietf-hardware:hardware", &hw); err != nil {
		log.Printf("restconf hardware (%s): %v", w.Modem, err)
		return
	}
	for _, c := range hw.Hardware.Component {
		if c.Name == w.Modem && shortClass(c.Class) == classModem {
			m := summarizeModem(c)
			d.Cellular = &m
			return
		}
	}
}

// fieldDescriptions returns YANG-sourced hover descriptions for the rows
// rendered on the interface-detail page. The keys correspond to the
// field-info template invocations in iface-detail.html.
func (h *InterfacesHandler) fieldDescriptions() map[string]string {
	mgr := h.Schema.Manager()
	if mgr == nil {
		return nil
	}
	ifPath := "/ietf-interfaces:interfaces/interface"
	ethPath := ifPath + "/ieee802-ethernet-interface:ethernet"
	desc := map[string]string{
		"mtu":             schema.DescriptionOf(mgr, ifPath+"/ietf-ip:ipv4/mtu"),
		"last-change":     schema.DescriptionOf(mgr, ifPath+"/last-change"),
		"higher-layer-if": schema.DescriptionOf(mgr, ifPath+"/higher-layer-if"),
		"lower-layer-if":  schema.DescriptionOf(mgr, ifPath+"/lower-layer-if"),
		"speed":           schema.DescriptionOf(mgr, ifPath+"/speed"),
		"duplex":          schema.DescriptionOf(mgr, ethPath+"/duplex"),
		"autoneg":         schema.DescriptionOf(mgr, ethPath+"/auto-negotiation/enable"),
		"phy-type":        schema.DescriptionOf(mgr, ethPath+"/phy-type"),
		"pmd-type":        schema.DescriptionOf(mgr, ethPath+"/pmd-type"),
		"supported":       schema.DescriptionOf(mgr, ethPath+"/infix-ethernet-interface:supported-pmd-types"),
		"advertised":      schema.DescriptionOf(mgr, ethPath+"/auto-negotiation/infix-ethernet-interface:advertised-pmd-types"),
		"tsn-oper-idle":   schema.DescriptionOf(mgr, ifPath+"/ieee802-dot1dc-cbsa-if:cbsa/cbsa-parameter-table/oper-idle-slope"),
		"tsn-gates":       schema.DescriptionOf(mgr, ifPath+"/ieee802-dot1dc-sched-if:gate-parameter-table/oper-control-list"),
		"tsn-oper-cycle":  schema.DescriptionOf(mgr, ifPath+"/ieee802-dot1dc-sched-if:gate-parameter-table/oper-cycle-time"),
		"tsn-oper-base":   schema.DescriptionOf(mgr, ifPath+"/ieee802-dot1dc-sched-if:gate-parameter-table/oper-base-time"),
		"tsn-pending":     schema.DescriptionOf(mgr, ifPath+"/ieee802-dot1dc-sched-if:gate-parameter-table/config-pending"),
	}
	leases := map[string]string{
		"dhcp":   ifPath + "/ietf-ip:ipv4/infix-dhcp-client:dhcp/lease/",
		"dhcpv6": ifPath + "/ietf-ip:ipv6/infix-dhcpv6-client:dhcp/lease/",
	}
	for key, path := range leases {
		for _, leaf := range []string{"state", "server", "lease-time", "acquired", "renewed",
			"expires", "updated", "delegated-prefix", "router", "dns-server", "search",
			"ntp-server", "hostname"} {
			desc[key+"-"+leaf] = schema.DescriptionOf(mgr, path+leaf)
		}
	}
	return desc
}

// Counters renders the counters fragment for htmx polling (GET
// /interfaces/{name}/counters), the interface counters and, on an
// Ethernet port, the frame counters its get-statistics action reads.
func (h *InterfacesHandler) Counters(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	iface, err := h.fetchInterface(r, name)
	if err != nil {
		log.Printf("restconf interface %s counters: %v", name, err)
		http.Error(w, "Interface not found", http.StatusNotFound)
		return
	}

	data := buildDetailData(r, iface)
	if iface.Type == "infix-if-type:ethernet" {
		data.EthFrameStats = h.ethFrameStats(r, name)
	}

	if err := h.CountersTemplate.ExecuteTemplate(w, "iface-counters", data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// freqToChannel converts a WiFi center frequency (MHz) to a channel number.
func freqToChannel(freq int) int {
	switch {
	case freq == 2484:
		return 14
	case freq >= 2412 && freq <= 2472:
		return (freq - 2407) / 5
	case freq >= 5180 && freq <= 5885:
		return (freq - 5000) / 5
	case freq >= 5955 && freq <= 7115:
		return (freq - 5950) / 5
	default:
		return 0
	}
}

// renderSurveySVG generates an inline SVG bar chart visualizing WiFi channel
// survey data.  Each channel gets a stacked bar showing receive, transmit,
// and other busy time as a percentage of active time.  A dashed noise-floor
// line is overlaid with a right-side dBm axis.  The in-use channel is marked
// with a triangle.  Frequencies outside the 2.4, 5 and 6 GHz channel plans
// are left out.
func renderSurveySVG(channels []surveyChanJSON) template.HTML {
	var sorted []surveyChanJSON
	for _, ch := range channels {
		if freqToChannel(ch.Frequency) != 0 {
			sorted = append(sorted, ch)
		}
	}
	n := len(sorted)
	if n == 0 {
		return ""
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Frequency < sorted[j].Frequency
	})

	// Layout constants.
	const chartH = 200
	padL, padR, padT, padB := 44, 48, 28, 58

	slotW := 600.0 / float64(n)
	if slotW > 44 {
		slotW = 44
	}
	if slotW < 16 {
		slotW = 16
	}
	barW := slotW * 0.65
	chartW := slotW * float64(n)
	svgW := int(chartW) + padL + padR
	svgH := chartH + padT + padB

	// Noise range for right axis.
	hasNoise := false
	noiseMin, noiseMax := 0, 0
	for i, ch := range sorted {
		if ch.Noise != 0 {
			if !hasNoise {
				noiseMin, noiseMax = ch.Noise, ch.Noise
				hasNoise = true
			}
			if ch.Noise < noiseMin {
				noiseMin = ch.Noise
			}
			if ch.Noise > noiseMax {
				noiseMax = ch.Noise
			}
		}
		_ = i
	}
	nFloor := int(math.Floor(float64(noiseMin)/5))*5 - 5
	nCeil := int(math.Ceil(float64(noiseMax)/5))*5 + 5
	nRange := float64(nCeil - nFloor)
	if nRange == 0 {
		nRange = 10
	}

	var b strings.Builder

	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" xmlns="http://www.w3.org/2000/svg" class="survey-chart">`,
		svgW, svgH)

	// Y-axis grid lines and labels (utilization %).
	for _, pct := range []int{0, 25, 50, 75, 100} {
		y := padT + chartH - pct*chartH/100
		fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%.0f" y2="%d" stroke="#e5e7eb" stroke-width="1"/>`,
			padL, y, float64(padL)+chartW, y)
		fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" fill="#9ca3af" font-size="10">%d%%</text>`,
			padL-4, y+4, pct)
	}

	// Right Y-axis labels (noise dBm).
	if hasNoise {
		nMid := (nFloor + nCeil) / 2
		for _, db := range []int{nFloor + 5, nMid, nCeil - 5} {
			ny := float64(padT+chartH) - float64(db-nFloor)/nRange*float64(chartH)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" text-anchor="start" `+
				`fill="#ef4444" font-size="10" opacity="0.8">%d</text>`,
				float64(padL)+chartW+4, ny+3, db)
		}
	}

	// Draw bars and collect noise line points.
	var noisePts []string

	for i, ch := range sorted {
		cx := float64(padL) + float64(i)*slotW + slotW/2
		bx := cx - barW/2

		var rxPct, txPct, otherPct float64
		if ch.ActiveTime > 0 {
			act := float64(ch.ActiveTime)
			rxPct = float64(ch.ReceiveTime) / act * 100
			txPct = float64(ch.TransmitTime) / act * 100
			otherPct = float64(ch.BusyTime)/act*100 - rxPct - txPct
			if otherPct < 0 {
				otherPct = 0
			}
			if total := rxPct + txPct + otherPct; total > 100 {
				s := 100 / total
				rxPct *= s
				txPct *= s
				otherPct *= s
			}
		}

		baseY := float64(padT + chartH)

		// Stacked: other busy (bottom), transmit (middle), receive (top).
		if otherPct > 0.5 {
			h := otherPct / 100 * float64(chartH)
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="#f59e0b" rx="1.5"/>`,
				bx, baseY-h, barW, h)
			baseY -= h
		}
		if txPct > 0.5 {
			h := txPct / 100 * float64(chartH)
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="#22c55e" rx="1.5"/>`,
				bx, baseY-h, barW, h)
			baseY -= h
		}
		if rxPct > 0.5 {
			h := rxPct / 100 * float64(chartH)
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="#3b82f6" rx="1.5"/>`,
				bx, baseY-h, barW, h)
		}

		// In-use marker (triangle above bar).
		if ch.InUse {
			totalPct := rxPct + txPct + otherPct
			topY := float64(padT+chartH) - totalPct/100*float64(chartH)
			fmt.Fprintf(&b, `<polygon points="%.1f,%.1f %.1f,%.1f %.1f,%.1f" fill="#2563eb"/>`,
				cx, topY-3, cx-4, topY-11, cx+4, topY-11)
		}

		// Channel label on X-axis.
		label := freqToChannel(ch.Frequency)
		if slotW < 22 {
			ly := padT + chartH + 6
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" transform="rotate(-90 %.1f %d)" text-anchor="end" `+
				`fill="#6b7280" font-size="10">%d</text>`, cx+3, ly, cx+3, ly, label)
		} else {
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" fill="#6b7280" font-size="10">%d</text>`,
				cx, padT+chartH+14, label)
		}

		// Noise line point.
		if hasNoise && ch.Noise != 0 {
			ny := float64(padT+chartH) - float64(ch.Noise-nFloor)/nRange*float64(chartH)
			noisePts = append(noisePts, fmt.Sprintf("%.1f,%.1f", cx, ny))
		}
	}

	// Draw noise floor line.
	if len(noisePts) > 1 {
		fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="#ef4444" `+
			`stroke-width="1.5" stroke-dasharray="4,3" opacity="0.7"/>`,
			strings.Join(noisePts, " "))
		for _, pt := range noisePts {
			parts := strings.SplitN(pt, ",", 2)
			fmt.Fprintf(&b, `<circle cx="%s" cy="%s" r="2.5" fill="#ef4444" opacity="0.7"/>`,
				parts[0], parts[1])
		}
	}

	// Legend row.
	ly := svgH - 8
	lx := float64(padL)

	for _, item := range []struct{ color, label string }{
		{"#3b82f6", "Rx"},
		{"#22c55e", "Tx"},
		{"#f59e0b", "Other"},
	} {
		fmt.Fprintf(&b, `<rect x="%.0f" y="%d" width="10" height="10" fill="%s" rx="1.5"/>`,
			lx, ly-9, item.color)
		fmt.Fprintf(&b, `<text x="%.0f" y="%d" fill="#6b7280" font-size="10">%s</text>`,
			lx+13, ly, item.label)
		lx += 13 + float64(len(item.label))*7 + 10
	}

	if hasNoise {
		fmt.Fprintf(&b, `<line x1="%.0f" y1="%d" x2="%.0f" y2="%d" `+
			`stroke="#ef4444" stroke-width="1.5" stroke-dasharray="4,3" opacity="0.7"/>`,
			lx, ly-4, lx+14, ly-4)
		lx += 18
		fmt.Fprintf(&b, `<text x="%.0f" y="%d" fill="#ef4444" font-size="10" opacity="0.8">Noise (dBm)</text>`,
			lx, ly)
		lx += 80
	}

	// In-use legend marker.
	fmt.Fprintf(&b, `<polygon points="%.0f,%d %.0f,%d %.0f,%d" fill="#2563eb"/>`,
		lx+5, ly-9, lx+1, ly-1, lx+9, ly-1)
	fmt.Fprintf(&b, `<text x="%.0f" y="%d" fill="#6b7280" font-size="10">In use</text>`,
		lx+14, ly)

	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}
