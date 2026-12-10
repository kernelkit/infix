// SPDX-License-Identifier: MIT

package handlers

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"infix/webui/internal/schema"
)

// A page without a schema is the notice alone, from the real templates,
// and reads nothing from the device: the handler has no client to read
// with.
func TestPageWaitsForSchema(t *testing.T) {
	tmpl := template.Must(template.ParseFS(os.DirFS("../../templates"),
		"layouts/*.html", "pages/configure-keystore.html"))

	render := func(c *schema.Cache) string {
		t.Helper()
		h := &ConfigureKeystoreHandler{Template: tmpl, Schema: c}
		r := httptest.NewRequest(http.MethodGet, "/configure/keystore?tab=keys&x=1", nil)
		r.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		h.Overview(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	has := func(body string, want ...string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(body, s) {
				t.Errorf("no %q in: %s", s, body)
			}
		}
	}

	body := render(schema.NewCache(nil, t.TempDir(), ""))
	has(body, "alert-info", "Downloading YANG schema",
		`hx-get="/configure/keystore?tab=keys&amp;x=1"`, "X-Auto-Refresh")
}
