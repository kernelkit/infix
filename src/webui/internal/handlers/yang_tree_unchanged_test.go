package handlers

import (
	"testing"

	"infix/webui/internal/schema"
)

func TestLeafUnchanged(t *testing.T) {
	boolean := &schema.Node{Name: "enabled", Kind: "leaf", Type: &schema.TypeInfo{Kind: "boolean"}}
	boolTrue := &schema.Node{Name: "enabled", Kind: "leaf", Default: "true", Type: &schema.TypeInfo{Kind: "boolean"}}
	ident := &schema.Node{Name: "default", Kind: "leaf", Default: "public", Type: &schema.TypeInfo{Kind: "identityref"}}
	num := &schema.Node{Name: "max-file-size", Kind: "leaf", Default: "1024", Type: &schema.TypeInfo{Kind: "uint32"}}
	text := &schema.Node{Name: "contact", Kind: "leaf", Type: &schema.TypeInfo{Kind: "string"}}

	cases := []struct {
		node        *schema.Node
		stored, raw string
		want        bool
	}{
		{boolean, "", "false", true},
		{boolean, "", "true", false},
		{boolTrue, "", "true", true},
		{boolTrue, "true", "false", false},
		{ident, "", "infix-firewall:public", true},
		{ident, "infix-firewall:public", "public", true},
		{ident, "", "infix-firewall:trusted", false},
		{num, "", "1024", true},
		{num, "", "2048", false},
		{num, "2048", "", false},
		{text, "", "", true},
		{text, "ops", "ops", true},
		{text, "ops", "", false},
	}
	for _, c := range cases {
		if got := leafUnchanged(c.node, c.stored, c.raw); got != c.want {
			t.Errorf("%s stored=%q raw=%q: got %v", c.node.Name, c.stored, c.raw, got)
		}
	}
}
