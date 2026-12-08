// SPDX-License-Identifier: MIT

package handlers

import (
	"testing"

	"infix/webui/internal/schema"
)

func TestLeafListValuesShowAsSelected(t *testing.T) {
	vals := flattenNodeValues([]byte(`{"enabled":true,"hostkey":["genkey","gencert"],"listen":[{"name":"ipv4"}]}`))
	if vals["hostkey"] != "genkey\ngencert" {
		t.Errorf("hostkey %q", vals["hostkey"])
	}
	if _, ok := vals["listen"]; ok {
		t.Error("a list is not a leaf-list")
	}

	item := &leafGroupItem{
		Node:          &schema.Node{Name: "hostkey", Kind: "leaf-list", Type: &schema.TypeInfo{Kind: "leafref"}},
		LeafrefValues: []string{"gencert", "genkey", "other"},
	}
	setLeafListChoices(item, vals["hostkey"])
	var sel []string
	for _, c := range item.Choices {
		if c.Selected {
			sel = append(sel, c.Value)
		}
	}
	if len(item.Choices) != 3 || len(sel) != 2 || sel[0] != "gencert" || sel[1] != "genkey" {
		t.Errorf("choices %+v", item.Choices)
	}
}
