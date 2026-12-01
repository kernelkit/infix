// SPDX-License-Identifier: MIT

// Package clidiff renders the difference between two configurations the
// way the CLI's diff command does: the changed nodes with the nodes that
// lead to them, in the syntax of show, each changed line prefixed with
// "+" (created), "-" (deleted) or "=" (value replaced).
//
// The CLI gets there with lyd_diff_siblings() and the show functions of
// klish-plugin-sysrepo, see show.c there.  This package does the same on
// the JSON encoding (RFC 7951) of the two datastores, with the YANG
// schema telling lists from leaf-lists, naming the keys of a list and
// saying which lists the user orders.
//
// The datastores are to be read with "with-defaults=explicit", so they
// hold what was set and nothing else, like the trees the CLI compares.
// One thing is not the CLI's: a leaf set to its default value where the
// other side has no value is not a change here.  The CLI shows it, but
// a datastore copied over RESTCONF loses such leaves, and every one of
// them would show up as a change nobody made.  Inside a list entry or a
// presence container that only one side has, they are shown.
package clidiff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"infix/webui/internal/schema"
)

// Operations of a line.  None is a node that only leads to a change.
const (
	None    = byte(0)
	Create  = byte('+')
	Delete  = byte('-')
	Replace = byte('=')
)

// Line is one line of the diff.  Text holds the whole line as the CLI
// prints it, the operation's character included.
type Line struct {
	Op   byte
	Text string
}

// indent is the CLI's "Indent" setting, see infix.xml.
const indent = 2

// Diff returns the lines that turn the configuration from into to, none
// when they are the same.  Both are JSON documents of a whole datastore.
// A nil mgr works, with the shape of the JSON standing in for the schema.
func Diff(mgr *schema.Manager, from, to []byte) ([]Line, error) {
	a, err := parse(from)
	if err != nil {
		return nil, fmt.Errorf("from: %w", err)
	}
	b, err := parse(to)
	if err != nil {
		return nil, fmt.Errorf("to: %w", err)
	}
	if a.kind != object || b.kind != object {
		return nil, fmt.Errorf("a datastore is a JSON object")
	}

	d := differ{mgr: mgr}
	var out []Line
	for _, n := range d.members(nil, true, a, b, false) {
		out = n.print(out, 0)
	}
	return out, nil
}

// ---- JSON, with the order of an object's members kept ----

const (
	object = iota
	array
	scalar
)

type value struct {
	kind  int
	names []string // object: member names, in document order
	vals  []*value // object: member values; array: items
	text  string   // scalar: a string's content, else the literal
	null  bool     // scalar: null
}

func (v *value) member(name string) *value {
	for i, n := range v.names {
		if n == name {
			return v.vals[i]
		}
	}
	return nil
}

func parse(data []byte) (*value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing data after the JSON document")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (*value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			v := &value{kind: object}
			for dec.More() {
				name, err := dec.Token()
				if err != nil {
					return nil, err
				}
				val, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				v.names = append(v.names, name.(string))
				v.vals = append(v.vals, val)
			}
			_, err := dec.Token()
			return v, err
		case '[':
			v := &value{kind: array}
			for dec.More() {
				val, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				v.vals = append(v.vals, val)
			}
			_, err := dec.Token()
			return v, err
		}
		return nil, fmt.Errorf("unexpected %q", t)
	case string:
		return &value{kind: scalar, text: t}, nil
	case json.Number:
		return &value{kind: scalar, text: t.String()}, nil
	case bool:
		if t {
			return &value{kind: scalar, text: "true"}, nil
		}
		return &value{kind: scalar, text: "false"}, nil
	}
	return &value{kind: scalar, null: true}, nil
}

// ---- the diff tree ----

const (
	container = iota
	list
	leaf
	leafList
)

type key struct {
	name string
	text string // as printed
}

type node struct {
	op       byte
	kind     int
	name     string
	keys     []key   // list
	text     string  // leaf, leaf-list: the value as printed
	empty    bool    // leaf of type empty, printed without a value
	sortKey  string  // list, leaf-list: what the CLI sorts on
	children []*node // container, list
}

type differ struct {
	mgr *schema.Manager
}

func (d *differ) schema(parent *schema.DataNode, top bool, name string) *schema.DataNode {
	if top {
		return d.mgr.DataRoot(name)
	}
	return parent.Child(name)
}

// members compares the members of two objects.  Either may be nil, for
// a subtree that only one side has.  With all set, a leaf that only one
// side has counts also when it holds its default value.
func (d *differ) members(parent *schema.DataNode, top bool, a, b *value, all bool) []*node {
	var an, bn []string
	if a != nil {
		an = a.names
	}
	if b != nil {
		bn = b.names
	}

	var out []*node
	for _, name := range mergeOrder(an, bn) {
		var av, bv *value
		if a != nil {
			av = a.member(name)
		}
		if b != nil {
			bv = b.member(name)
		}
		out = append(out, d.member(d.schema(parent, top, name), localName(name), av, bv, all)...)
	}
	return out
}

// member compares one member, absent on a side when its value is nil.
func (d *differ) member(sch *schema.DataNode, name string, a, b *value, all bool) []*node {
	shape := a
	if b != nil {
		shape = b
	}

	switch kindOf(sch, shape) {
	case container:
		if (a != nil && a.kind != object) || (b != nil && b.kind != object) {
			return nil
		}
		// A container without presence is there whenever its parent
		// is, so it is no change by itself, and one that holds nothing
		// is as good as absent
		if d.blank(sch, a) {
			a = nil
		}
		if d.blank(sch, b) {
			b = nil
		}
		if a == nil && b == nil {
			return nil
		}
		n := &node{kind: container, name: name, op: whole(a, b)}
		n.children = d.members(sch, false, a, b, all || (n.op != None && sch.Presence()))
		if len(n.children) == 0 && (n.op == None || !sch.Presence()) {
			return nil
		}
		return inherit([]*node{n})

	case list:
		return d.list(sch, name, a, b, all)

	case leafList:
		return d.leafList(sch, name, a, b)
	}

	n := &node{kind: leaf, name: name, op: whole(a, b)}
	if n.op == None {
		if leafText(a) == leafText(b) {
			return nil
		}
		n.op = Replace
	} else if !all && isDefault(sch, shape) {
		return nil
	}
	n.text, n.empty = printed(sch, shape)
	return []*node{n}
}

// blank reports whether a container holds nothing that was set: it has
// no presence, and neither has anything in it.  An explicit read gives
// such containers as empty objects.
func (d *differ) blank(sch *schema.DataNode, v *value) bool {
	if v == nil || v.kind != object || sch.Presence() {
		return false
	}
	for i, name := range v.names {
		child := sch.Child(name)
		if kindOf(child, v.vals[i]) != container || !d.blank(child, v.vals[i]) {
			return false
		}
	}
	return true
}

// whole is the operation of a node from which sides have it.
func whole(a, b *value) byte {
	switch {
	case a == nil:
		return Create
	case b == nil:
		return Delete
	}
	return None
}

// inherit hands a created or deleted node's operation down to all of
// its descendants, as the CLI does when it prints them.
func inherit(nodes []*node) []*node {
	for _, n := range nodes {
		if n.op == Create || n.op == Delete {
			n.apply(n.op)
		}
	}
	return nodes
}

func (n *node) apply(op byte) {
	n.op = op
	for _, c := range n.children {
		c.apply(op)
	}
}

func (d *differ) list(sch *schema.DataNode, name string, a, b *value, all bool) []*node {
	keys := sch.Keys()
	ident := func(e *value) string {
		var sb strings.Builder
		for i, k := range keyNames(keys, e) {
			if i > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(leafText(e.member(k)))
		}
		return sb.String()
	}
	entries := func(v *value) (ids []string, byID map[string]*value) {
		byID = map[string]*value{}
		if v == nil || v.kind != array {
			return
		}
		for _, e := range v.vals {
			if e.kind != object {
				continue
			}
			id := ident(e)
			ids = append(ids, id)
			byID[id] = e
		}
		return
	}

	aIDs, aBy := entries(a)
	bIDs, bBy := entries(b)

	order, moved := entryOrder(sch, aIDs, bIDs)

	var out []*node
	for _, id := range order {
		ea, eb := aBy[id], bBy[id]
		shape := ea
		if eb != nil {
			shape = eb
		}

		n := &node{kind: list, name: name, op: whole(ea, eb), sortKey: id}
		if moved[id] {
			n.op = Replace
		}
		knames := keyNames(keys, shape)
		for _, k := range knames {
			text, _ := printed(sch.Child(k), shape.member(k))
			n.keys = append(n.keys, key{name: localName(k), text: text})
		}
		n.children = d.members(sch, false, without(ea, knames), without(eb, knames),
			all || n.op == Create || n.op == Delete)
		if n.op == None && len(n.children) == 0 {
			continue
		}
		out = append(out, n)
	}
	return inherit(sorted(sch, out))
}

func (d *differ) leafList(sch *schema.DataNode, name string, a, b *value) []*node {
	items := func(v *value) (ids []string, byID map[string]*value) {
		byID = map[string]*value{}
		if v == nil || v.kind != array {
			return
		}
		for _, e := range v.vals {
			if e.kind != scalar {
				continue
			}
			ids = append(ids, e.text)
			byID[e.text] = e
		}
		return
	}

	aIDs, aBy := items(a)
	bIDs, bBy := items(b)

	order, moved := entryOrder(sch, aIDs, bIDs)

	var out []*node
	for _, id := range order {
		ea, eb := aBy[id], bBy[id]
		if ea != nil && eb != nil && !moved[id] {
			continue
		}
		shape := ea
		if eb != nil {
			shape = eb
		}
		n := &node{kind: leafList, name: name, op: whole(ea, eb), sortKey: id}
		if moved[id] {
			n.op = Replace
		}
		n.text, _ = printed(sch, shape)
		out = append(out, n)
	}
	return sorted(sch, out)
}

// entryOrder is the order to print the entries of a list or leaf-list
// in, a holding those of the one side and b those of the other.  Where
// the user orders them it also tells which entries were moved.
func entryOrder(sch *schema.DataNode, a, b []string) ([]string, map[string]bool) {
	if !sch.UserOrdered() {
		return mergeOrder(a, b), nil
	}
	return userOrder(a, b)
}

// userOrder does what lyd_diff_siblings() does with entries the user
// orders.  The entries only a has are deleted first.  Then those of b
// are taken in order: one that a lacks is created in its place, and one
// that is not in its place by then is moved there.  So when the last of
// four entries is made the first, that one is moved, and not the three
// it passed.
//
// The diff holds the deleted entries and those that stayed in place, in
// the order of a, then the created and the moved ones, in that of b.
func userOrder(a, b []string) (order []string, moved map[string]bool) {
	inA := make(map[string]bool, len(a))
	for _, id := range a {
		inA[id] = true
	}
	inB := make(map[string]bool, len(b))
	for _, id := range b {
		inB[id] = true
	}

	work := make([]string, 0, len(a)+len(b))
	for _, id := range a {
		if inB[id] {
			work = append(work, id)
		}
	}
	moved = map[string]bool{}
	for i, id := range b {
		switch {
		case !inA[id]:
			work = append(work, "")
			copy(work[i+1:], work[i:])
			work[i] = id
		case i < len(work) && work[i] != id:
			at := i + 1
			for at < len(work) && work[at] != id {
				at++
			}
			if at == len(work) {
				continue // listed twice, which a configuration never does
			}
			copy(work[i+1:at+1], work[i:at])
			work[i] = id
			moved[id] = true
		}
	}

	for _, id := range a {
		if !inB[id] || !moved[id] {
			order = append(order, id)
		}
	}
	for _, id := range b {
		if !inA[id] || moved[id] {
			order = append(order, id)
		}
	}
	return order, moved
}

// sorted puts the entries of a list or leaf-list the system orders in
// the CLI's order.  The user's order is kept as it is.
func sorted(sch *schema.DataNode, nodes []*node) []*node {
	if sch.UserOrdered() {
		return nodes
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		return numCmp(nodes[i].sortKey, nodes[j].sortKey) < 0
	})
	return nodes
}

// kindOf is the kind of a node from its schema, or from the shape of
// its JSON value when the schema does not know it.
func kindOf(sch *schema.DataNode, v *value) int {
	switch sch.Kind() {
	case "container":
		return container
	case "list":
		return list
	case "leaf":
		return leaf
	case "leaf-list":
		return leafList
	}

	switch {
	case v.kind == object:
		return container
	case v.kind == scalar:
		return leaf
	case len(v.vals) == 1 && v.vals[0].kind == scalar && v.vals[0].null:
		return leaf // type empty, [null]
	case len(v.vals) > 0 && v.vals[0].kind == object:
		return list
	}
	return leafList
}

// keyNames returns the member names of an entry's keys.  A list unknown
// to the schema is taken to be keyed on its first leaf.
func keyNames(keys []string, entry *value) []string {
	if len(keys) == 0 {
		for i, v := range entry.vals {
			if v.kind == scalar {
				return entry.names[i : i+1]
			}
		}
		return nil
	}

	out := make([]string, 0, len(keys))
	for _, k := range keys {
		for _, name := range entry.names {
			if localName(name) == k {
				out = append(out, name)
				break
			}
		}
	}
	return out
}

// without returns an object less the named members, nil for nil.
func without(v *value, names []string) *value {
	if v == nil {
		return nil
	}
	out := &value{kind: object}
next:
	for i, name := range v.names {
		for _, skip := range names {
			if name == skip {
				continue next
			}
		}
		out.names = append(out.names, name)
		out.vals = append(out.vals, v.vals[i])
	}
	return out
}

// mergeOrder returns the names of both sides in one order: that of b,
// with a name only a has placed after the name it follows in a.  Data
// nodes come in schema order on both sides, so this is schema order too,
// as far as the two sides tell.  Where they do not, a node of the
// parent's own module goes before one an augment added, which is named
// "module:name": that is the order libyang keeps them in.
func mergeOrder(a, b []string) []string {
	out := append(make([]string, 0, len(b)), b...)
	have := make(map[string]bool, len(b))
	for _, name := range b {
		have[name] = true
	}
	inA := make(map[string]bool, len(a))
	for _, name := range a {
		inA[name] = true
	}
	augmented := func(name string) bool { return strings.IndexByte(name, ':') >= 0 }

	prev := ""
	for i, name := range a {
		if !have[name] {
			at := 0
			if i > 0 {
				for at = 0; at < len(out) && out[at] != prev; at++ {
				}
				at++
			}
			if augmented(name) {
				for at < len(out) && !inA[out[at]] && !augmented(out[at]) {
					at++
				}
			}
			out = append(out, "")
			copy(out[at+1:], out[at:])
			out[at] = name
			have[name] = true
		}
		prev = name
	}
	return out
}

func localName(name string) string {
	if i := strings.IndexByte(name, ':'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// leafText is a leaf's value for comparing, empty for none.
func leafText(v *value) string {
	if v == nil || v.kind != scalar {
		return ""
	}
	return v.text
}

// isDefault reports whether a leaf holds its default value.
func isDefault(sch *schema.DataNode, v *value) bool {
	def, ok := sch.Default()
	if !ok || v == nil || v.kind != scalar {
		return false
	}
	if t := sch.Type(); t != nil && t.Kind == "identityref" {
		return localName(def) == localName(v.text)
	}
	return def == v.text
}

// printed is a leaf's value the way the CLI prints it, see
// klyd_node_value(): an identity without its module, special characters
// escaped, and in quotes when it holds a space.  A leaf of type empty
// has no value.
func printed(sch *schema.DataNode, v *value) (text string, empty bool) {
	if v == nil {
		return "", false
	}
	if v.kind == array {
		return "", true // [null]
	}

	raw := v.text
	if t := sch.Type(); t != nil && t.Kind == "identityref" {
		raw = localName(raw)
	}
	esc := cEscape(raw)
	if strings.IndexByte(raw, ' ') >= 0 {
		esc = `"` + esc + `"`
	}
	return esc, false
}

// cEscape is faux_str_c_esc().
func cEscape(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\n':
			sb.WriteString(`\n`)
		case c == '"':
			sb.WriteString(`\"`)
		case c == '\\':
			sb.WriteString(`\\`)
		case c == '\'':
			sb.WriteString(`\'`)
		case c == '\r':
			sb.WriteString(`\r`)
		case c == '\t':
			sb.WriteString(`\t`)
		case c < 0x20:
			fmt.Fprintf(&sb, `\x%02x`, c)
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// numCmp is faux_str_numcmp(): strings compared byte by byte, except
// that runs of digits compare as numbers.
func numCmp(a, b string) int {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if digit(a[i]) && digit(b[j]) {
			si, sj := i, j
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			na := strings.TrimLeft(a[si:i], "0")
			nb := strings.TrimLeft(b[sj:j], "0")
			if len(na) != len(nb) {
				return len(na) - len(nb)
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		if a[i] != b[j] {
			return int(a[i]) - int(b[j])
		}
		i++
		j++
	}
	return (len(a) - i) - (len(b) - j)
}

// ---- printing, see show_container(), show_list() and show_leaf() ----

func (n *node) print(out []Line, level int) []Line {
	var sb strings.Builder
	if n.op != None {
		sb.WriteByte(n.op)
	}
	pad := strings.Repeat(" ", level*indent)
	sb.WriteString(pad)
	sb.WriteString(n.name)

	switch n.kind {
	case leaf, leafList:
		if !n.empty {
			sb.WriteByte(' ')
			sb.WriteString(n.text)
		}
		sb.WriteByte(';')
		return append(out, Line{Op: n.op, Text: sb.String()})

	case list:
		for i, k := range n.keys {
			if i > 0 {
				sb.WriteByte(' ')
				sb.WriteString(k.name)
			}
			sb.WriteByte(' ')
			sb.WriteString(k.text)
		}
	}

	// A node without children gets neither brackets nor a semicolon
	if len(n.children) == 0 {
		return append(out, Line{Op: n.op, Text: sb.String()})
	}

	sb.WriteString(" {")
	out = append(out, Line{Op: n.op, Text: sb.String()})
	for _, c := range n.children {
		out = c.print(out, level+1)
	}

	end := pad + "}"
	if n.op != None {
		end = string(n.op) + end
	}
	return append(out, Line{Op: n.op, Text: end})
}
