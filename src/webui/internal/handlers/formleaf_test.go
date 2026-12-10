// SPDX-License-Identifier: MIT

package handlers

import (
	"reflect"
	"testing"

	"infix/webui/internal/restconf"
)

func TestAutonegEdit(t *testing.T) {
	on := true
	adv := []string{"ieee802-ethernet-phy-type:pmd-type-100BASE-TX"}
	base := "/ietf-interfaces:interfaces/interface=e1/ieee802-ethernet-interface:ethernet"

	cases := []struct {
		name   string
		enable *bool
		adv    []string
		want   map[string]any // nil: the container is removed
	}{
		{"nothing set", nil, nil, nil},
		{"enable only", &on, nil, map[string]any{"enable": true}},
		{"advertised only", nil, adv, map[string]any{"infix-ethernet-interface:advertised-pmd-types": adv}},
		{"both", &on, adv, map[string]any{"enable": true, "infix-ethernet-interface:advertised-pmd-types": adv}},
	}
	for _, c := range cases {
		p := restconf.NewYangPatch(candidatePath)
		autonegEdit(p, base, c.enable, c.adv)
		if len(p.Edits) != 1 {
			t.Fatalf("%s: %d edits", c.name, len(p.Edits))
		}
		e := p.Edits[0]
		if c.want == nil {
			if e.Op != "remove" {
				t.Errorf("%s: operation %q, want remove", c.name, e.Op)
			}
			continue
		}
		got := e.Value.(map[string]any)["ieee802-ethernet-interface:auto-negotiation"]
		if e.Op != "replace" || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %s %v, want replace %v", c.name, e.Op, got, c.want)
		}
	}
}

func TestFormLeafWithoutSchema(t *testing.T) {
	if v, def := shownLeaf(nil, "/x", "true"); v != "true" || def {
		t.Errorf("shownLeaf: %q %v", v, def)
	}
	if !formLeafUnchanged(nil, "/x", "a", "a") || formLeafUnchanged(nil, "/x", "", "true") {
		t.Error("formLeafUnchanged without a schema must compare stored and raw")
	}
}
