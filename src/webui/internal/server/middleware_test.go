// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"infix/webui/internal/auth"
	"infix/webui/internal/handlers"
	"infix/webui/internal/security"
)

func TestSecurityHeadersCacheControl(t *testing.T) {
	h := securityHeadersMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for path, want := range map[string]string{"/dashboard": "no-store", "/assets/css/style.css": ""} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if got := w.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, want %q", path, got, want)
		}
	}
}

// The connection banner tells a 5xx of ours from the proxy's by this tag,
// so it must be on every answer, errors included.
func TestSecurityHeadersTagAnswers(t *testing.T) {
	h := securityHeadersMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusBadGateway)
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/configure/enter", nil))
	if w.Header().Get("X-WebUI") == "" {
		t.Error("X-WebUI missing on a 502 of our own")
	}
}

// app.js posts FormData (multipart); htmx forms post urlencoded.
func TestValidCSRFFormBodies(t *testing.T) {
	for sent, want := range map[string]bool{"tok": true, "stale": false} {
		var mp bytes.Buffer
		mw := multipart.NewWriter(&mp)
		mw.WriteField("csrf", sent)
		mw.Close()

		bodies := map[string]string{
			mw.FormDataContentType():            mp.String(),
			"application/x-www-form-urlencoded": url.Values{"csrf": {sent}}.Encode(),
		}
		for ct, body := range bodies {
			r := httptest.NewRequest(http.MethodPost, "/session/timeout", strings.NewReader(body))
			r.Header.Set("Content-Type", ct)
			if got := validCSRF(r, "tok"); got != want {
				t.Errorf("csrf %q, %s: got %v, want %v", sent, ct, got, want)
			}
		}
	}
}

// An auto-refresh of a status page is background polling, it must not
// keep an idle session alive.
func TestIsPolling(t *testing.T) {
	for _, tc := range []struct {
		path, header string
		want         bool
	}{
		{"/device-status", "", true},
		{"/interfaces/eth0/counters", "", true},
		{"/interfaces", "", false},
		{"/interfaces", "1", true},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.header != "" {
			r.Header.Set("X-Auto-Refresh", tc.header)
		}
		if got := isPolling(r); got != tc.want {
			t.Errorf("%s (X-Auto-Refresh %q): polling %v, want %v", tc.path, tc.header, got, tc.want)
		}
	}
}

func TestAdminOnly(t *testing.T) {
	h := adminOnly(func(w http.ResponseWriter, r *http.Request) {})
	for nacm, want := range map[bool]int{true: http.StatusOK, false: http.StatusForbidden} {
		caps := handlers.NewCapabilities(map[string]bool{"nacm": nacm})
		r := httptest.NewRequest(http.MethodGet, "/maintenance/logs", nil)
		r = r.WithContext(handlers.ContextWithCapabilities(r.Context(), caps))
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Errorf("nacm %v: status %d, want %d", nacm, w.Code, want)
		}
	}
}

func TestWithToken(t *testing.T) {
	h := withToken(func(w http.ResponseWriter, r *http.Request) {})
	for query, want := range map[string]int{
		"?tool=ping&target=x&csrf=tok":   http.StatusOK,
		"?tool=ping&target=x&csrf=stale": http.StatusForbidden,
		"?tool=ping&target=x":            http.StatusForbidden,
	} {
		r := httptest.NewRequest(http.MethodGet, "/maintenance/diagnostics/run"+query, nil)
		r = r.WithContext(security.WithToken(r.Context(), "tok"))
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Errorf("%s: status %d, want %d", query, w.Code, want)
		}
	}
}

func TestSameOriginIgnoresForwardedHost(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "http://device.local/reboot", nil)
	r.Header.Set("Origin", "http://evil.example")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	if sameOrigin(r) {
		t.Error("cross-origin request accepted on X-Forwarded-Host")
	}
}

// A session with a home page, see WEBUI_HOME, is sent there from every
// regular page but keeps the API the page reads from, and logout.
func TestHomeUserIsKeptOnHomePage(t *testing.T) {
	store := auth.NewSessionStore()
	h := authMiddleware(store, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	for _, tc := range []struct {
		home, method, path string
		want               int
	}{
		{"/stats", http.MethodGet, "/", http.StatusSeeOther},
		{"/stats", http.MethodGet, "/configure/tree", http.StatusSeeOther},
		{"/stats", http.MethodGet, "/api/data", http.StatusSeeOther},
		{"/stats", http.MethodGet, "/api/restconf/data/ietf-hardware:hardware", http.StatusOK},
		{"/stats", http.MethodGet, "/api/session", http.StatusOK},
		{"/stats", http.MethodPost, "/logout", http.StatusOK},
		{"/stats", http.MethodGet, "/stats/missing.js", http.StatusOK},
		{"/stats", http.MethodGet, "/stats", http.StatusOK},
		{"/stats", http.MethodGet, "/statsother", http.StatusSeeOther},
		{"/stats", http.MethodGet, "/status/tree", http.StatusSeeOther},
		{"", http.MethodGet, "/", http.StatusOK},
	} {
		token, _, err := store.Create("user", "pw", nil, tc.home)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%q %s %s: status %d, want %d", tc.home, tc.method, tc.path, w.Code, tc.want)
		}
		if tc.want == http.StatusSeeOther && w.Header().Get("Location") != "/stats" {
			t.Errorf("%q %s: redirected to %q, want /stats", tc.home, tc.path, w.Header().Get("Location"))
		}
	}
}

func uploadBody(t *testing.T, csrf string, size int) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("csrf", csrf)
	fw, err := mw.CreateFormFile("file", "blob")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(make([]byte, size))
	mw.Close()
	return &body, mw.FormDataContentType()
}

func spooled(t *testing.T, dir string) int {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// An upload is spooled to disk while its handler runs and removed after,
// and without a session the body is never read.
func TestUploadsAreRemoved(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	store := auth.NewSessionStore()
	seen := -1
	h := authMiddleware(store, nil, csrfMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = spooled(t, tmp)
	})))

	token, csrf, err := store.Create("user", "pw", nil, "")
	if err != nil {
		t.Fatal(err)
	}

	body, ct := uploadBody(t, csrf, 2*formMemMax)
	r := httptest.NewRequest(http.MethodPost, "/software/upload", body)
	r.Header.Set("Content-Type", ct)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || seen != 1 {
		t.Fatalf("with session: status %d, %d files spooled in the handler, want 200 and 1", w.Code, seen)
	}
	if n := spooled(t, tmp); n != 0 {
		t.Errorf("with session: %d files left behind", n)
	}

	seen = -1
	body, ct = uploadBody(t, csrf, 2*formMemMax)
	r = httptest.NewRequest(http.MethodPost, "/software/upload", body)
	r.Header.Set("Content-Type", ct)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if seen != -1 || body.Len() == 0 {
		t.Errorf("without session: handler ran %v, %d bytes of body left unread", seen != -1, body.Len())
	}
	if n := spooled(t, tmp); n != 0 {
		t.Errorf("without session: %d files left behind", n)
	}
}

// The login form is all that is read without a session.
func TestLoginBodyIsCapped(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	ran := false
	h := authMiddleware(auth.NewSessionStore(), nil, csrfMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran = true
	})))

	tok, err := security.RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	body, ct := uploadBody(t, tok, 2*formMemMax)
	r := httptest.NewRequest(http.MethodPost, "/login", body)
	r.Header.Set("Content-Type", ct)
	r.AddCookie(&http.Cookie{Name: "csrf", Value: tok})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if ran || body.Len() == 0 {
		t.Errorf("oversized login form: handler ran %v, %d bytes of body left unread", ran, body.Len())
	}
	if n := spooled(t, tmp); n != 0 {
		t.Errorf("%d files left behind", n)
	}
}
