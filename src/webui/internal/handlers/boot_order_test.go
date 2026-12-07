package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
)

func setBootOrder(t *testing.T, status int, reply, form string) *httptest.ResponseRecorder {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/operations/infix-system:set-boot-order" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)

	h := &SystemHandler{RC: restconf.NewClient(srv.URL, true)}
	req := httptest.NewRequest(http.MethodPost, "/software/boot-order", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = req.WithContext(restconf.ContextWithCredentials(req.Context(),
		restconf.Credentials{Username: "admin", Password: "secret"}))
	w := httptest.NewRecorder()
	h.SetBootOrder(w, req)
	return w
}

func TestSetBootOrder(t *testing.T) {
	denied := `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"access-denied","error-message":"Access denied."}]}}`

	for _, tc := range []struct {
		name, form, reply string
		rpcStatus, want   int
		body              string
	}{
		{"set", "boot-order=rootfs.0&boot-order=net", "", http.StatusNoContent, http.StatusNoContent, ""},
		{"no slots", "", "", http.StatusNoContent, http.StatusBadRequest, "Invalid boot order"},
		{"denied", "boot-order=rootfs.0", denied, http.StatusForbidden, http.StatusForbidden, "Failed: Access denied."},
	} {
		w := setBootOrder(t, tc.rpcStatus, tc.reply, tc.form)
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, w.Code, tc.want)
		}
		if got := strings.TrimSpace(w.Body.String()); got != tc.body {
			t.Errorf("%s: body %q, want %q", tc.name, got, tc.body)
		}
	}
}
