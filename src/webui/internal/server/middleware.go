// SPDX-License-Identifier: MIT

package server

import (
	"log"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"infix/webui/internal/auth"
	"infix/webui/internal/handlers"
	"infix/webui/internal/restconf"
	"infix/webui/internal/security"
)

const cookieName = "session"

const (
	anonBodyMax = 64 << 10 // request body without a session, the login form
	formMemMax  = 1 << 20  // of a multipart form kept in memory, the rest is spooled
)

// authMiddleware checks the session cookie on every request, looks
// the token up in the in-memory store, and attaches the session's
// credentials to the context.  Unauthenticated requests are
// redirected to /login (or get a 401 if the request comes from HTMX).
func authMiddleware(store *auth.SessionStore, rc restconf.Fetcher, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		cookie, err := r.Cookie(cookieName)
		if err != nil {
			deny(w, r)
			return
		}

		sess, ok := store.Lookup(cookie.Value)
		if !ok {
			deny(w, r)
			return
		}

		if sess.Home != "" && !homeAllowed(r.URL.Path, sess.Home) {
			redirect(w, r, sess.Home)
			return
		}

		polling := isPolling(r)

		// Sliding window: extend the session on user-driven requests.
		// Background polling, including the auto-refresh of a status
		// page, is excluded so an idle user (just leaving the dashboard
		// open in a tab) still hits the timeout.
		if !polling {
			store.Refresh(cookie.Value)
		}

		ctx := restconf.ContextWithCredentials(r.Context(), restconf.Credentials{
			Username: sess.Username,
			Password: sess.Password,
		})
		ctx = security.WithToken(ctx, sess.CSRF)

		// The console / netbrowse shortcuts are toggleable in running-config at
		// runtime, unlike the other (per-boot) capabilities baked into the
		// session at login.  Re-read them on full page loads — the only time
		// the topbar/user-menu that host them re-render — so toggling takes
		// effect on reload without re-login.  htmx fragment swaps and pollers
		// never re-draw them, so they're skipped (no read per request).
		fullPageLoad := !polling && r.Header.Get("HX-Request") != "true"
		if rc != nil && fullPageLoad {
			sess.Features = maps.Clone(sess.Features) // don't mutate the shared session map
			handlers.ApplyWebShortcuts(ctx, rc, sess.Features)
		}

		ctx = handlers.ContextWithCapabilities(ctx, handlers.NewCapabilities(sess.Features))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// adminOnly refuses a page to users who cannot read the NACM data, the
// same test that hides Users & Groups.  Logs and diagnostics run as root,
// outside NACM, so this is the only check they get.
func adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !handlers.CapabilitiesFromContext(r.Context()).Has("nacm") {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// withToken checks the CSRF token on a GET that runs something, which
// csrfMiddleware lets through.  Diagnostics stream over EventSource and
// the dashboard probes are htmx polls, both GET only.
func withToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !validCSRF(r, security.TokenFromContext(r.Context())) {
			log.Printf("csrf: refused %s %s: token mismatch", r.Method, r.URL.Path)
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A session brings its own token, see authMiddleware.  Without
		// one, the login form, the token is a cookie of its own.
		token := security.TokenFromContext(r.Context())
		if token == "" {
			token = security.EnsureToken(w, r, "")
			r = r.WithContext(security.WithToken(r.Context(), token))
			r.Body = http.MaxBytesReader(w, r.Body, anonBodyMax)
		}
		// net/http only removes the uploads of its own request, not of
		// a WithContext copy.
		defer func() {
			if r.MultipartForm != nil {
				r.MultipartForm.RemoveAll()
			}
		}()

		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			next.ServeHTTP(w, r)
			return
		}

		if !sameOrigin(r) {
			log.Printf("csrf: refused %s %s: origin %q referer %q host %q",
				r.Method, r.URL.Path, r.Header.Get("Origin"), r.Header.Get("Referer"), r.Host)
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}

		if !validCSRF(r, token) {
			log.Printf("csrf: refused %s %s: token mismatch, cookie %v, form token %v",
				r.Method, r.URL.Path, security.HasCookie(r), r.FormValue("csrf") != "")
			// A login form rendered before the cookie changed, say in
			// another tab: a fresh form is the way forward, not a dead end.
			if r.URL.Path == "/login" {
				http.Redirect(w, r, "/login?expired=1", http.StatusSeeOther)
				return
			}
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// nginx passes the browser's Host on, see webui-proxy.conf
func sameOrigin(r *http.Request) bool {
	host := r.Host
	if host == "" {
		return false
	}

	origin := r.Header.Get("Origin")
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, host)
	}

	ref := r.Header.Get("Referer")
	if ref != "" {
		u, err := url.Parse(ref)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, host)
	}

	return true
}

func validCSRF(r *http.Request, token string) bool {
	if token == "" {
		return false
	}
	if hdr := r.Header.Get("X-CSRF-Token"); hdr != "" {
		return subtleConstantTimeEquals(hdr, token)
	}
	// Parses both urlencoded and multipart bodies; a prior ParseForm
	// would make FormValue skip the multipart (FormData) case.
	r.ParseMultipartForm(formMemMax)
	return subtleConstantTimeEquals(r.FormValue("csrf"), token)
}

func subtleConstantTimeEquals(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		// Pages and fragments are per-user; keep them out of the browser
		// cache so Back after logout does not show the last screen.
		if !strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if security.IsSecureRequest(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		// Marks an answer as ours: a 5xx without it is the proxy answering
		// for a WebUI that is down, which the connection banner acts on.
		w.Header().Set("X-WebUI", "1")
		next.ServeHTTP(w, r)
	})
}

func isPublicPath(path string) bool {
	return path == "/login" || strings.HasPrefix(path, "/assets/")
}

// isPolling reports a background request, one the user did not make.
// Trusting the client's X-Auto-Refresh is safe, it can only keep a
// request from extending the session.
func isPolling(r *http.Request) bool {
	if r.Header.Get("X-Auto-Refresh") != "" {
		return true
	}
	path := r.URL.Path
	return path == "/device-status" || strings.HasSuffix(path, "/counters")
}

// homeAllowed reports what a user with a home page, see WEBUI_HOME, may
// still reach here: the API its page uses, and logout.  This only keeps
// such a user out of the regular pages, what they may read or change is
// up to NACM.  Paths below home pass, to a 404, they belong to nginx
// and redirecting them back home would loop.
func homeAllowed(path, home string) bool {
	switch path {
	case "/api/session", "/logout", "/session/timeout":
		return true
	}
	// Whole segments only, a home of /s must not open up /software
	below := strings.TrimSuffix(home, "/") + "/"
	return strings.HasPrefix(path, "/api/restconf/") || path == home || strings.HasPrefix(path, below)
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", to)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func deny(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		// HX-Redirect is honored by HTMX even on a 401 response, so
		// the page navigates to /login instead of leaving the user
		// staring at a stale screen where every click silently fails.
		w.Header().Set("HX-Redirect", "/login")
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
