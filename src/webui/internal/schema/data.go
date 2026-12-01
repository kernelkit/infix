// SPDX-License-Identifier: MIT

package schema

// DataNode is the schema of a node in a data tree, found by following
// the member names of the tree's JSON encoding (RFC 7951).  A nil
// DataNode stands for a node the schema does not know; its methods
// return zero values and its children are unknown too.
type DataNode struct {
	e *entry
}

// DataRoot returns the schema of a top-level data node, named
// "module:name" as in JSON.
func (m *Manager) DataRoot(member string) *DataNode {
	if m == nil {
		return nil
	}
	modName, name := splitPrefix(member)
	mod, ok := m.t.Modules[modName]
	if !ok {
		return nil
	}
	return dataNode(findInDir(mod.Dir, name))
}

// Child returns the schema of a child data node, named "name" or
// "module:name" as in JSON.  Choices and cases are skipped, they are
// not part of a data tree.
func (d *DataNode) Child(member string) *DataNode {
	if d == nil {
		return nil
	}
	_, name := splitPrefix(member)
	return dataNode(findInDir(d.e.Dir, name))
}

func dataNode(e *entry) *DataNode {
	if e == nil {
		return nil
	}
	return &DataNode{e: e}
}

// Kind is "container", "list", "leaf" or "leaf-list", empty when unknown.
func (d *DataNode) Kind() string {
	if d == nil {
		return ""
	}
	return d.e.Kind
}

// Keys returns the names of a list's keys, in the order of the key
// statement.
func (d *DataNode) Keys() []string {
	if d == nil {
		return nil
	}
	return d.e.Keys
}

// UserOrdered reports whether a list or leaf-list is "ordered-by user".
func (d *DataNode) UserOrdered() bool {
	return d != nil && d.e.UserOrdered
}

// Type returns the type of a leaf or leaf-list, nil when unknown.
func (d *DataNode) Type() *TypeInfo {
	if d == nil {
		return nil
	}
	return d.e.Type
}

// Presence reports whether a container is a presence container, one
// that means something by existing.
func (d *DataNode) Presence() bool {
	return d != nil && d.e.Presence != ""
}

// Default returns a leaf's default value as the YANG module writes it.
func (d *DataNode) Default() (string, bool) {
	if d == nil || d.e.Default == nil {
		return "", false
	}
	return *d.e.Default, true
}
