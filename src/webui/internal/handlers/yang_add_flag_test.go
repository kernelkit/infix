package handlers

import (
	"bytes"
	"html/template"
	"os"
	"reflect"
	"strings"
	"testing"

	"infix/webui/internal/schema"
)

func TestAddFormFlags(t *testing.T) {
	tmpl := template.Must(template.New("frag").Funcs(template.FuncMap{"stripPrefix": schema.StripModulePrefix, "sameIdentity": schema.SameIdentity}).
		ParseFS(os.DirFS("../../templates"), "fragments/yang-list-table.html", "layouts/icons.html"))

	for _, tc := range []struct {
		node      schema.Node
		want, not []string
	}{
		{schema.Node{Name: "iburst", Default: "false", Type: &schema.TypeInfo{Kind: "boolean"}},
			[]string{`<select class="cfg-input" name="iburst"`, `<option value="">iburst (false)</option>`}, nil},
		{schema.Node{Name: "on", Mandatory: true, Type: &schema.TypeInfo{Kind: "boolean"}},
			[]string{`name="on"`}, []string{`<option value="">`}},
		{schema.Node{Name: "hidden", Type: &schema.TypeInfo{Kind: "empty"}},
			[]string{`<input type="checkbox" name="hidden" value="on">`}, nil},
	} {
		var b bytes.Buffer
		if err := tmpl.ExecuteTemplate(&b, "yang-add-flag", &listTableColumn{Node: &tc.node}); err != nil {
			t.Fatal(err)
		}
		for _, w := range tc.want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %s in %s", tc.node.Name, w, b.String())
			}
		}
		for _, n := range tc.not {
			if strings.Contains(b.String(), n) {
				t.Errorf("%s: has %s", tc.node.Name, n)
			}
		}
	}

	if got := coerceLeafValue("on", &schema.Node{Type: &schema.TypeInfo{Kind: "empty"}}); !reflect.DeepEqual(got, []any{nil}) {
		t.Errorf("empty coerced to %#v", got)
	}
}
