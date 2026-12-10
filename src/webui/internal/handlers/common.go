// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"fmt"
	"html/template"
	"log"
	"infix/webui/internal/schema"
	"net/http"
	"strings"

	"encoding/json"
	"errors"
	"infix/webui/internal/restconf"
	"infix/webui/internal/security"
	"net/url"
	"unicode/utf16"
)

// PageData is the base template data passed to every page.
type PageData struct {
	Username     string
	CsrfToken    string
	PageTitle    string
	ActivePage   string
	Capabilities *Capabilities
	// RetryAfter, when > 0, renders a <meta http-equiv="refresh">
	// in the page head with that many seconds. Used by transient
	// fetch failures (e.g. post-upgrade dashboard fetch racing
	// yanger / sysrepo startup) to self-recover without the user
	// having to remember to reload.
	RetryAfter int
	// Loading is set while a page waits for the YANG schema, see
	// awaitSchema.  SchemaPoll is the URL it asks again, SchemaError
	// what went wrong, empty while the first download is on its way.
	Loading     bool
	SchemaPoll  string
	SchemaError string
}

// schemaFailures is what a page says for each step a schema refresh can
// fail at.  The reason, with its paths and addresses, stays in the log.
var schemaFailures = map[schema.Stage]string{
	schema.StageStore: "the web server cannot write its cache directory.  Trying again shortly.",
	schema.StageFetch: "the device did not hand out its YANG modules.  Trying again shortly.",
	schema.StageLoad:  "the YANG modules of the device do not compile.  Log in again to retry.",
}

// awaitSchema returns the schema, nil when there is none yet.  The page
// is then for renderPage as it is, before anything is read from the
// device: all it shows is the "schema-loading" notice, which asks for
// the page again until the schema is there.  Each call retries a refresh
// that failed, also one that left an older schema in place.
func (p *PageData) awaitSchema(c *schema.Cache, r *http.Request) *schema.Manager {
	c.Retry(r.Context())
	mgr := c.Manager()
	if mgr != nil {
		return mgr
	}
	p.Loading = true
	// With the query, a link to a node of the tree keeps its target
	p.SchemaPoll = r.URL.RequestURI()
	p.SchemaError = schemaFailures[c.Failed()]
	return nil
}

// renderPage executes the named page template, or only its content for
// an htmx swap.
func renderPage(w http.ResponseWriter, r *http.Request, tmpl *template.Template, name string, data any) {
	if r.Header.Get("HX-Request") == "true" {
		name = "content"
	}
	if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func csrfToken(ctx context.Context) string {
	return security.TokenFromContext(ctx)
}

// pageContext returns the section ("Status", "Configuration",
// "Maintenance") of an ActivePage slug.  Used to build breadcrumb-style
// browser-tab titles ("Page · Context") and to select the tab in the top
// bar, without each handler having to know where its page lives.
func pageContext(page string) string {
	switch page {
	case "software", "logs", "diagnostics", "backup", "system-control":
		return "Maintenance"
	}
	if strings.HasPrefix(page, "configure-") {
		return "Configuration"
	}
	return "Status"
}

// Section is the top bar tab the page belongs to: "status",
// "configuration" or "maintenance".
func (p PageData) Section() string {
	return strings.ToLower(pageContext(p.ActivePage))
}

func newPageData(w http.ResponseWriter, r *http.Request, page, leaf string) PageData {
	title := leaf
	if ctx := pageContext(page); ctx != "" {
		if leaf == "" {
			title = ctx
		} else {
			title = leaf + " · " + ctx
		}
	}

	// On HTMX swaps only #content is replaced, leaving the <title> element in
	// <head> stale.  Fire a setPageTitle event so the JS listener in app.js
	// can update document.title.  Safe to overwrite any prior HX-Trigger
	// header: only GET handlers reach newPageData, and those don't share
	// response paths with the save-side helpers (renderSaved /
	// renderSaveError) that also use HX-Trigger.
	if r.Header.Get("HX-Request") == "true" {
		hxTrigger(w, "setPageTitle", title)
	}
	return PageData{
		Username:     restconf.CredentialsFromContext(r.Context()).Username,
		CsrfToken:    csrfToken(r.Context()),
		PageTitle:    title,
		ActivePage:   page,
		Capabilities: CapabilitiesFromContext(r.Context()),
	}
}

// IfaceTemplateFuncs is the FuncMap the configure-interfaces template is
// parsed with. Exported so tests can parse the real template the same way.
func IfaceTemplateFuncs() template.FuncMap {
	return template.FuncMap{
		"shortPMD":    ShortenPMD,
		"add":         func(a, b int) int { return a + b },
		"join":        strings.Join,
		"stripPrefix": schema.StripModulePrefix,
		"sameIdentity": schema.SameIdentity,
		"pathEscape":   url.PathEscape,
		"deref": func(v any) any {
			switch p := v.(type) {
			case *bool:
				if p != nil {
					return *p
				}
			case *uint32:
				if p != nil {
					return *p
				}
			case *int:
				if p != nil {
					return *p
				}
			case *uint16:
				if p != nil {
					return *p
				}
			}
			return nil
		},
		// dict lets callers pass keyed args to nested templates, e.g.
		// {{template "foo" (dict "Key" .X "Selected" "")}}.
		"dict": func(values ...any) (map[string]any, error) {
			if len(values)%2 != 0 {
				return nil, fmt.Errorf("dict: odd argument count")
			}
			m := make(map[string]any, len(values)/2)
			for i := 0; i < len(values); i += 2 {
				k, ok := values[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict: non-string key at position %d", i)
				}
				m[k] = values[i+1]
			}
			return m, nil
		},
	}
}

// rcStatus is the status to answer a failed RESTCONF request with: the
// device's own when it answered, 502 when it did not, and 500 when the
// request never left the WebUI.
func rcStatus(err error) int {
	var re *restconf.Error
	if errors.As(err, &re) {
		return re.StatusCode
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return http.StatusBadGateway
	}
	return http.StatusInternalServerError
}

// hxTrigger sets an HX-Trigger header that fires event with a string
// detail. The JSON is escaped to 7-bit ASCII: browsers decode header
// bytes as ISO-8859-1, so raw UTF-8 (an en dash in a range, a middle dot
// in a title) arrives as mojibake in the event.
func hxTrigger(w http.ResponseWriter, event, value string) {
	w.Header().Set("HX-Trigger", `{"`+event+`":`+asciiJSON(value)+`}`)
}

// hxTriggers sets an HX-Trigger header that fires several events, given
// as event, value pairs.
func hxTriggers(w http.ResponseWriter, pairs ...string) {
	var sb strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`"` + pairs[i] + `":` + asciiJSON(pairs[i+1]))
	}
	w.Header().Set("HX-Trigger", "{"+sb.String()+"}")
}

func asciiJSON(s string) string {
	b, _ := json.Marshal(s)
	var sb strings.Builder
	for _, r := range string(b) {
		switch {
		case r < 0x80:
			sb.WriteRune(r)
		case r > 0xFFFF:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&sb, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&sb, `\u%04x`, r)
		}
	}
	return sb.String()
}
