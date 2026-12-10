// SPDX-License-Identifier: MIT

package handlers

import "infix/webui/internal/schema"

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

// formLeafUnchanged reports whether raw, submitted for the leaf at the
// schema path, is what shownLeaf gave the form.  Such a value is not
// written: it would store a default nobody chose.
func formLeafUnchanged(mgr *schema.Manager, path, stored, raw string) bool {
	node := leafAt(mgr, path)
	if node == nil {
		return stored == raw
	}
	return leafUnchanged(node, stored, raw)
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
