// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	// The first download is on its way
	body := render(schema.NewCache(nil, t.TempDir(), ""))
	has(body, "alert-info", "Downloading YANG schema",
		`hx-get="/configure/keystore?tab=keys&amp;x=1"`, "X-Auto-Refresh")

	// It failed: a cache directory below a file cannot be made
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	c := schema.NewCache(nil, filepath.Join(file, "yang"), "")
	if c.Refresh(context.Background()) == nil {
		t.Fatal("Refresh worked without a cache directory")
	}
	body = render(c)
	has(body, "alert-error", "cannot write its cache directory",
		`hx-get="/configure/keystore?tab=keys&amp;x=1"`, "X-Auto-Refresh")
	if strings.Contains(body, file) {
		t.Errorf("path of the host in: %s", body)
	}
}
