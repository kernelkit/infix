// SPDX-License-Identifier: MIT

package handlers

import (
	"bytes"
	"strings"
	"testing"
)

// allCapabilities enables every link the sidebar gates on a capability.
func allCapabilities() *Capabilities {
	return NewCapabilities(map[string]bool{
		"alarms": true, "containers": true, "nacm": true, "qos": true,
		"ptp": true, "wifi": true, "tsn": true,
	})
}

// The layout selects the top bar tab and the sidebar section from the
// page's section, and the sidebar holds each page in the right one.
func TestLayoutSection(t *testing.T) {
	tmpl := realTemplates(t, nil, "layouts/*.html")

	for _, tc := range []struct {
		page, section, title string
	}{
		{"dashboard", "status", "Status"},
		{"ptp", "status", "Status"},
		{"configure-ptp", "configuration", "Configuration"},
		{"configure-tree", "configuration", "Configuration"},
		{"software", "maintenance", "Maintenance"},
		{"system-control", "maintenance", "Maintenance"},
	} {
		data := PageData{ActivePage: tc.page, Capabilities: allCapabilities()}
		if got := data.Section(); got != tc.section {
			t.Errorf("%s: section %q, want %q", tc.page, got, tc.section)
		}
		if got := pageContext(tc.page); got != tc.title {
			t.Errorf("%s: title context %q, want %q", tc.page, got, tc.title)
		}

		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "base", data); err != nil {
			t.Fatalf("%s: render: %v", tc.page, err)
		}
		out := buf.String()
		if !strings.Contains(out, `<body hx-boost="true" hx-ext="morph" data-section="`+tc.section+`">`) {
			t.Errorf("%s: body does not select section %q", tc.page, tc.section)
		}

		// The active link sits in the section the body selects
		active := strings.Index(out, `class="nav-link active"`)
		if active < 0 {
			t.Errorf("%s: no active sidebar link", tc.page)
			continue
		}
		open := strings.LastIndex(out[:active], `<div class="nav-section" data-section="`)
		if open < 0 || !strings.HasPrefix(out[open:], `<div class="nav-section" data-section="`+tc.section+`"`) {
			t.Errorf("%s: active link is outside section %q", tc.page, tc.section)
		}
	}
}

// A link names its counterpart in the other section, and that link
// names it back.
func TestSidebarPeers(t *testing.T) {
	tmpl := realTemplates(t, nil, "layouts/*.html")
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "sidebar", PageData{Capabilities: allCapabilities()}); err != nil {
		t.Fatalf("render: %v", err)
	}

	peers := map[string]string{}
	for _, part := range strings.Split(buf.String(), `<a href="`)[1:] {
		href, rest, _ := strings.Cut(part, `"`)
		if peer, ok := strings.CutPrefix(rest, ` data-peer="`); ok {
			peers[href], _, _ = strings.Cut(peer, `"`)
		}
	}
	if len(peers) == 0 {
		t.Fatal("no link with a counterpart")
	}
	for href, peer := range peers {
		if peers[peer] != href {
			t.Errorf("%s names %s, which names %q back", href, peer, peers[peer])
		}
		if strings.HasPrefix(href, "/configure/") == strings.HasPrefix(peer, "/configure/") {
			t.Errorf("%s and %s are in the same section", href, peer)
		}
	}
}
