// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"infix/webui/internal/restconf"
)

// wifiMaxIfJSON maps the max-interfaces container from infix-hardware YANG.
type wifiMaxIfJSON struct {
	AP      int `json:"ap"`
	Station int `json:"station"`
	Monitor int `json:"monitor"`
}

type wifiRadioHWJSON struct {
	Channel       interface{}     `json:"channel"`      // uint16 or "auto", rw
	Band          string          `json:"band"`         // rw
	Frequency     int             `json:"frequency"`    // MHz, operational
	ChannelWidth  string          `json:"channel-width"`
	TxPower       *int            `json:"tx-power"`     // dBm, operational
	Driver        string          `json:"driver"`
	Bands         []wifiBandJSON  `json:"bands"`
	MaxInterfaces *wifiMaxIfJSON  `json:"max-interfaces"`
}

type wifiBandJSON struct {
	Band       string `json:"band"`
	Name       string `json:"name"`
	HTCapable  bool   `json:"ht-capable"`
	VHTCapable bool   `json:"vht-capable"`
	HECapable  bool   `json:"he-capable"`
	Channels   []int  `json:"channels"`
}

// wifiRadioCaps maps each detected radio to the channels of every band it
// supports, as JSON for the radio forms' data-wifi-caps attribute.  The
// band keys match the configured band names.
func wifiRadioCaps(comps []hwComponentJSON) string {
	caps := map[string]map[string][]int{}
	for _, c := range comps {
		if c.WiFiRadio == nil || len(c.WiFiRadio.Bands) == 0 {
			continue
		}
		bands := map[string][]int{}
		for _, b := range c.WiFiRadio.Bands {
			if b.Name == "" {
				continue
			}
			ch := b.Channels
			if ch == nil {
				ch = []int{}
			}
			bands[strings.ReplaceAll(b.Name, " ", "")] = ch
		}
		caps[c.Name] = bands
	}
	out, err := json.Marshal(caps)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// hwComponentWiFiJSON is a minimal hardware component used for the wifi page.
// We reuse hardwareWrapper but need to decode wifi-radio with the richer struct.
type hwComponentWiFiJSON struct {
	Name      string           `json:"name"`
	Class     string           `json:"class"`
	MfgName   string           `json:"mfg-name"`
	WiFiRadio *wifiRadioHWJSON `json:"infix-hardware:wifi-radio"`
}

type hardwareWiFiWrapper struct {
	Hardware struct {
		Component []hwComponentWiFiJSON `json:"component"`
	} `json:"ietf-hardware:hardware"`
}

// WiFiRadio is the template data for a single physical radio.
type WiFiRadio struct {
	Name         string
	Channel      string
	Band         string
	Frequency    int
	ChannelWidth string
	TxPower      string
	Driver       string
	Manufacturer string
	Standards    string
	MaxAP        string
	HTCapable    bool
	VHTCapable   bool
	HECapable    bool
	Bands        []WiFiBand
	Interfaces   []WiFiInterface
	Survey       wifiSurveyData
	Scan         wifiScanData
}

type WiFiBand struct {
	Band       string
	Name       string
	HTCapable  bool
	VHTCapable bool
	HECapable  bool
}

// WiFiInterface is the template data for a virtual WiFi interface.
type WiFiInterface struct {
	Name       string
	Mode       string // "ap", "station" or "mesh"
	SSID       string // mesh-id in mesh mode
	OperStatus string
	StatusUp   bool
	// AP stations or mesh peers; ClientsEmpty is the message shown when
	// the list is empty in a mode that has one.
	Clients      []WiFiClient
	ClientsEmpty string
	// Station mode
	BSSID       string
	Standard    string
	Signal      string
	SignalCSS   string
	RxSpeed     string
	TxSpeed     string
	// Mesh mode
	Forwarding string
}

// WiFiClient is the template data for a connected station client.
type WiFiClient struct {
	MAC       string
	Standard  string
	Signal    string
	SignalCSS string
	ConnTime  string
	RxBytes   string
	TxBytes   string
	RxSpeed   string
	TxSpeed   string
}

// WiFiScan is the template data for one network heard in a scan.
type WiFiScan struct {
	SSID       string
	BSSID      string
	Signal     string
	SignalCSS  string
	Channel    string
	Encryption string
}

// wifiData is the top-level template data for the WiFi page.
type wifiData struct {
	PageData
	Radios []WiFiRadio
	Error  string
}

// WiFiHandler serves the WiFi status page.
type WiFiHandler struct {
	Template *template.Template
	RC       *restconf.Client
}

// Overview renders the WiFi page (GET /wifi).
func (h *WiFiHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := wifiData{
		PageData: newPageData(w, r, "wifi", "WiFi"),
	}

	// Detach from the request context so that RESTCONF calls survive
	// browser connection resets.
	ctx := context.WithoutCancel(r.Context())

	var (
		hw           hardwareWiFiWrapper
		ifaces       interfacesWrapper
		hwErr, ifErr error
		wg           sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		hwErr = h.RC.Get(ctx, "/data/ietf-hardware:hardware", &hw)
	}()
	go func() {
		defer wg.Done()
		ifErr = h.RC.Get(ctx, "/data/ietf-interfaces:interfaces", &ifaces)
	}()
	wg.Wait()

	if hwErr != nil {
		log.Printf("wifi: restconf hardware: %v", hwErr)
		data.Error = "Could not fetch hardware information"
	}
	if ifErr != nil {
		log.Printf("wifi: restconf interfaces: %v", ifErr)
		if data.Error == "" {
			data.Error = "Could not fetch interface information"
		}
	}

	if hwErr == nil && ifErr == nil {
		data.Radios = buildWiFiRadios(hw.Hardware.Component, ifaces.Interfaces.Interface)
	}

	tmplName := "wifi.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("wifi: template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// wifiSurveyData is the template data for the channel survey fragment of
// one radio: the chart after a scan, or why there is none.
type wifiSurveyData struct {
	Radio string
	SVG   template.HTML
	Error string
}

// Survey runs the channel-survey action on a radio and renders the result
// as the survey fragment of the radio's card.  The scan takes the radio off
// its channel for a few seconds, so it only runs on request.
// POST /wifi/{name}/survey
func (h *WiFiHandler) Survey(w http.ResponseWriter, r *http.Request) {
	data := wifiSurveyData{Radio: r.PathValue("name")}

	var reply struct {
		Output struct {
			Channel []surveyChanJSON `json:"channel"`
		} `json:"infix-hardware:output"`
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	path := "/data/ietf-hardware:hardware/component=" + url.PathEscape(data.Radio) +
		"/infix-hardware:wifi-radio/channel-survey"
	if err := h.RC.CallRPC(ctx, path, nil, &reply); err != nil {
		log.Printf("wifi: channel survey %s: %v", data.Radio, err)
		data.Error = "Channel survey failed"
		var re *restconf.Error
		if errors.As(err, &re) && re.Message != "" {
			data.Error = re.Message
		}
	} else if len(reply.Output.Channel) == 0 {
		data.Error = "The radio reported no survey data"
	} else {
		data.SVG = renderSurveySVG(reply.Output.Channel)
	}

	if err := h.Template.ExecuteTemplate(w, "wifi-survey", data); err != nil {
		log.Printf("wifi: template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// wifiScanData is the template data for the network scan fragment of one
// radio: the networks heard after a scan, or why there are none.
type wifiScanData struct {
	Radio    string
	Networks []WiFiScan
	Scanned  bool
	Error    string
}

// Scan runs the scan action on a radio and renders the networks heard as
// the scan fragment of the radio's card.  The scan takes the radio off its
// channel for a few seconds, so it only runs on request.
// POST /wifi/{name}/scan
func (h *WiFiHandler) Scan(w http.ResponseWriter, r *http.Request) {
	data := wifiScanData{Radio: r.PathValue("name")}

	var reply struct {
		Output struct {
			Network []wifiNetworkJSON `json:"network"`
		} `json:"infix-hardware:output"`
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	path := "/data/ietf-hardware:hardware/component=" + url.PathEscape(data.Radio) +
		"/infix-hardware:wifi-radio/scan"
	if err := h.RC.CallRPC(ctx, path, nil, &reply); err != nil {
		log.Printf("wifi: scan %s: %v", data.Radio, err)
		data.Error = "Scan failed"
		var re *restconf.Error
		if errors.As(err, &re) && re.Message != "" {
			data.Error = re.Message
		}
	} else {
		data.Scanned = true
		for _, n := range reply.Output.Network {
			data.Networks = append(data.Networks, buildWiFiScan(n))
		}
	}

	if err := h.Template.ExecuteTemplate(w, "wifi-scan", data); err != nil {
		log.Printf("wifi: template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// buildWiFiRadios assembles the WiFiRadio slice from hardware components
// and interface data, matching interfaces to their radio by name.
func buildWiFiRadios(components []hwComponentWiFiJSON, ifaces []ifaceJSON) []WiFiRadio {
	var radios []WiFiRadio

	for _, c := range components {
		if c.WiFiRadio == nil {
			continue
		}
		r := c.WiFiRadio

		radio := WiFiRadio{
			Name:         c.Name,
			Band:         r.Band,
			Frequency:    r.Frequency,
			ChannelWidth: r.ChannelWidth,
			Driver:       r.Driver,
			Channel:      wifiChannelString(r.Channel),
			Manufacturer: c.MfgName,
			Survey:       wifiSurveyData{Radio: c.Name},
			Scan:         wifiScanData{Radio: c.Name},
		}
		if r.TxPower != nil {
			radio.TxPower = fmt.Sprintf("%d dBm", *r.TxPower)
		}

		// Capability flags: check per-band capabilities; if any band supports
		// HT/VHT/HE, mark the radio as capable.
		var bandNames []string
		for _, b := range r.Bands {
			name := b.Name
			if name == "" {
				name = b.Band
			}
			radio.Bands = append(radio.Bands, WiFiBand{
				Band:       b.Band,
				Name:       name,
				HTCapable:  b.HTCapable,
				VHTCapable: b.VHTCapable,
				HECapable:  b.HECapable,
			})
			if b.Name != "" {
				bandNames = append(bandNames, b.Name)
			}
			if b.HTCapable {
				radio.HTCapable = true
			}
			if b.VHTCapable {
				radio.VHTCapable = true
			}
			if b.HECapable {
				radio.HECapable = true
			}
		}

		// Derive standards string from aggregated capabilities (matches CLI).
		var standards []string
		if radio.HTCapable {
			standards = append(standards, "11n")
		}
		if radio.VHTCapable {
			standards = append(standards, "11ac")
		}
		if radio.HECapable {
			standards = append(standards, "11ax")
		}
		if len(standards) > 0 {
			radio.Standards = joinStrings(standards, "/")
		}

		// Max AP count from max-interfaces container.
		if r.MaxInterfaces != nil && r.MaxInterfaces.AP > 0 {
			radio.MaxAP = fmt.Sprintf("%d", r.MaxInterfaces.AP)
		}

		// Attach wifi interfaces that reference this radio.
		radio.Interfaces = buildWiFiInterfaces(c.Name, ifaces)

		radios = append(radios, radio)
	}

	return radios
}

// buildWiFiInterfaces returns the WiFiInterface entries for all virtual
// interfaces that reference the given radio name.
func buildWiFiInterfaces(radioName string, ifaces []ifaceJSON) []WiFiInterface {
	var result []WiFiInterface

	for _, iface := range ifaces {
		if iface.WiFi == nil || iface.WiFi.Radio != radioName {
			continue
		}

		wi := WiFiInterface{
			Name:       iface.Name,
			OperStatus: iface.OperStatus,
			StatusUp:   iface.OperStatus == "up",
		}
		if ap := iface.WiFi.AccessPoint; ap != nil {
			wi.Mode = "ap"
			wi.SSID = ap.SSID
			wi.ClientsEmpty = "No stations connected."
			for _, s := range ap.Stations.Station {
				wi.Clients = append(wi.Clients, buildWiFiClient(s))
			}
		} else if mp := iface.WiFi.MeshPoint; mp != nil {
			wi.Mode = "mesh"
			wi.SSID = mp.MeshID
			wi.Forwarding = wifiForwardingLabel(mp.Forwarding)
			wi.ClientsEmpty = "No mesh peers connected."
			for _, p := range mp.Peers.Peer {
				wi.Clients = append(wi.Clients, buildWiFiClient(p))
			}
		} else if st := iface.WiFi.Station; st != nil {
			wi.Mode = "station"
			wi.SSID = st.SSID
			wi.BSSID = st.BSSID
			wi.Standard = st.Standard
			if st.SignalStrength != nil {
				sig := *st.SignalStrength
				wi.Signal = fmt.Sprintf("%d dBm", sig)
				wi.SignalCSS = wifiSignalCSS(sig)
			}
			if st.RxSpeed > 0 {
				wi.RxSpeed = fmt.Sprintf("%.1f Mbps", float64(st.RxSpeed)/10)
			}
			if st.TxSpeed > 0 {
				wi.TxSpeed = fmt.Sprintf("%.1f Mbps", float64(st.TxSpeed)/10)
			}
		}

		result = append(result, wi)
	}

	return result
}

// wifiSpeed formats a bitrate in 100 kbit/s units, "—" when not reported.
func wifiSpeed(v yangInt64) string {
	if v <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f Mbps", float64(v)/10)
}

// buildWiFiClient converts a wifiStaJSON to a WiFiClient template entry.
func buildWiFiClient(s wifiStaJSON) WiFiClient {
	c := WiFiClient{
		MAC:      s.MACAddress,
		Standard: s.Standard,
		ConnTime: formatDuration(int64(s.ConnectedTime)),
		RxBytes:  humanBytes(int64(s.RxBytes)),
		TxBytes:  humanBytes(int64(s.TxBytes)),
		RxSpeed:  wifiSpeed(s.RxSpeed),
		TxSpeed:  wifiSpeed(s.TxSpeed),
	}
	if s.SignalStrength != nil {
		sig := *s.SignalStrength
		c.Signal = fmt.Sprintf("%d dBm", sig)
		c.SignalCSS = wifiSignalCSS(sig)
	}
	return c
}

// buildWiFiScan converts a network from the scan action to a WiFiScan entry.
func buildWiFiScan(sr wifiNetworkJSON) WiFiScan {
	enc := "Open"
	if len(sr.Encryption) > 0 {
		parts := make([]string, 0, len(sr.Encryption))
		for _, e := range sr.Encryption {
			parts = append(parts, e)
		}
		enc = joinStrings(parts, ", ")
	}
	s := WiFiScan{
		SSID:       sr.SSID,
		BSSID:      sr.BSSID,
		Channel:    fmt.Sprintf("%d", sr.Channel),
		Encryption: enc,
	}
	if sr.SignalStrength != nil {
		sig := *sr.SignalStrength
		s.Signal = fmt.Sprintf("%d dBm", sig)
		s.SignalCSS = wifiSignalCSS(sig)
	}
	return s
}

// wifiSignalCSS returns a CSS class based on signal strength in dBm.
func wifiSignalCSS(sig int) string {
	switch {
	case sig >= -50:
		return "signal-excellent"
	case sig >= -60:
		return "signal-good"
	case sig >= -70:
		return "signal-ok"
	default:
		return "signal-poor"
	}
}

// wifiChannelString converts the YANG channel union value to a display string.
// The JSON may arrive as a float64 (number) or string ("auto").
func wifiChannelString(v interface{}) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return val
	case float64:
		return fmt.Sprintf("%d", int(val))
	case int:
		return fmt.Sprintf("%d", val)
	default:
		return fmt.Sprintf("%v", val)
	}
}

// joinStrings joins a slice of strings with a separator.
func joinStrings(parts []string, sep string) string {
	result := ""
	for i, p := range parts {
		if i > 0 {
			result += sep
		}
		result += p
	}
	return result
}
