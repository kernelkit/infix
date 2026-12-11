package handlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
)

func TestOtherSlots(t *testing.T) {
	tests := []struct {
		name  string
		slots []slotEntry
		want  []string
	}{
		{"same version", []slotEntry{
			{Name: "primary", Version: "v1", Booted: true},
			{Name: "secondary", Version: "v1"},
		}, nil},
		{"other is older", []slotEntry{
			{Name: "primary", Version: "v2", Booted: true},
			{Name: "secondary", Version: "v1"},
		}, []string{"secondary"}},
		{"other is empty", []slotEntry{
			{Name: "primary", Version: "v2", Booted: true},
			{Name: "secondary"},
		}, []string{"secondary"}},
		{"none booted", []slotEntry{
			{Name: "primary", Version: "v2"},
			{Name: "secondary", Version: "v1"},
		}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := softwareData{Slots: tt.slots}.OtherSlots()
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i].Name != tt.want[i] {
					t.Errorf("got %s, want %s", got[i].Name, tt.want[i])
				}
			}
		})
	}
}

func TestSoftwareUpload(t *testing.T) {
	const token = "0b1c2d3e-4f50-6172-8394-a5b6c7d8e9f0"
	var got, installed string

	dev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /restconf/operations/infix-system:request-upload":
			fmt.Fprintf(w, `{"infix-system:output":{"token":%q}}`, token)
		case "PUT /upload/" + token:
			b, _ := io.ReadAll(r.Body)
			got = string(b)
			w.WriteHeader(http.StatusCreated)
		case "POST /restconf/operations/infix-system:install-bundle":
			b, _ := io.ReadAll(r.Body)
			installed = string(b)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dev.Close()

	h := &SystemHandler{RC: restconf.NewClient(dev.URL+"/restconf", false)}
	req := httptest.NewRequest("POST", "/software/upload?auto-reboot=1", strings.NewReader("bundle"))
	w := httptest.NewRecorder()
	h.SoftwareUpload(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if got != "bundle" {
		t.Errorf("device received %q", got)
	}
	if !strings.Contains(installed, `"upload-token":"`+token+`"`) {
		t.Errorf("install-bundle input = %s", installed)
	}
	if w.Body.String() != "/software?installing=1&auto-reboot=1" {
		t.Errorf("target = %q", w.Body)
	}
}

func TestSoftwareUploadRefused(t *testing.T) {
	dev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"operation-failed","error-message":"Busy, an upload is in progress"}]}}`)
	}))
	defer dev.Close()

	h := &SystemHandler{RC: restconf.NewClient(dev.URL+"/restconf", false)}
	w := httptest.NewRecorder()
	h.SoftwareUpload(w, httptest.NewRequest("POST", "/software/upload", strings.NewReader("bundle")))

	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Busy, an upload is in progress") {
		t.Errorf("status = %d: %s", w.Code, w.Body)
	}
}
