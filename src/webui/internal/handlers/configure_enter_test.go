// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
	"infix/webui/internal/testutil"
)

// A failed copy says why in the body, which the page shows in place of
// the Configure content.
func TestConfigureEnterAnswers(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		body string
	}{
		{"ok", nil, http.StatusNoContent, ""},
		{"denied", &restconf.Error{StatusCode: http.StatusForbidden}, http.StatusForbidden, "permission"},
		{"failed", errors.New(`restconf: invalid path "/ds/x?y"`), http.StatusInternalServerError, "invalid path"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rc := testutil.NewMockFetcher()
			rc.CopyError = c.err
			h := &ConfigureHandler{RC: rc}
			w := httptest.NewRecorder()
			h.Enter(w, httptest.NewRequest(http.MethodPost, "/configure/enter", nil))
			if w.Code != c.want || !strings.Contains(w.Body.String(), c.body) {
				t.Errorf("status %d, want %d; body %q", w.Code, c.want, w.Body.String())
			}
		})
	}
}

// Entering configure leaves a candidate with staged edits alone.
func TestConfigureEnterKeepsStaged(t *testing.T) {
	rc := testutil.NewMockFetcher()
	rc.Datastores = map[string]json.RawMessage{
		"running":   json.RawMessage(cfgA),
		"candidate": json.RawMessage(cfgB),
	}
	h := &ConfigureHandler{RC: rc}
	w := httptest.NewRecorder()
	h.Enter(w, httptest.NewRequest(http.MethodPost, "/configure/enter", nil))
	if w.Code != http.StatusNoContent || len(rc.Copies) != 0 {
		t.Errorf("status %d, copies %v", w.Code, rc.Copies)
	}
}

// A candidate that holds what running-config does, or cannot be read, is
// copied over.
func TestConfigureEnterCopies(t *testing.T) {
	for _, denied := range []bool{false, true} {
		rc := testutil.NewMockFetcher()
		rc.Datastores = map[string]json.RawMessage{
			"running":   json.RawMessage(cfgA),
			"candidate": json.RawMessage(cfgA),
		}
		if denied {
			rc.SetError("ds:candidate", &restconf.Error{StatusCode: http.StatusForbidden})
		}
		h := &ConfigureHandler{RC: rc}
		w := httptest.NewRecorder()
		h.Enter(w, httptest.NewRequest(http.MethodPost, "/configure/enter", nil))
		if w.Code != http.StatusNoContent || len(rc.Copies) != 1 || rc.Copies[0] != "running>candidate" {
			t.Errorf("denied %v: status %d, copies %v", denied, w.Code, rc.Copies)
		}
	}
}
