// SPDX-License-Identifier: MIT

package handlers

import (
	"fmt"
	"regexp"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

// shownLeaf is what a form shows for the leaf at the schema path: the
// stored value, or its YANG default when nothing is stored (stored "").
func shownLeaf(mgr *schema.Manager, path, stored string) (value string, isDefault bool) {
	node := leafAt(mgr, path)
	if node == nil {
		return stored, false
	}
	item := &leafGroupItem{Node: node}
	resolveLeafItem(item, stored)
	return item.CurrentValue, item.UsingDefault
}

// formLeafDefault reports whether raw, submitted for the leaf at the
// schema path, is what shownLeaf gives a form for the unset leaf.  Such
// a value is not written, the leaf is left out or removed.
func formLeafDefault(mgr *schema.Manager, path, raw string) bool {
	node := leafAt(mgr, path)
	return node != nil && node.Kind == "leaf" && leafUnchanged(node, "", raw)
}

// pruneDefaults drops from body, the JSON of the container at the schema
// path, every leaf that formLeafDefault tells is at its default, and
// every container that is left empty, unless its presence is a setting.
func pruneDefaults(mgr *schema.Manager, path string, body map[string]any) {
	for name, v := range body {
		child := path + "/" + name
		if sub, ok := v.(map[string]any); ok {
			pruneDefaults(mgr, child, sub)
			if node := leafAt(mgr, child); len(sub) == 0 && (node == nil || node.Presence == "") {
				delete(body, name)
			}
		} else if formLeafDefault(mgr, child, fmt.Sprint(v)) {
			delete(body, name)
		}
	}
}

// removeUnset adds to p the removal of each of the leaves, which a form
// shows of the container at target, that body, just merged there, left
// out.  What else the container holds is left alone.
func removeUnset(p *restconf.YangPatch, target string, body map[string]any, leaves ...string) {
	for _, leaf := range leaves {
		if _, ok := body[leaf]; !ok {
			p.Remove(target + "/" + leaf)
		}
	}
}

// leafPatternOK reports whether value fits the pattern of the leaf at the
// schema path.  A leaf without one, or not in the schema, takes anything.
func leafPatternOK(mgr *schema.Manager, path, value string) bool {
	node := leafAt(mgr, path)
	if node == nil || node.Type == nil || node.Type.Pattern == "" {
		return true
	}
	re, err := regexp.Compile("^(?:" + node.Type.Pattern + ")$")
	return err != nil || re.MatchString(value)
}

func leafAt(mgr *schema.Manager, path string) *schema.Node {
	if mgr == nil {
		return nil
	}
	node, err := mgr.NodeAt(path)
	if err != nil {
		return nil
	}
	return node
}
