package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
)

func TestCreateInterfaceRefusesLoopback(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	h := &ConfigureInterfacesHandler{RC: restconf.NewClient(srv.URL, true)}
	req := httptest.NewRequest(http.MethodPost, "/configure/interfaces",
		strings.NewReader("name=lo0&type=infix-if-type:loopback"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.CreateInterface(w, req)

	if called {
		t.Error("loopback create reached RESTCONF")
	}
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "dummy") {
		t.Errorf("got %d %q", w.Code, w.Body.String())
	}
	if _, ok := buildWizardNames(map[string]bool{})["loopback"]; ok {
		t.Error("loopback still has a name suggestion")
	}
}
