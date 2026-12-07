package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
)

func saveGeneral(t *testing.T, form string) string {
	t.Helper()
	var patch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		patch = string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	h := &ConfigureInterfacesHandler{RC: restconf.NewClient(srv.URL, true)}
	req := httptest.NewRequest(http.MethodPost, "/configure/interfaces/e1", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("name", "e1")
	req = req.WithContext(restconf.ContextWithCredentials(req.Context(),
		restconf.Credentials{Username: "admin", Password: "secret"}))
	h.SaveGeneral(httptest.NewRecorder(), req)
	return patch
}

func TestSaveGeneralDescription(t *testing.T) {
	set := saveGeneral(t, "description=uplink")
	if !strings.Contains(set, `"description":"uplink"`) || strings.Contains(set, `/description"`) {
		t.Errorf("set: %s", set)
	}
	clear := saveGeneral(t, "description=")
	if strings.Contains(clear, `"description":""`) || !strings.Contains(clear, `"operation":"remove","target":"/ietf-interfaces:interfaces/interface=e1/description"`) {
		t.Errorf("clear: %s", clear)
	}
}
