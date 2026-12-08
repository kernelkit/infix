package schema

import (
	"sort"
	"strings"
)

// IdentityOption is a schema-resolved identity/enum value for use in select dropdowns.
type IdentityOption struct {
	Value       string // full identity, e.g. "infix-system:clish" — submitted to RESTCONF
	Label       string // display label with module prefix stripped, e.g. "clish"
	Description string // the enum's or identity's YANG description
	IsDefault   bool   // true if this matches the leaf's YANG default
}

// StripModulePrefix strips the "module:" prefix from an identity or enum value.
func StripModulePrefix(v string) string {
	if i := strings.LastIndex(v, ":"); i >= 0 {
		return v[i+1:]
	}
	return v
}

// SameIdentity reports whether two identityref values name the same
// identity.  A value without a module prefix matches on the name alone.
func SameIdentity(a, b string) bool {
	if a == b {
		return true
	}
	if strings.Contains(a, ":") && strings.Contains(b, ":") {
		return false
	}
	return StripModulePrefix(a) == StripModulePrefix(b)
}

// OptionsFor returns IdentityOption entries for the identityref or enumeration
// leaf at path. Returns nil when schema is unavailable or the leaf has no options.
func OptionsFor(mgr *Manager, path string) []IdentityOption {
	if mgr == nil {
		return nil
	}
	node, err := mgr.NodeAt(path)
	if err != nil || node == nil || node.Type == nil {
		return nil
	}
	values := node.Type.Identities
	if len(values) == 0 {
		values = node.Type.Enums
	}
	// An identity default is written with the module's own prefix, or none
	// at all, so only the name tells.
	def := StripModulePrefix(node.Default)
	desc := valueDescriptions(mgr, path)
	opts := make([]IdentityOption, 0, len(values))
	for _, v := range values {
		opts = append(opts, IdentityOption{
			Value:       v,
			Label:       StripModulePrefix(v),
			Description: Reflow(desc[StripModulePrefix(v)]),
			IsDefault:   def != "" && StripModulePrefix(v) == def,
		})
	}
	return opts
}

// OptionDescriptions maps each option's value to its description.
func OptionDescriptions(opts []IdentityOption) map[string]string {
	m := make(map[string]string, len(opts))
	for _, o := range opts {
		m[o.Value] = o.Description
	}
	return m
}

// valueDescriptions returns the descriptions of a leaf's enum values or
// derived identities, by bare name.
func valueDescriptions(mgr *Manager, path string) map[string]string {
	e, err := mgr.entryAt(path)
	if err != nil || e == nil || e.Type == nil {
		return nil
	}
	if e.Type.Kind == "identityref" {
		desc := map[string]string{}
		for _, id := range e.Type.Identities {
			if d := mgr.t.IdentityDesc[id]; d != "" {
				desc[StripModulePrefix(id)] = d
			}
		}
		return desc
	}
	return e.EnumDesc
}

// RangeBounds splits a YANG range such as "1..100" into its ends; a
// single value or an open end comes back empty on that side.
func RangeBounds(r string) (lo, hi string) {
	r = strings.TrimSpace(r)
	if i := strings.Index(r, ".."); i >= 0 {
		lo, hi = strings.TrimSpace(r[:i]), strings.TrimSpace(r[i+2:])
	} else if r != "" {
		lo, hi = r, r
	}
	if lo == "min" {
		lo = ""
	}
	if hi == "max" {
		hi = ""
	}
	return lo, hi
}

// DescriptionOf returns the YANG description for the leaf at path, or "".
func DescriptionOf(mgr *Manager, path string) string {
	if mgr == nil {
		return ""
	}
	node, err := mgr.NodeAt(path)
	if err != nil || node == nil {
		return ""
	}
	return Reflow(node.Description)
}

// Reflow joins the hard-wrapped lines of a YANG description into one line
// per paragraph.  Paragraphs are separated by a blank line and lines that
// start a list item (- or *) keep their line break.
func Reflow(desc string) string {
	var out strings.Builder
	var para strings.Builder

	flush := func() {
		if para.Len() > 0 {
			if out.Len() > 0 {
				out.WriteString("\n\n")
			}
			out.WriteString(para.String())
			para.Reset()
		}
	}

	for _, line := range strings.Split(desc, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* "):
			if para.Len() > 0 {
				para.WriteString("\n")
			}
			para.WriteString(line)
		case para.Len() > 0:
			para.WriteString(" ")
			para.WriteString(line)
		default:
			para.WriteString(line)
		}
	}
	flush()

	return out.String()
}

// Selected returns the option a select shows for value v: the one it
// names, with or without the module prefix a datastore leaves out for
// the leaf's own module, or the default when v is empty.
func Selected(opts []IdentityOption, v string) string {
	for _, o := range opts {
		if v == "" && o.IsDefault || v != "" && o.Value == v {
			return o.Value
		}
	}
	if v != "" && !strings.Contains(v, ":") {
		for _, o := range opts {
			if o.Label == v {
				return o.Value
			}
		}
	}
	return v
}

// Case is one case of a choice: its name, its when expression if any,
// and the data nodes directly in it.
type Case struct {
	Name  string
	When  string
	Nodes []string
}

// CasesOf returns the cases of the choice named choice in the node at
// path, sorted by name.  Returns nil when the schema is unavailable or
// there is no such choice.
func CasesOf(mgr *Manager, path, choice string) []Case {
	if mgr == nil {
		return nil
	}
	e, err := mgr.entryAt(path)
	if err != nil || e == nil {
		return nil
	}
	var ch *entry
	for _, c := range e.Dir {
		if c.Name == choice && c.IsChoice() {
			ch = c
			break
		}
	}
	if ch == nil {
		return nil
	}
	var cases []Case
	for _, c := range ch.Dir {
		cs := Case{Name: c.Name, When: c.When}
		for _, n := range c.Dir {
			cs.Nodes = append(cs.Nodes, n.Name)
		}
		sort.Strings(cs.Nodes)
		cases = append(cases, cs)
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].Name < cases[j].Name })
	return cases
}
