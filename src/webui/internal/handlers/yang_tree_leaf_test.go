package handlers

import (
	"errors"
	"net/http/httptest"
	"testing"

	"infix/webui/internal/testutil"
)

func TestFetchLeafValueUnset(t *testing.T) {
	const leaf = "/ietf-system:system/clock/timezone-name"
	mock := testutil.NewMockFetcher()
	missing := errors.New("no data")
	mock.SetError(candidateDS+leaf, missing)
	mock.SetError("/data"+leaf, missing)
	mock.SetResponse(candidateDS+"/ietf-system:system/clock",
		map[string]any{"ietf-system:system": map[string]any{"clock": map[string]any{}}})

	h := &TreeHandler{RC: mock}
	if got := h.fetchLeafValue(httptest.NewRequest("GET", "/", nil), leaf); got != "" {
		t.Errorf("unset leaf reads as %q", got)
	}

	mock.SetResponse(candidateDS+"/ietf-system:system/clock",
		map[string]any{"ietf-system:system": map[string]any{"clock": map[string]any{"timezone-name": "Europe/Stockholm"}}})
	if got := h.fetchLeafValue(httptest.NewRequest("GET", "/", nil), leaf); got != "Europe/Stockholm" {
		t.Errorf("leaf from parent reads as %q", got)
	}
}
