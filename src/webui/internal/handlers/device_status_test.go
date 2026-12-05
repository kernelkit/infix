package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"infix/webui/internal/restconf"
)

func TestDeviceStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		down   bool
		want   int
	}{
		{"up", http.StatusOK, false, http.StatusNoContent},
		{"answers with an error", http.StatusUnauthorized, false, http.StatusNoContent},
		{"proxy answers", http.StatusBadGateway, false, http.StatusServiceUnavailable},
		{"unreachable", 0, true, http.StatusServiceUnavailable},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/yang-library-version" {
				t.Errorf("%s: unexpected request %s", tc.name, r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(tc.status)
			io.WriteString(w, `{"ietf-restconf:yang-library-version":"2019-01-04"}`)
		}))
		if tc.down {
			srv.Close()
		}
		h := &SystemHandler{RC: restconf.NewClient(srv.URL, true)}
		req := httptest.NewRequest(http.MethodGet, "/device-status", nil)
		req = req.WithContext(restconf.ContextWithCredentials(req.Context(),
			restconf.Credentials{Username: "admin", Password: "secret"}))
		w := httptest.NewRecorder()
		h.DeviceStatus(w, req)
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, w.Code, tc.want)
		}
		srv.Close()
	}
}
