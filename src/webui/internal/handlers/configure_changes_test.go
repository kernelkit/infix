// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"infix/webui/internal/restconf"
	"infix/webui/internal/testutil"
)

const (
	cfgA = "{\n  \"hostname\": \"a\"\n}\n"
	cfgB = "{\n  \"hostname\": \"b\"\n}\n"
)

// The pane has a tab for each pair of datastores that differ.
func TestConfigureChangesTabs(t *testing.T) {
	cases := []struct {
		name                        string
		startup, running, candidate string
		staged, unsaved             bool
	}{
		{"none", cfgA, cfgA, cfgA, false, false},
		{"staged", cfgA, cfgA, cfgB, true, false},
		{"unsaved", cfgA, cfgB, cfgB, false, true},
		{"both", cfgA, cfgB, cfgA, true, true},
	}
	tmpl := realTemplates(t, nil, "fragments/changes-pane.html")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rc := testutil.NewMockFetcher()
			rc.Datastores = map[string]json.RawMessage{
				"startup":   json.RawMessage(c.startup),
				"running":   json.RawMessage(c.running),
				"candidate": json.RawMessage(c.candidate),
			}
			h := &ConfigureHandler{RC: rc, Template: tmpl}
			w := httptest.NewRecorder()
			h.Changes(w, httptest.NewRequest(http.MethodGet, "/configure/changes", nil))
			body := w.Body.String()
			if got := strings.Contains(body, `data-changes-panel="staged"`); got != c.staged {
				t.Errorf("staged tab: got %v, want %v", got, c.staged)
			}
			if got := strings.Contains(body, `data-changes-panel="unsaved"`); got != c.unsaved {
				t.Errorf("unsaved tab: got %v, want %v", got, c.unsaved)
			}
			if got := strings.Contains(body, "No staged or unsaved changes."); got != !(c.staged || c.unsaved) {
				t.Errorf("empty note: got %v", got)
			}
		})
	}
}

func TestConfigureChangesDiff(t *testing.T) {
	rc := testutil.NewMockFetcher()
	rc.Datastores = map[string]json.RawMessage{
		"startup":   json.RawMessage(cfgA),
		"running":   json.RawMessage(cfgA),
		"candidate": json.RawMessage(cfgB),
	}
	h := &ConfigureHandler{RC: rc, Template: realTemplates(t, nil, "fragments/changes-pane.html")}
	w := httptest.NewRecorder()
	h.Changes(w, httptest.NewRequest(http.MethodGet, "/configure/changes", nil))
	body := w.Body.String()
	for _, want := range []string{
		`<span class="diff-line diff-meta">--- running-config</span>`,
		`<span class="diff-line diff-meta">&#43;&#43;&#43; candidate</span>`,
		`<span class="diff-line diff-del">-  &#34;hostname&#34;: &#34;a&#34;</span>`,
		`<span class="diff-line diff-add">&#43;  &#34;hostname&#34;: &#34;b&#34;</span>`,
		`hx-post="/configure/apply"`,
		`hx-post="/configure/abort"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, `hx-post="/configure/save"`) {
		t.Error("save offered with nothing unsaved")
	}
}

// With the schema loaded, the diff is the one the CLI shows.
func TestConfigureChangesCLIDiff(t *testing.T) {
	rc := testutil.NewMockFetcher()
	running := `{"ietf-system:system": {"hostname": "a", "location": "hallway"}}`
	rc.Datastores = map[string]json.RawMessage{
		"startup":   json.RawMessage(running),
		"running":   json.RawMessage(running),
		"candidate": json.RawMessage(`{"ietf-system:system": {"contact": "me", "hostname": "b"}}`),
	}
	h := &ConfigureHandler{
		RC:       rc,
		Template: realTemplates(t, nil, "fragments/changes-pane.html"),
		Schema:   repoSchema(t, rc),
	}
	w := httptest.NewRecorder()
	h.Changes(w, httptest.NewRequest(http.MethodGet, "/configure/changes", nil))
	body := w.Body.String()

	want := `<div class="config-diff">` +
		`<span class="diff-line diff-ctx">system {</span>` +
		`<span class="diff-line diff-add">&#43;  contact me;</span>` +
		`<span class="diff-line diff-chg">=  hostname b;</span>` +
		`<span class="diff-line diff-del">-  location hallway;</span>` +
		`<span class="diff-line diff-ctx">}</span>` +
		`</div>`
	if !strings.Contains(body, want) {
		t.Errorf("missing %q in:\n%s", want, body)
	}
}

// A user who may not read the candidate has nothing staged.
func TestConfigureChangesCandidateDenied(t *testing.T) {
	rc := testutil.NewMockFetcher()
	rc.Datastores = map[string]json.RawMessage{
		"startup": json.RawMessage(cfgA),
		"running": json.RawMessage(cfgB),
	}
	rc.SetError("ds:candidate", &restconf.Error{StatusCode: http.StatusForbidden})
	h := &ConfigureHandler{RC: rc, Template: realTemplates(t, nil, "fragments/changes-pane.html")}
	w := httptest.NewRecorder()
	h.Changes(w, httptest.NewRequest(http.MethodGet, "/configure/changes", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || strings.Contains(body, `data-changes-panel="staged"`) ||
		!strings.Contains(body, `data-changes-panel="unsaved"`) {
		t.Errorf("status %d, body:\n%s", w.Code, body)
	}
}

func TestConfigureActions(t *testing.T) {
	cases := []struct {
		name    string
		call    func(*ConfigureHandler, http.ResponseWriter, *http.Request)
		copies  []string
		trigger string
	}{
		{"apply", (*ConfigureHandler).Apply, []string{"candidate>running", "running>candidate"},
			`{"cfgReload":"","cfgLogged":"Applied staged changes to running-config"}`},
		{"abort", (*ConfigureHandler).Abort, []string{"running>candidate"},
			`{"cfgReload":"","cfgLogged":"Aborted: candidate reset to running-config"}`},
		{"save", (*ConfigureHandler).Save, []string{"running>startup"},
			`{"cfgLogged":"Saved running-config to startup-config"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rc := testutil.NewMockFetcher()
			h := &ConfigureHandler{RC: rc}
			w := httptest.NewRecorder()
			c.call(h, w, httptest.NewRequest(http.MethodPost, "/configure/"+c.name, nil))
			if w.Code != http.StatusNoContent {
				t.Errorf("status %d", w.Code)
			}
			if !reflect.DeepEqual(rc.Copies, c.copies) {
				t.Errorf("copies %v, want %v", rc.Copies, c.copies)
			}
			if got := w.Header().Get("HX-Trigger"); got != c.trigger {
				t.Errorf("HX-Trigger %q, want %q", got, c.trigger)
			}
			if w.Header().Get("HX-Refresh") != "" {
				t.Error("full page refresh requested")
			}
		})
	}
}

// A candidate that could not be read for another reason says so, where
// the staged changes would be.
func TestConfigureChangesCandidateError(t *testing.T) {
	rc := testutil.NewMockFetcher()
	rc.SetError("ds:candidate", errors.New("timeout"))
	h := &ConfigureHandler{RC: rc, Template: realTemplates(t, nil, "fragments/changes-pane.html")}
	w := httptest.NewRecorder()
	h.Changes(w, httptest.NewRequest(http.MethodGet, "/configure/changes", nil))
	body := w.Body.String()
	if !strings.Contains(body, `data-changes-panel="staged"`) || !strings.Contains(body, "read candidate: timeout") {
		t.Errorf("body:\n%s", body)
	}
}
