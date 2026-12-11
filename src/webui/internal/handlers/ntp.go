// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strings"

	"infix/webui/internal/restconf"
)

// ─── NTP types ───────────────────────────────────────────────────────────────

// NTPAssoc is a single NTP association/peer.
type NTPAssoc struct {
	Address string
	State   string // selected, candidate, unusable, as the client rates it
	Stratum int
	RefID   string
	Reach   string // octal string
	Poll    int
	Offset  string // ms
	Delay   string // ms
}

// NTPData is the parsed NTP state.
type NTPData struct {
	Synchronized bool
	Stratum      int
	RefID        string
	Offset       string // ms
	RootDelay    string // ms
	Associations []NTPAssoc
	HasState     bool // the State column has something to show
	HasRefID     bool
}

// ─── Page data ───────────────────────────────────────────────────────────────

type ntpPageData struct {
	PageData
	NTP   *NTPData
	Error string
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// NTPHandler serves the NTP status page.
type NTPHandler struct {
	Template *template.Template
	RC       *restconf.Client
}

// Overview renders the NTP page (GET /ntp).
func (h *NTPHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := ntpPageData{
		PageData: newPageData(w, r, "ntp", "NTP"),
	}

	ctx := context.WithoutCancel(r.Context())

	var raw struct {
		NTP struct {
			ClockState struct {
				SystemStatus struct {
					ClockState   string          `json:"clock-state"`
					ClockStratum int             `json:"clock-stratum"`
					ClockRefID   json.RawMessage `json:"clock-refid"`
					ClockOffset  yangFloat64     `json:"clock-offset"`
					RootDelay    yangFloat64     `json:"root-delay"`
				} `json:"system-status"`
			} `json:"clock-state"`
			Associations struct {
				Association []struct {
					Address string          `json:"address"`
					Stratum int             `json:"stratum"`
					RefID   json.RawMessage `json:"refid"`
					Reach   uint8           `json:"reach"`
					Poll    int             `json:"poll"`
					Offset  yangFloat64     `json:"offset"`
					Delay   yangFloat64     `json:"delay"`
				} `json:"association"`
			} `json:"associations"`
		} `json:"ietf-ntp:ntp"`
	}
	if err := h.RC.Get(ctx, "/data/ietf-ntp:ntp", &raw); err != nil {
		// 404 = NTP container absent (not configured). Render the empty-state
		// section instead of a red error banner.
		if !restconf.IsNotFound(err) {
			log.Printf("restconf ntp: %v", err)
			data.Error = "Failed to fetch NTP data"
		}
	} else {
		ss := raw.NTP.ClockState.SystemStatus
		synced := strings.Contains(ss.ClockState, "synchronized") &&
			!strings.Contains(ss.ClockState, "unsynchronized")
		ntp := &NTPData{
			Synchronized: synced,
			Stratum:      ss.ClockStratum,
			RefID:        rawJSONString(ss.ClockRefID),
			Offset:       fmt.Sprintf("%.3f ms", float64(ss.ClockOffset)),
			RootDelay:    fmt.Sprintf("%.3f ms", float64(ss.RootDelay)),
		}
		for _, a := range raw.NTP.Associations.Association {
			ntp.HasRefID = ntp.HasRefID || len(a.RefID) > 0
			ntp.Associations = append(ntp.Associations, NTPAssoc{
				Address: a.Address,
				Stratum: a.Stratum,
				RefID:   rawJSONString(a.RefID),
				Reach:   fmt.Sprintf("%o", a.Reach),
				Poll:    pollSeconds(a.Poll),
				Offset:  fmt.Sprintf("%.3f ms", float64(a.Offset)),
				Delay:   fmt.Sprintf("%.3f ms", float64(a.Delay)),
			})
		}
		h.addSources(ctx, ntp)
		data.NTP = ntp
	}

	tmplName := "ntp.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

// rawJSONString extracts the unquoted string value from a JSON raw message
// that may be a string, number, or other scalar.
func rawJSONString(b json.RawMessage) string {
	if len(b) == 0 {
		return ""
	}
	// Try string
	var s string
	if json.Unmarshal(b, &s) == nil {
		return s
	}
	// Fall back to raw bytes (number, etc.)
	return strings.Trim(string(b), `"`)
}

// pollSeconds is the poll interval of an association: the leaf holds it
// as a power of two, RFC 9249.
func pollSeconds(exp int) int {
	if exp < 0 || exp > 30 {
		return 0
	}
	return 1 << exp
}

// addSources adds the client's rating of each server, and the servers it cannot reach.
func (h *NTPHandler) addSources(ctx context.Context, ntp *NTPData) {
	var raw struct {
		State struct {
			NTP struct {
				Sources struct {
					Source []struct {
						Address string `json:"address"`
						State   string `json:"state"`
						Stratum int    `json:"stratum"`
						Poll    int    `json:"poll"`
					} `json:"source"`
				} `json:"sources"`
			} `json:"infix-system:ntp"`
		} `json:"ietf-system:system-state"`
	}
	if err := h.RC.Get(ctx, "/data/ietf-system:system-state/infix-system:ntp", &raw); err != nil {
		if !restconf.IsNotFound(err) {
			log.Printf("restconf ntp sources: %v", err)
		}
		return
	}
	for _, src := range raw.State.NTP.Sources.Source {
		known := false
		for i := range ntp.Associations {
			if ntp.Associations[i].Address == src.Address {
				ntp.Associations[i].State = src.State
				known = true
			}
		}
		if !known {
			ntp.Associations = append(ntp.Associations, NTPAssoc{
				Address: src.Address, State: src.State, Stratum: src.Stratum, Poll: pollSeconds(src.Poll),
			})
		}
	}
	ntp.HasState = len(raw.State.NTP.Sources.Source) > 0
}
