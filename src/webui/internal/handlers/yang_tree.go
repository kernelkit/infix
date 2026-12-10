// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

// SchemaHandler serves YANG schema queries as JSON (used by the tree UI and
// for direct API access / testing).
type SchemaHandler struct {
	Cache *schema.Cache
}

// Schema serves GET /api/schema?path=<restconf-path>
// Returns a single Node (without children) as JSON.
func (h *SchemaHandler) Schema(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}

	node, err := mgr.NodeAt(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(node)
}

// Children serves GET /api/schema/children?path=<restconf-path>
// Returns a JSON array of direct child Nodes.
func (h *SchemaHandler) Children(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}

	nodes, err := mgr.Children(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(nodes)
}

// ─── Tree UI handler ─────────────────────────────────────────────────────────

// TreeHandler serves the YANG tree navigation UI pages and HTMX fragments.
type TreeHandler struct {
	Cache    *schema.Cache
	RC       restconf.Fetcher
	PageTmpl *template.Template
	FragTmpl *template.Template
	ReadOnly bool // true for the status/operational tree; suppresses all writes
}

// treeNodeData wraps a schema.Node with live presence-state from the datastore.
// Exists is only meaningful when Node.Presence != "".
// TreeBase is the URL prefix for tree HTMX requests ("/configure/tree" or "/status/tree").
type treeNodeData struct {
	*schema.Node
	Exists   bool
	TreeBase string
}

type yangTreePageData struct {
	PageData
	Nodes       []*treeNodeData
	InitialPath string // non-empty: auto-load this node in the right pane on page load
	ReadOnly    bool   // true for the operational status tree
	TreeBase    string // URL prefix: "/configure/tree" or "/status/tree"
}

// nodeDetailData is the template data for the yang-node-detail fragment.
type nodeDetailData struct {
	*schema.Node
	CurrentValue  string
	UsingDefault  bool // true when CurrentValue is the YANG default, not an explicit candidate value
	IsBinary      bool // true when the leaf is binary type and CurrentValue holds decoded text
	LeafrefValues []string
	SavedOK       bool
	Error         string
	ReadOnly      bool
}

// leafGroupData is the template data for yang-leaf-group: a container or
// list-instance rendered as an auto-generated "level page".  It shows direct
// leaf children as an inline editable form, and structural children (sub-containers
// and lists) as clickable navigation items below.
type leafGroupData struct {
	Path             string
	ParentPath       string           // set when rendered as an inline sub-container
	Name             string           // display name of the parent node
	Kind             string           // "container" or "list-instance"
	Presence         string           // non-empty for presence containers (YANG presence stmt)
	Exists           bool             // only meaningful when Presence != ""; true = present in datastore
	// CanDelete is true for any non-presence container that currently
	// has data and isn't being rendered read-only. The template renders
	// a "Delete" button in the card header that DELETEs the whole
	// subtree — the only way out for non-presence containers with a
	// mandatory leaf (bridge-port, lag-port), and a generally useful
	// affordance for clearing IPv4/IPv6 etc. wholesale.
	CanDelete        bool
	Leaves           []*leafGroupItem
	InlineLists      []*listTableData  // simple sub-lists shown inline as tables
	InlineContainers []*leafGroupData  // flat sub-containers (all-leaf) shown inline
	SubNodes         []*schema.Node   // complex containers/lists → navigation buttons
	SavedOK          bool
	Error            string
	ReadOnly         bool
}

// listTableColumn is a schema Node with an optional display-name override,
// used so column headers can differ from the YANG leaf name (e.g. "hidden-*"
// presence leaves are shown without the "hidden-" prefix in the heading).
type listTableColumn struct {
	*schema.Node
	DisplayName string
}

// listTableData is the template data for yang-list-table.
type listTableData struct {
	Path        string
	ParentPath  string // set when rendered inline inside a container leaf-group
	Name        string
	Keys        []string
	Columns     []*listTableColumn // display columns (binary excluded to keep table readable)
	FormColumns []*listTableColumn // all leaf columns including binary, used by the add-row form
	Rows        []listTableRow
	Complex     bool // has nested containers/lists; rows navigate to a full detail page
	SavedOK     bool
	Error       string
	ReadOnly    bool
}

// listTableRow holds one instance's display path and column values.
type listTableRow struct {
	InstancePath string
	InstanceName string // key value(s) for display
	Values       map[string]string
}

// listAddData is the template data for yang-list-add: the add-row form.
type listAddData struct {
	Path       string
	ParentPath string // set when opened from an inline list
	Name       string
	Keys       []string
	Columns    []*schema.Node
	Error      string
}

// leafGroupItem holds a single leaf's schema node and its current candidate value.
type leafGroupItem struct {
	*schema.Node
	CurrentValue  string
	UsingDefault  bool
	IsBinary      bool   // leaf has binary type
	HasBinary     bool   // a value is present (even if non-decodable to text, e.g. DER keys)
	RawBase64     string // raw RESTCONF base64 value, populated when HasBinary && !CurrentValue
	LeafrefValues []string
	Values        []string     // leaf-list entries
	Choices       []leafChoice // leaf-list options, when the type has a fixed set
}

// leafChoice is one option of a leaf-list multi-select.
type leafChoice struct {
	Value, Label string
	Selected     bool
}

// Overview serves GET /configure/tree (or /status/tree for ReadOnly mode).
// When path is set the right pane auto-loads the node on page load.
func (h *TreeHandler) Overview(w http.ResponseWriter, r *http.Request) {
	activePage := "configure-tree"
	title := "Edit all"
	if h.ReadOnly {
		activePage = "status-tree"
		title = "View all"
	}
	base := h.treeBase()
	data := yangTreePageData{
		PageData:    newPageData(w, r, activePage, title),
		InitialPath: r.URL.Query().Get("path"),
		ReadOnly:    h.ReadOnly,
		TreeBase:    base,
	}

	if mgr := data.awaitSchema(h.Cache, r); mgr != nil {
		nodes, err := h.childrenFunc(mgr)("/")
		if err == nil {
			treeNodes := make([]*treeNodeData, len(nodes))
			for i, n := range nodes {
				treeNodes[i] = &treeNodeData{Node: n, Exists: true, TreeBase: base}
			}
			data.Nodes = treeNodes
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		h.PageTmpl.ExecuteTemplate(w, "content", data)
	} else {
		h.PageTmpl.ExecuteTemplate(w, "yang-tree.html", data)
	}
}

// TreeChildren serves GET /configure/tree/children?path=...
// For plain list paths (no key predicate) it returns the actual instances from
// the candidate datastore. For everything else it returns schema children.
func (h *TreeHandler) TreeChildren(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}

	// For a plain list path (no key predicate in the *last* segment), show data
	// instances rather than the schema template.  Check only the last segment so
	// that paths like /…/interface=br0/ietf-ip:ipv4/address are not excluded.
	lastSeg := path
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		lastSeg = path[i+1:]
	}
	base := h.treeBase()
	if !strings.ContainsAny(lastSeg, "[=") {
		if node, err := mgr.NodeAt(path); err == nil && node.Kind == "list" {
			instances := h.fetchListInstances(r, path, node)
			treeNodes := make([]*treeNodeData, len(instances))
			for i, n := range instances {
				treeNodes[i] = &treeNodeData{Node: n, Exists: true, TreeBase: base}
			}
			h.FragTmpl.ExecuteTemplate(w, "yang-tree-nodes", treeNodes)
			return
		}
	}

	childFn := h.childrenFunc(mgr)
	nodes, err := childFn(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// For list instances, fetch live data so when conditions can be evaluated.
	// For bare schema paths (no instance key) values stays nil → conservative.
	var values map[string]string
	if strings.ContainsAny(lastSeg, "[=") {
		values = h.fetchNodeValues(r, path)
	}

	// Filter out nodes that are inlined in the detail pane (simple lists and
	// flat containers) so they don't clutter the tree.  Also hide nodes whose
	// when condition is not satisfied by the current instance data.
	var visible []*schema.Node
	for _, n := range nodes {
		if n.When != "" && !schema.EvaluateWhen(mgr, n.When, values) {
			continue
		}
		if n.Kind == "list" || n.Kind == "container" {
			kids, _ := childFn(n.Path)
			if isSimpleList(kids) {
				continue
			}
		}
		visible = append(visible, n)
	}
	h.FragTmpl.ExecuteTemplate(w, "yang-tree-nodes", h.resolvePresenceState(r, path, visible))
}

// resolvePresenceState wraps schema nodes in treeNodeData.
// Existence is not checked here — presence toggle lives in the right-pane card header
// and is only resolved lazily when a node is selected (see TreeNode/checkPresenceExists).
func (h *TreeHandler) resolvePresenceState(r *http.Request, parentPath string, nodes []*schema.Node) []*treeNodeData {
	base := h.treeBase()
	result := make([]*treeNodeData, len(nodes))
	for i, n := range nodes {
		result[i] = &treeNodeData{Node: n, TreeBase: base}
	}
	return result
}

// treeBase returns the URL prefix for this handler's tree routes.
func (h *TreeHandler) treeBase() string {
	if h.ReadOnly {
		return "/status/tree"
	}
	return "/configure/tree"
}

func (h *TreeHandler) childrenFunc(mgr *schema.Manager) func(string) ([]*schema.Node, error) {
	if h.ReadOnly {
		return mgr.ChildrenAll
	}
	return mgr.Children
}

// fetchData fetches from the candidate datastore in config mode, or from /data
// (operational) in ReadOnly mode. In config mode it falls back to /data on error.
func (h *TreeHandler) fetchData(r *http.Request, path string) ([]byte, error) {
	if h.ReadOnly {
		return h.RC.GetRaw(r.Context(), "/data"+path)
	}
	data, err := h.RC.GetRaw(r.Context(), candidateDS+path)
	if err != nil {
		return h.RC.GetRaw(r.Context(), "/data"+path)
	}
	return data, nil
}

// checkPresenceExists reports whether the YANG presence container at path
// currently exists in the candidate (or running) datastore.
func (h *TreeHandler) checkPresenceExists(r *http.Request, path string) bool {
	_, err := h.fetchData(r, path)
	return err == nil
}

// fetchListInstances queries the candidate (fallback: running) for a list
// node and returns one schema.Node per instance, using the key values to
// build RESTCONF key predicates for the path.
//
// rousette always wraps GET responses in the full module-root hierarchy, so
// we can GET the parent path and then use navigateToNode with the full list
// path to reach the list array directly.
func (h *TreeHandler) fetchListInstances(r *http.Request, path string, listNode *schema.Node) []*schema.Node {
	items := h.fetchListItems(r, path)
	var nodes []*schema.Node
	for _, item := range items {
		// Build RESTCONF key predicate: "=val" or "=val1,val2".
		pred := buildKeyPredicate(item, listNode.Keys)
		instancePath := path + pred
		// Display name is the key value(s) without the leading "=".
		displayName, err := url.PathUnescape(pred[1:])
		if err != nil {
			displayName = pred[1:]
		}

		nodes = append(nodes, &schema.Node{
			Path:   instancePath,
			Name:   displayName,
			Kind:   "list-instance",
			Config: listNode.Config,
			Keys:   listNode.Keys,
		})
	}
	// Natural sort: eth2 before eth10.
	sort.Slice(nodes, func(i, j int) bool {
		return naturalLess(nodes[i].Name, nodes[j].Name)
	})
	return nodes
}

// fetchListItems returns the entries of the list at path, each an object
// of its members.
func (h *TreeHandler) fetchListItems(r *http.Request, path string) []map[string]json.RawMessage {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	parentPath := "/" + strings.Join(segs[:len(segs)-1], "/")
	if len(segs) < 2 {
		parentPath = path
	}

	data, err := h.fetchData(r, parentPath)
	if err != nil {
		log.Printf("yang-tree: list GET %s: %v", parentPath, err)
		return nil
	}

	// Navigate directly to the list array using the full path. An absent key
	// in the RESTCONF response just means the list has no entries — silent
	// return, not an error.
	rawItems := navigateToNode(data, path)
	if rawItems == nil {
		return nil
	}

	var items []map[string]json.RawMessage
	if err := json.Unmarshal(rawItems, &items); err != nil {
		log.Printf("yang-tree: list items unmarshal %s: %v", path, err)
		return nil
	}
	return items
}

// buildKeyPredicate constructs a RESTCONF list-key predicate from a JSON
// object and a list of key names (RFC 8040 §3.5.3).
// Single key:    "=eth0"
// Composite key: "=default,ipv4"
func buildKeyPredicate(item map[string]json.RawMessage, keys []string) string {
	var vals []string
	for _, key := range keys {
		raw, ok := item[key]
		if !ok {
			// Try with module prefix (RESTCONF may qualify key names).
			for k, v := range item {
				if k == key || strings.HasSuffix(k, ":"+key) {
					raw = v
					ok = true
					break
				}
			}
		}
		s := "?"
		if ok {
			if json.Unmarshal(raw, &s) != nil {
				s = strings.Trim(string(raw), `"`)
			}
			s = restconf.EscapeKey(s)
		}
		vals = append(vals, s)
	}
	if len(vals) == 0 {
		return "=?"
	}
	return "=" + strings.Join(vals, ",")
}

// TreeNode serves GET /configure/tree/node?path=...
// For containers/list-instances whose children are all leaves it renders an
// inline leaf-group form.  For individual leaves it renders the leaf detail form.
func (h *TreeHandler) TreeNode(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}
	// parent= is set when navigating from an inline list row so that saving
	// re-renders the parent container page instead of the current one.
	// When absent (direct navigation to a node), derive the immediate
	// parent path from the current path so the Back button and any
	// container-Delete action still know where to land.
	parentPath := r.URL.Query().Get("parent")
	if parentPath == "" {
		parentPath = parentOfPath(path)
	}

	node, err := mgr.NodeAt(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// Containers and list-instances always render as a level page — direct leaves
	// as an editable form, structural children as navigation items below.
	// NodeAt strips key predicates so a list instance always comes back as "list";
	// detect an instance by checking ONLY the last path segment for a key predicate,
	// so that nested paths like /…/interface=br0/ietf-ip:ipv4/address are not
	// mistakenly treated as instances due to a predicate in a parent segment.
	lastSeg := path
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		lastSeg = path[i+1:]
	}
	isInstance := node.Kind == "list" && strings.ContainsAny(lastSeg, "[=")

	// Bare list node (no key predicate): show a table of all instances when the
	// list is "simple" (only leaf children — no nested containers or lists).
	if node.Kind == "list" && !isInstance {
		if td := h.buildListTable(r, mgr, path, node); td != nil {
			if parentPath != "" {
				td.ParentPath = parentPath
			}
			h.FragTmpl.ExecuteTemplate(w, "yang-list-table", td)
			return
		}
	}

	if node.Kind == "container" || node.Kind == "list-instance" || isInstance {
		dispKind := node.Kind
		if isInstance {
			dispKind = "list-instance"
		}
		gd := h.buildLeafGroup(r, mgr, path, node.Name, dispKind)
		if gd == nil && node.Presence == "" {
			// Non-presence empty container — fall through to node detail view.
		} else {
			if gd == nil {
				gd = &leafGroupData{Path: path, Name: node.Name, Kind: dispKind}
			}
			if parentPath != "" {
				gd.ParentPath = parentPath
			}
			if node.Presence != "" {
				gd.Presence = node.Presence
				gd.Exists = h.checkPresenceExists(r, path)
			} else if !h.ReadOnly && node.Kind == "container" && parentPath != "" {
				// Any populated non-presence container can be wiped out
				// as a unit. Read-only Status view doesn't get the button.
				gd.CanDelete = h.checkPresenceExists(r, path)
			}
			gd.ReadOnly = h.ReadOnly
			h.FragTmpl.ExecuteTemplate(w, "yang-leaf-group", gd)
			return
		}
	}

	data := &nodeDetailData{Node: node, ReadOnly: h.ReadOnly}
	if node.Kind == "leaf" || node.Kind == "leaf-list" {
		item := &leafGroupItem{Node: node}
		h.resolveLeaf(item, h.fetchLeafValue(r, path))
		data.CurrentValue = item.CurrentValue
		data.UsingDefault = item.UsingDefault
		data.IsBinary = item.IsBinary
		data.LeafrefValues = h.fetchLeafrefValues(r, mgr, node)
	}

	h.FragTmpl.ExecuteTemplate(w, "yang-node-detail", data)
}

// buildLeafGroup builds a level-page for any container or list-instance.
// It fetches the whole node once (one HTTP round-trip) and extracts leaf
// values from the response, rather than fetching each leaf individually.
// Structural children (sub-containers, lists) are listed as navigation items.
// Returns nil only when the schema has no children (empty container).
func (h *TreeHandler) buildLeafGroup(r *http.Request, mgr *schema.Manager, path, name, kind string) *leafGroupData {
	childFn := h.childrenFunc(mgr)
	children, err := childFn(path)
	if err != nil || len(children) == 0 {
		return nil
	}
	gd := &leafGroupData{Path: path, Name: name, Kind: kind, ReadOnly: h.ReadOnly}
	values := h.fetchNodeValues(r, path)

	// For list instances: enrich the card heading ("interface wan") and build a
	// key-name set so key leaves can be sorted first in the form.
	var keySet map[string]bool
	if kind == "list-instance" {
		schemaPath := stripKeyPredicate(path)
		if listNode, lerr := mgr.NodeAt(schemaPath); lerr == nil && len(listNode.Keys) > 0 {
			keySet = make(map[string]bool, len(listNode.Keys))
			for _, k := range listNode.Keys {
				keySet[k] = true
			}
			_, lastSeg := splitLastSegment(path)
			if i := strings.IndexByte(lastSeg, '='); i >= 0 {
				if keyVal, uerr := url.PathUnescape(lastSeg[i+1:]); uerr == nil && keyVal != "" {
					gd.Name = name + " " + keyVal
				}
			}
		}
	}

	// mgr.Children always returns schema paths (no key predicates).  When path
	// is a list instance (e.g. /…/user=admin), we must rebuild each child's
	// path using the instance path as prefix so that RESTCONF requests and form
	// actions address the correct instance, not a bare list path.
	schemaBase := stripKeyPredicate(path) // path with last key predicate removed

	for _, c := range children {
		// Skip nodes whose when condition is false for the current data values.
		if c.When != "" && !schema.EvaluateWhen(mgr, c.When, values) {
			continue
		}

		childPath := c.Path
		if schemaBase != path && strings.HasPrefix(c.Path, schemaBase+"/") {
			childPath = path + c.Path[len(schemaBase):]
		}

		switch c.Kind {
		case "leaf", "leaf-list":
			item := &leafGroupItem{Node: c}
			val := ""
			if values != nil {
				val = values[c.Name]
			}
			h.resolveLeaf(item, val)
			item.LeafrefValues = h.fetchLeafrefValues(r, mgr, c)
			if c.Kind == "leaf-list" {
				setLeafListChoices(item, val)
			}
			gd.Leaves = append(gd.Leaves, item)
		case "list":
			if td := h.buildListTable(r, mgr, childPath, c); td != nil {
				td.ParentPath = path
				gd.InlineLists = append(gd.InlineLists, td)
			}
		case "container":
			kids2, err2 := childFn(c.Path)
			// Don't inline NPC containers whose presence is signalled by
			// a mandatory leaf (bridge-port, lag-port). Those containers
			// represent a discrete "the interface is also a bridge port"
			// concept and deserve their own card — both for visual
			// consistency (bridge-port always shows as a sub-section
			// because of its nested flood/stp/multicast children, while
			// lag-port has only the `lag` leaf in candidate config) and
			// because their card header is where the Delete button lives.
			if err2 == nil && isSimpleList(kids2) && !hasMandatoryLeafChild(kids2) {
				sub := h.buildLeafGroup(r, mgr, childPath, c.Name, "container")
				if sub != nil {
					sub.ParentPath = path
					gd.InlineContainers = append(gd.InlineContainers, sub)
					break
				}
			}
			subNode := c
			if childPath != c.Path {
				cn := *c
				cn.Path = childPath
				subNode = &cn
			}
			gd.SubNodes = append(gd.SubNodes, subNode)
		default:
			subNode := c
			if childPath != c.Path {
				cn := *c
				cn.Path = childPath
				subNode = &cn
			}
			gd.SubNodes = append(gd.SubNodes, subNode)
		}
	}

	// Sort key leaves to the top of the form (schema order preserved within groups).
	if len(keySet) > 0 {
		sort.SliceStable(gd.Leaves, func(i, j int) bool {
			return keySet[gd.Leaves[i].Name] && !keySet[gd.Leaves[j].Name]
		})
	}

	return gd
}

// setLeafListChoices fills Values from the newline separated stored value,
// and Choices when the type offers a fixed set of values.
func setLeafListChoices(item *leafGroupItem, val string) {
	item.Values = splitLeafList(val)
	var opts, labels []string
	switch {
	case item.Type == nil:
	case item.Type.Kind == "leafref":
		opts, labels = item.LeafrefValues, item.LeafrefValues
	case item.Type.Kind == "enumeration":
		opts, labels = item.Type.Enums, item.Type.Enums
	case item.Type.Kind == "identityref":
		opts = item.Type.Identities
		for _, o := range opts {
			labels = append(labels, schema.StripModulePrefix(o))
		}
	}
	if opts == nil && (item.Type == nil || item.Type.Kind != "leafref") {
		return
	}
	seen := map[string]bool{}
	for i, o := range opts {
		sel := false
		for _, v := range item.Values {
			if v == o || (item.Type.Kind == "identityref" && schema.SameIdentity(v, o)) {
				sel = true
				seen[v] = true
			}
		}
		item.Choices = append(item.Choices, leafChoice{Value: o, Label: labels[i], Selected: sel})
	}
	for _, v := range item.Values {
		if !seen[v] {
			item.Choices = append(item.Choices, leafChoice{Value: v, Label: v, Selected: true})
		}
	}
}

// splitLeafList splits leaf-list form or stored text into its values.
func splitLeafList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, "\n") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// isSimpleList returns true when every direct child of the list is a leaf or
// leaf-list — no nested containers or sub-lists.  Used to decide whether to
// render a bare list node as a data table rather than a tree expansion.
func isSimpleList(children []*schema.Node) bool {
	if len(children) == 0 {
		return false
	}
	for _, c := range children {
		if c.Kind != "leaf" && c.Kind != "leaf-list" {
			return false
		}
	}
	return true
}

// hasMandatoryLeafChild reports whether any direct child node is a
// mandatory leaf or leaf-list — the YANG "implicit presence via
// mandatory leaf" idiom. Containers carrying one act as discrete
// sub-sections in the UI rather than being collapsed inline.
func hasMandatoryLeafChild(children []*schema.Node) bool {
	for _, c := range children {
		if (c.Kind == "leaf" || c.Kind == "leaf-list") && c.Mandatory {
			return true
		}
	}
	return false
}

// buildListTable builds a listTableData for a bare (no-predicate) list node.
// Simple lists (all-leaf children) show all leaf columns.
// Complex lists (with nested containers/lists) show only leaf columns and set
// Complex=true so the template renders rows as click-through navigation items
// instead of an inline add form.
// Returns nil only if children cannot be resolved.
func (h *TreeHandler) buildListTable(r *http.Request, mgr *schema.Manager, path string, listNode *schema.Node) *listTableData {
	children, err := h.childrenFunc(mgr)(path)
	if err != nil {
		return nil
	}

	simple := isSimpleList(children)

	// Keys first, then up to 4 non-key LEAF columns so the table stays readable.
	// For complex lists we skip containers and sub-lists from the column set.
	// FormColumns tracks all leaf columns (including binary) for use by the add-row
	// form — binary is excluded from Columns only to keep the table display readable.
	keySet := make(map[string]bool, len(listNode.Keys))
	for _, k := range listNode.Keys {
		keySet[k] = true
	}
	var keyNodes, otherNodes, formNodes []*listTableColumn
	for _, c := range children {
		if c.Kind != "leaf" && c.Kind != "leaf-list" {
			continue // skip containers/sub-lists from column display
		}
		col := &listTableColumn{Node: c, DisplayName: c.Name}
		// Strip "hidden-" prefix from the display name (e.g. "hidden-private-key"
		// → "private-key") so the heading names the data concept, not the YANG case.
		if c.Type != nil && c.Type.Kind == "empty" && strings.HasPrefix(c.Name, "hidden-") {
			col.DisplayName = strings.TrimPrefix(c.Name, "hidden-")
		}
		formNodes = append(formNodes, col)
		if keySet[c.Name] {
			keyNodes = append(keyNodes, col)
		} else if c.Type == nil || (c.Type.Kind != "binary") {
			// Skip binary columns — unreadable in a table and blow out column widths.
			otherNodes = append(otherNodes, col)
		}
	}
	const maxOther = 4
	if len(otherNodes) > maxOther {
		otherNodes = otherNodes[:maxOther]
	}
	columns := append(keyNodes, otherNodes...)
	if len(columns) == 0 {
		return nil
	}

	// A keyless list (config false only) has no path to each entry, so
	// its rows come from the list as read and do not open.
	type entry struct {
		path, name string
		vals       map[string]string
	}
	var entries []entry
	if len(listNode.Keys) == 0 {
		for _, item := range h.fetchListItems(r, path) {
			raw, _ := json.Marshal(item)
			entries = append(entries, entry{vals: flattenNodeValues(raw)})
		}
	} else {
		for _, inst := range h.fetchListInstances(r, path, listNode) {
			entries = append(entries, entry{inst.Path, inst.Name, h.fetchNodeValues(r, inst.Path)})
		}
	}
	td := &listTableData{
		Path:        path,
		Name:        listNode.Name,
		Keys:        listNode.Keys,
		Columns:     columns,
		FormColumns: formNodes,
		Complex:     !simple,
		ReadOnly:    h.ReadOnly,
	}
	for _, inst := range entries {
		rawVals := inst.vals
		display := make(map[string]string, len(rawVals))
		for _, col := range columns {
			v := rawVals[col.Name]
			switch {
			case col.Type != nil && col.Type.Kind == "identityref":
				// Strip module prefix for display.
				if i := strings.LastIndexByte(v, ':'); i >= 0 {
					v = v[i+1:]
				}
			case col.Type != nil && col.Type.Kind == "empty":
				// YANG empty type: "true" means present (from [null] in JSON).
				// Hidden-* leaves indicate the value is stored but not exported.
				if v == "true" {
					if strings.HasPrefix(col.Name, "hidden-") {
						v = "Hidden"
					} else {
						v = "✓"
					}
				} else {
					v = ""
				}
			}
			display[col.Name] = v
		}
		td.Rows = append(td.Rows, listTableRow{
			InstancePath: inst.path,
			InstanceName: inst.name,
			Values:       display,
		})
	}
	return td
}

// stripKeyPredicate removes the key predicate from the last segment of a path,
// e.g. "/interfaces/interface=eth0" → "/interfaces/interface".
// splitLastSegment splits "/a/b/c=d" into ("/a/b", "c=d").
func splitLastSegment(path string) (parent, last string) {
	i := strings.LastIndexByte(path, '/')
	if i < 0 {
		return "", path
	}
	return path[:i], path[i+1:]
}

// buildRootedPatch returns the top-level module container path and a body
// suitable for PATCH /candidateDS+topPath that nests entry inside the full
// schema path.  Patching at the module root (like configure-system.go does
// for hostname/NTP) gives libyang the complete ancestor-key context it needs
// to validate nested list entries — patching at a sub-path like user=admin
// leaves libyang without parent-list key context.
func buildRootedPatch(mgr *schema.Manager, listPath string, listNode *schema.Node, entry map[string]any) (topPath string, body map[string]any) {
	segs := strings.Split(strings.TrimPrefix(listPath, "/"), "/")
	if len(segs) == 0 {
		qn, _ := mgr.ModuleQualifiedName(listPath)
		return listPath, map[string]any{qn: []map[string]any{entry}}
	}

	topSeg := segs[0] // e.g. "ietf-system:system"

	// qualName returns "module:name" when the node at segs[:depth] is in
	// another module than its parent, else the bare name (RFC 7951 §4).
	// A segment from an augment, e.g. "ietf-ospf:ospf", has its prefix
	// already, so it is stripped first.
	qualName := func(depth int, name string) string {
		_, name = splitModPrefix(name)
		mod, err := mgr.ModuleName("/" + strings.Join(segs[:depth], "/"))
		if err != nil || mod == "" {
			return name
		}
		parentMod, _ := mgr.ModuleName("/" + strings.Join(segs[:depth-1], "/"))
		if mod != parentMod {
			return mod + ":" + name
		}
		return name
	}

	// Start with the innermost: the target list → [entry].
	innerVal := map[string]any{qualName(len(segs), listNode.Name): []map[string]any{entry}}

	// Walk upward through intermediate segments, wrapping at each level.
	for i := len(segs) - 2; i >= 1; i-- {
		seg := segs[i]
		segPath := "/" + strings.Join(segs[:i+1], "/")
		eqIdx := strings.IndexByte(seg, '=')
		if eqIdx >= 0 {
			// List instance (e.g. "user=admin"): build a list entry that
			// includes the key value(s) extracted from the path predicate.
			listName := seg[:eqIdx]
			predVals := strings.SplitN(seg[eqIdx+1:], ",", 16)
			schemaPath := stripKeyPredicate(segPath)
			schemaNode, err := mgr.NodeAt(schemaPath)
			listEntry := make(map[string]any)
			if err == nil {
				for j, k := range schemaNode.Keys {
					if j < len(predVals) {
						v, _ := url.PathUnescape(predVals[j])
						listEntry[k] = v
					}
				}
			}
			for k, v := range innerVal {
				listEntry[k] = v
			}
			innerVal = map[string]any{qualName(i+1, listName): []map[string]any{listEntry}}
		} else {
			// Container segment: wrap innerVal in the container object.
			innerVal = map[string]any{qualName(i+1, seg): innerVal}
		}
	}

	return "/" + topSeg, map[string]any{topSeg: innerVal}
}

func stripKeyPredicate(path string) string {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segs) == 0 {
		return path
	}
	last := segs[len(segs)-1]
	if i := strings.IndexByte(last, '='); i >= 0 {
		segs[len(segs)-1] = last[:i]
	}
	return "/" + strings.Join(segs, "/")
}

// AddListRowForm serves GET /configure/tree/list-add?path=...&parent=...
// Renders a blank add-row form for the list at path.
// parent is set when the list is embedded inside a container leaf-group.
func (h *TreeHandler) AddListRowForm(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}
	path := r.URL.Query().Get("path")
	parent := r.URL.Query().Get("parent")
	node, err := mgr.NodeAt(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	children, _ := mgr.Children(path)
	var leafCols []*schema.Node
	for _, c := range children {
		if c.Kind == "leaf" || c.Kind == "leaf-list" {
			leafCols = append(leafCols, c)
		}
	}
	h.FragTmpl.ExecuteTemplate(w, "yang-list-add", &listAddData{
		Path:       path,
		ParentPath: parent,
		Name:       node.Name,
		Keys:       node.Keys,
		Columns:    leafCols,
	})
}

// SaveListRow serves POST /configure/tree/list-row?path=...&parent=...
// Creates a new list instance from posted form values, then re-renders.
// If parent is set, re-renders the parent container leaf-group (inline mode).
func (h *TreeHandler) SaveListRow(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}
	path := r.URL.Query().Get("path")
	parent := r.URL.Query().Get("parent")
	listNode, err := mgr.NodeAt(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	r.ParseForm()
	children, _ := mgr.Children(path)

	// Build RESTCONF body from all posted leaf values.
	// Use bare field names (no module prefix) inside the entry; cross-module
	// augmented fields still need their module prefix.
	listModName, _ := mgr.ModuleName(path)
	entry := make(map[string]any)
	for _, child := range children {
		if child.Kind != "leaf" && child.Kind != "leaf-list" {
			continue
		}
		raw := r.FormValue(child.Name)
		if raw == "" {
			continue
		}
		fieldModName, _ := mgr.ModuleName(child.Path)
		fieldKey := child.Name
		if fieldModName != listModName {
			fieldKey = fieldModName + ":" + child.Name
		}
		entry[fieldKey] = coerceLeafValue(raw, child)
	}

	// PATCH the datastore with the full nested structure, so libyang has
	// the ancestor keys and absent ancestors are created.
	_, rootBody := buildRootedPatch(mgr, path, listNode, entry)
	putErr := h.RC.Patch(r.Context(), candidateDS, rootBody)

	if parent != "" {
		parentNode, pErr := mgr.NodeAt(parent)
		if pErr == nil {
			gd := h.buildLeafGroup(r, mgr, parent, parentNode.Name, parentNode.Kind)
			if gd != nil {
				if putErr != nil {
					gd.Error = putErr.Error()
				} else {
					gd.SavedOK = true
				}
				h.FragTmpl.ExecuteTemplate(w, "yang-leaf-group", gd)
				return
			}
		}
	}

	td := h.buildListTable(r, mgr, path, listNode)
	if td == nil {
		td = &listTableData{Path: path, Name: listNode.Name}
	}
	if putErr != nil {
		td.Error = putErr.Error()
	} else {
		td.SavedOK = true
	}
	h.FragTmpl.ExecuteTemplate(w, "yang-list-table", td)
}

// DeleteListRow serves DELETE /configure/tree/list-row?path=...&parent=...
// Deletes a list instance and re-renders. If parent is set, re-renders the
// parent container leaf-group (inline mode); otherwise re-renders the list table.
func (h *TreeHandler) DeleteListRow(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}
	path := r.URL.Query().Get("path")
	parent := r.URL.Query().Get("parent")
	listPath := stripKeyPredicate(path)
	listNode, err := mgr.NodeAt(listPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	errMsg := ""
	// Skip direct DELETE when the path contains '@': libyang treats it as a
	// module@revision separator in path predicates and always returns 400.
	useParentPut := strings.ContainsRune(path, '@')
	if !useParentPut {
		if delErr := h.RC.Delete(r.Context(), candidateDS+path); delErr != nil {
			useParentPut = true
		}
	}
	if useParentPut {
		if fbErr := h.deleteViaParentPut(r, mgr, path, listPath, listNode); fbErr != nil {
			errMsg = fbErr.Error()
		}
	}

	// Inline list delete (parent set): the button uses hx-swap="delete" to remove
	// the row from the DOM — no full re-render needed.  Return a minimal signal.
	if parent != "" {
		if errMsg != "" {
			renderSaveError(w, errors.New(errMsg))
		} else {
			renderSaved(w, "Deleted")
		}
		return
	}

	td := h.buildListTable(r, mgr, listPath, listNode)
	if td == nil {
		td = &listTableData{Path: listPath, Name: listNode.Name}
	}
	td.Error = errMsg
	h.FragTmpl.ExecuteTemplate(w, "yang-list-table", td)
}

// deleteViaParentPut removes a list instance without using a DELETE to the
// instance path. It GETs the parent, filters the list, and PUTs the parent
// back — identical in spirit to the curated DeleteKey workaround.
// Used when a direct DELETE fails (e.g. '@' in key value causes libyang to
// treat it as a module@revision separator and return "Syntax error").
func (h *TreeHandler) deleteViaParentPut(r *http.Request, mgr *schema.Manager, instancePath, listPath string, listNode *schema.Node) error {
	// Parent of the list (e.g. user=admin for authorized-key).
	listParentPath, _ := splitLastSegment(listPath)
	if listParentPath == "" {
		return fmt.Errorf("no parent for %s", listPath)
	}

	// GET parent — rousette returns full module-root hierarchy.
	data, err := h.fetchData(r, listParentPath)
	if err != nil {
		return err
	}

	// Navigate to the parent instance.
	parentRaw := navigateToNode(data, listParentPath)
	if parentRaw == nil {
		return nil // already absent
	}
	var parentObj map[string]json.RawMessage
	if err := json.Unmarshal(parentRaw, &parentObj); err != nil {
		return err
	}

	// Find the list array by bare name inside the parent object.
	_, listBareName := splitModPrefix(listPath[strings.LastIndexByte(listPath, '/')+1:])
	var listKey string
	var rawItems json.RawMessage
	for k, v := range parentObj {
		_, local := splitModPrefix(k)
		if local == listBareName {
			listKey, rawItems = k, v
			break
		}
	}
	if rawItems == nil {
		return nil // list absent, nothing to do
	}

	var items []map[string]json.RawMessage
	if err := json.Unmarshal(rawItems, &items); err != nil {
		return err
	}

	// Key values from instance path predicate (after the '=', comma-separated).
	_, instanceSeg := splitLastSegment(instancePath)
	eqIdx := strings.IndexByte(instanceSeg, '=')
	if eqIdx < 0 {
		return fmt.Errorf("no predicate in %s", instancePath)
	}
	delVals := strings.Split(instanceSeg[eqIdx+1:], ",")

	// Filter: keep all entries except the one matching the deletion key.
	var kept []json.RawMessage
	for _, item := range items {
		pred := buildKeyPredicate(item, listNode.Keys)
		itemVals := strings.Split(pred[1:], ",") // strip leading "="
		match := len(delVals) == len(itemVals)
		for i := range delVals {
			if !match {
				break
			}
			d1, _ := url.PathUnescape(delVals[i])
			d2, _ := url.PathUnescape(itemVals[i])
			if d1 != d2 {
				match = false
			}
		}
		if !match {
			b, _ := json.Marshal(item)
			kept = append(kept, b)
		}
	}

	filteredJSON, _ := json.Marshal(kept)
	parentObj[listKey] = json.RawMessage(filteredJSON)

	// Convert parent object back to map[string]any for the PUT body.
	parentAny := make(map[string]any, len(parentObj))
	for k, v := range parentObj {
		var val any
		json.Unmarshal(v, &val) //nolint:errcheck
		parentAny[k] = val
	}

	// Wrap in the module-qualified list-instance envelope expected by RESTCONF.
	_, parentLastSeg := splitLastSegment(listParentPath)
	_, parentBareName := splitModPrefix(stripModPredicate(parentLastSeg))
	parentModName, _ := mgr.ModuleName(listParentPath)
	body := map[string]any{
		parentModName + ":" + parentBareName: []any{parentAny},
	}
	return h.RC.Put(r.Context(), candidateDS+listParentPath, body)
}

// fetchNodeValues fetches a container or list-instance and returns a flat map
// of bare-leaf-name → string for its direct scalar children.
//
// When the path contains characters like '@' that rousette/libyang rejects in
// URL path predicates, a direct GET fails.  We fall back to GETting the parent
// path — rousette always returns the full module-root hierarchy, so
// navigateToNode can still walk down to the target node.
func (h *TreeHandler) fetchNodeValues(r *http.Request, path string) map[string]string {
	// If the last segment contains percent-encoded characters (e.g. %40 for @),
	// Go's HTTP client decodes them before sending and libyang then rejects the
	// path with "Syntax error".  Skip directly to the parent-path fallback.
	_, lastSeg := splitLastSegment(path)

	var data []byte
	var err error
	if !strings.ContainsRune(lastSeg, '%') {
		data, err = h.fetchData(r, path)
	}
	if data == nil {
		parentPath, _ := splitLastSegment(path)
		if parentPath == "" {
			return nil
		}
		data, err = h.fetchData(r, parentPath)
		if err != nil {
			return nil
		}
	}
	raw := navigateToNode(data, path)
	if raw == nil {
		return nil
	}
	return flattenNodeValues(raw)
}

// SaveGroup serves PUT /configure/tree/group?path=...
// Saves every leaf in the group form to the candidate datastore.
// Returns HX-Trigger cfgSaved/cfgError so the form shows inline feedback
// without a full re-render (forms use hx-swap="none").
func (h *TreeHandler) SaveGroup(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}

	node, err := mgr.NodeAt(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	r.ParseForm()

	children, _ := mgr.Children(path)
	stored := h.fetchNodeValues(r, path)
	var firstErr string
	changed := false

	for _, child := range children {
		if child.Kind != "leaf" && child.Kind != "leaf-list" {
			continue
		}
		if child.Kind == "leaf-list" {
			if _, ok := r.Form[child.Name]; !ok {
				continue
			}
			want := splitLeafList(strings.Join(r.Form[child.Name], "\n"))
			have := splitLeafList(stored[child.Name])
			if slices.Equal(want, have) {
				continue
			}
			changed = true
			if err := h.putLeafList(r.Context(), mgr, path, child, have, want); err != nil && firstErr == "" {
				firstErr = child.Name + ": " + err.Error()
			}
			continue
		}
		rawValue := r.FormValue(child.Name)
		if leafUnchanged(child, stored[child.Name], rawValue) {
			continue
		}
		changed = true
		if putErr := h.putLeaf(r.Context(), mgr, child, rawValue); putErr != nil && firstErr == "" {
			firstErr = child.Name + ": " + putErr.Error()
		}
	}

	if firstErr != "" {
		hxTrigger(w, "cfgError", firstErr)
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if !changed {
		hxTrigger(w, "cfgSaved", "No changes")
	} else {
		hxTrigger(w, "cfgSaved", node.Name+" staged")
	}
	w.WriteHeader(http.StatusNoContent)
}

// leafUnchanged reports whether a submitted form value is what the form
// showed: the stored value, or the default when nothing is stored.  Writing
// those back would create absent containers and pin defaults.
func leafUnchanged(node *schema.Node, stored, raw string) bool {
	same := func(a, b string) bool {
		if node.Type != nil && node.Type.Kind == "identityref" {
			return schema.SameIdentity(a, b)
		}
		return a == b
	}
	if stored != "" {
		if same(raw, stored) {
			return true
		}
		item := &leafGroupItem{Node: node}
		resolveLeafItem(item, stored)
		return item.IsBinary && raw == item.CurrentValue
	}
	if raw == "" {
		return true
	}
	item := &leafGroupItem{Node: node}
	resolveLeafItem(item, "")
	return item.UsingDefault && same(raw, item.CurrentValue)
}

// putLeaf writes one form value to the candidate.  An empty field removes
// the leaf, so the box falls back to its default instead of storing "".
func (h *TreeHandler) putLeaf(ctx context.Context, mgr *schema.Manager, node *schema.Node, raw string) error {
	isBool := node.Type != nil && node.Type.Kind == "boolean"
	if raw == "" && !isBool {
		err := h.RC.Delete(ctx, candidateDS+node.Path)
		if restconf.IsDataMissing(err) || restconf.IsNotFound(err) {
			return nil
		}
		return err
	}
	qualName, err := mgr.ModuleQualifiedName(node.Path)
	if err != nil {
		qualName = node.Name
	}
	body := map[string]any{qualName: coerceLeafValue(raw, node)}
	return h.RC.Put(ctx, candidateDS+node.Path, body)
}

// putLeafList turns leaf-list child of parent from have into want, one
// entry at a time: rousette cannot replace a whole leaf-list.
func (h *TreeHandler) putLeafList(ctx context.Context, mgr *schema.Manager, parent string, node *schema.Node, have, want []string) error {
	seg := lastSegment(node.Path)
	for _, v := range have {
		if slices.Contains(want, v) {
			continue
		}
		err := h.RC.Delete(ctx, candidateDS+parent+"/"+seg+"="+restconf.EscapeKey(v))
		if err != nil && !restconf.IsDataMissing(err) && !restconf.IsNotFound(err) {
			return err
		}
	}
	qualName, err := mgr.ModuleQualifiedName(node.Path)
	if err != nil {
		qualName = node.Name
	}
	for _, v := range want {
		if slices.Contains(have, v) {
			continue
		}
		body := map[string]any{qualName: []any{coerceLeafValue(v, node)}}
		if err := h.RC.PostJSON(ctx, candidateDS+parent, body); err != nil {
			return err
		}
	}
	return nil
}

// SaveLeaf serves PUT /configure/tree/node?path=...
// Writes the form value to the candidate datastore and re-renders the detail pane.
func (h *TreeHandler) SaveLeaf(w http.ResponseWriter, r *http.Request) {
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}

	node, err := mgr.NodeAt(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// Emit cfgSaved/cfgError like SaveGroup and let the client re-fetch the
	// whole current page from the fresh candidate (so confd inference and
	// normalisation surface) — don't echo the raw input back, which hid it.
	if putErr := h.putLeaf(r.Context(), mgr, node, r.FormValue("value")); putErr != nil {
		hxTrigger(w, "cfgError", node.Name+": "+putErr.Error())
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	hxTrigger(w, "cfgSaved", node.Name+" staged")
	w.WriteHeader(http.StatusNoContent)
}

// DeleteLeaf serves DELETE /configure/tree/node?path=...
// Removes the node from the candidate datastore; returns 204.
func (h *TreeHandler) DeleteLeaf(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}

	if err := h.RC.Delete(r.Context(), candidateDS+path); err != nil {
		http.Error(w, err.Error(), rcStatus(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteContainer serves DELETE /configure/tree/container?path=...&parent=...
// for any non-presence container the user wants to wipe out as a unit.
// Covers the NPC + mandatory leaf idiom (bridge-port, lag-port — where
// the leaf can't be cleared individually) and the generic "drop the
// whole IPv4 / IPv6 / DHCP block" case. After the deletion it re-renders
// the parent's leaf-group so the user lands on the parent view with
// the container gone.
//
// Implementation: rousette returns 502 on RESTCONF DELETE for non-presence
// containers (they have no resource to "remove"), so we GET the parent
// from the candidate, drop the target child from its JSON body, and PUT
// the parent back. PUT replaces the resource, which is the only RESTCONF
// idiom that actually removes an NPC subtree.
func (h *TreeHandler) DeleteContainer(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	parent := r.URL.Query().Get("parent")
	if path == "" || parent == "" {
		http.Error(w, "path and parent required", http.StatusBadRequest)
		return
	}
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}
	if err := h.deleteNPCContainer(r, mgr, path, parent); err != nil {
		http.Error(w, err.Error(), rcStatus(err))
		return
	}

	parentSchema, err := mgr.NodeAt(stripKeyPredicate(parent))
	if err != nil || parentSchema == nil {
		http.Error(w, "parent schema lookup failed", http.StatusInternalServerError)
		return
	}
	kind := entryKindForGroup(parentSchema)
	gd := h.buildLeafGroup(r, mgr, parent, parentSchema.Name, kind)
	if gd == nil {
		gd = &leafGroupData{Path: parent, Name: parentSchema.Name, Kind: kind}
	}
	if grand := parentOfPath(parent); grand != "" {
		gd.ParentPath = grand
	}
	gd.ReadOnly = h.ReadOnly
	h.FragTmpl.ExecuteTemplate(w, "yang-leaf-group", gd)
}

// deleteNPCContainer removes the subtree at `path` from the candidate
// datastore by rewriting its parent: GET parent, strip the target key
// from the JSON, PUT parent. Required because rousette refuses DELETE
// on non-presence containers — they have no explicit resource handle.
func (h *TreeHandler) deleteNPCContainer(r *http.Request, mgr *schema.Manager, path, parent string) error {
	// Target's wrap key in JSON: last path segment, with any key
	// predicate stripped. Bridge-port's segment is "infix-interfaces:
	// bridge-port" — that's exactly what shows up as a key in the
	// parent's JSON object.
	targetKey := lastSegment(path)
	if i := strings.IndexByte(targetKey, '='); i >= 0 {
		targetKey = targetKey[:i]
	}
	if targetKey == "" {
		return fmt.Errorf("delete container: empty target segment")
	}

	raw, err := h.fetchData(r, parent)
	if err != nil {
		return fmt.Errorf("fetch parent %s: %w", parent, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("decode parent %s: %w", parent, err)
	}

	// Locate the parent's data object within the wrapped response and
	// figure out the wrap key to use for the PUT body.
	parentObj, putWrap, err := unwrapForPut(doc, parent)
	if err != nil {
		return err
	}
	if _, ok := parentObj[targetKey]; !ok {
		return fmt.Errorf("delete container: %s not present in parent %s", targetKey, parent)
	}
	delete(parentObj, targetKey)

	var body map[string]any
	if isListInstancePath(parent) {
		body = map[string]any{putWrap: []any{parentObj}}
	} else {
		body = map[string]any{putWrap: parentObj}
	}
	return h.RC.Put(r.Context(), candidateDS+parent, body)
}

// unwrapForPut peels the RESTCONF GET envelope until it lands on the
// parent's own data object. For a container path it descends one level
// (outer container → object). For a list-instance path it descends two
// (outer container → list array → entry[0]). The returned wrap key is
// the qualifier the PUT body needs at the parent path: container-name
// for a container, list-name for a list-instance.
func unwrapForPut(doc map[string]any, parentPath string) (map[string]any, string, error) {
	_, outerVal, err := singleEntry(doc)
	if err != nil {
		return nil, "", fmt.Errorf("unwrap parent: %w", err)
	}
	if !isListInstancePath(parentPath) {
		obj, ok := outerVal.(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("unwrap parent: container value not an object")
		}
		// The wrap key for a container PUT is the container's own qualified
		// name, which is also the outer map's only key.
		var key string
		for k := range doc {
			key = k
		}
		return obj, key, nil
	}
	inner, ok := outerVal.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("unwrap parent: list container value not an object")
	}
	listKey, arr, err := singleEntry(inner)
	if err != nil {
		return nil, "", fmt.Errorf("unwrap list: %w", err)
	}
	entries, ok := arr.([]any)
	if !ok || len(entries) == 0 {
		return nil, "", fmt.Errorf("unwrap list: empty or non-array value")
	}
	entry, ok := entries[0].(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("unwrap list: first entry not an object")
	}
	return entry, listKey, nil
}

// singleEntry returns the only key/value in m, or an error when m has
// none or more than one — RESTCONF GET responses are always wrapped in
// a single top-level qualifier, so any other shape is bug-worthy.
func singleEntry(m map[string]any) (string, any, error) {
	if len(m) != 1 {
		return "", nil, fmt.Errorf("expected single entry, got %d", len(m))
	}
	for k, v := range m {
		return k, v, nil
	}
	return "", nil, nil // unreachable
}

func isListInstancePath(p string) bool {
	return strings.ContainsAny(lastSegment(p), "[=")
}

func lastSegment(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// entryKindForGroup maps a schema node to the display Kind expected by
// the leaf-group template ("list-instance" when the node carries keys,
// "container" otherwise).
func entryKindForGroup(n *schema.Node) string {
	if len(n.Keys) > 0 {
		return "list-instance"
	}
	return "container"
}

// parentOfPath strips the last segment from a RESTCONF path. Returns ""
// when there is no parent (root or a single segment).
func parentOfPath(p string) string {
	segs := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(segs) <= 1 {
		return ""
	}
	return "/" + strings.Join(segs[:len(segs)-1], "/")
}

// fetchLeafrefValues resolves a leafref schema path against the candidate
// (fallback: running) datastore and returns the available key/leaf values.
// Returns nil when the leafref cannot be resolved or the datastore is empty.
// When the leaf carries a `must "deref(.)/../<sibling>"` constraint, the
// result is filtered to entries whose parent object exposes that sibling
// — the YANG idiom for "this leafref must point at an object of kind X".
func (h *TreeHandler) fetchLeafrefValues(r *http.Request, mgr *schema.Manager, node *schema.Node) []string {
	if node.Type == nil || node.Type.Kind != "leafref" || node.Type.Leafref == "" {
		return nil
	}
	absPath := mgr.ResolveLeafref(node.Type.Leafref, node.Path)
	if absPath == "" {
		return nil
	}

	// Split off the target leaf name, then walk up the schema until we
	// hit a non-list ancestor — RESTCONF refuses to GET a bare list path
	// without a key selector ("List '…' requires 1 keys"), so the actual
	// fetch has to target the list's enclosing container.
	segs := strings.Split(strings.TrimPrefix(absPath, "/"), "/")
	if len(segs) < 2 {
		return nil
	}
	parentSegs := segs[:len(segs)-1]
	for len(parentSegs) > 0 {
		candidate := "/" + strings.Join(parentSegs, "/")
		n, err := mgr.NodeAt(candidate)
		if err != nil || n == nil || n.Kind != "list" {
			break
		}
		parentSegs = parentSegs[:len(parentSegs)-1]
	}
	if len(parentSegs) == 0 {
		return nil
	}
	parentPath := "/" + strings.Join(parentSegs, "/")

	data, err := h.fetchData(r, parentPath)
	if err != nil {
		return nil
	}
	return extractLeafrefValues(data, segs, node.Type.LeafrefSibling)
}

// splitModPrefix splits "module:name" into ("module", "name").
// If there is no prefix it returns ("", name).
func splitModPrefix(s string) (string, string) {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "", s
}

// extractLeafrefValues collects the string values at the data path segs in
// a RESTCONF JSON response, every list entry on the way included.  With a
// sibling, only entries that also hold that child count: the filter of
// the must "deref(.)/../<sibling>" idiom.
func extractLeafrefValues(data []byte, segs []string, sibling string) []string {
	var raw interface{}
	if err := json.Unmarshal(data, &raw); err != nil || len(segs) == 0 {
		return nil
	}
	var vals []string
	collectLeafref(raw, segs, sibling, &vals)
	sort.Slice(vals, func(i, j int) bool { return naturalLess(vals[i], vals[j]) })
	return vals
}

func collectLeafref(v interface{}, segs []string, sibling string, out *[]string) {
	if list, ok := v.([]interface{}); ok {
		for _, item := range list {
			collectLeafref(item, segs, sibling, out)
		}
		return
	}
	obj, ok := v.(map[string]interface{})
	if !ok {
		return
	}
	_, want := splitModPrefix(segs[0])
	var child interface{}
	found, haveSibling := false, sibling == ""
	for k, c := range obj {
		switch _, local := splitModPrefix(k); local {
		case want:
			child, found = c, true
		case sibling:
			haveSibling = true
		}
	}
	if !found {
		return
	}
	if len(segs) > 1 {
		collectLeafref(child, segs[1:], sibling, out)
	} else if s, ok := child.(string); ok && haveSibling {
		*out = append(*out, s)
	}
}

// naturalLess compares two strings with numeric-aware ordering so that
// "eth2" < "eth10" (matching faux_str_numcmp in klish-plugin-sysrepo).
func naturalLess(a, b string) bool {
	for len(a) > 0 && len(b) > 0 {
		ra, rb := rune(a[0]), rune(b[0])
		if unicode.IsDigit(ra) && unicode.IsDigit(rb) {
			// Collect digit runs from both strings.
			na, nb := 0, 0
			ia, ib := 0, 0
			for ia < len(a) && unicode.IsDigit(rune(a[ia])) {
				na = na*10 + int(a[ia]-'0')
				ia++
			}
			for ib < len(b) && unicode.IsDigit(rune(b[ib])) {
				nb = nb*10 + int(b[ib]-'0')
				ib++
			}
			if na != nb {
				return na < nb
			}
			a, b = a[ia:], b[ib:]
			continue
		}
		if ra != rb {
			return ra < rb
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

// fetchLeafValue reads the current leaf value from the candidate datastore
// (falling back to running) and returns a display string.
// For paths through list instances the server wraps the response in the full
// module hierarchy; navigateToNode is used to reach the value in that case,
// with a fallback to the simpler single-key envelope unwrap.
func (h *TreeHandler) fetchLeafValue(r *http.Request, path string) string {
	var data []byte
	var err error
	_, lastSeg := splitLastSegment(path)
	if !strings.ContainsRune(lastSeg, '%') {
		data, err = h.fetchData(r, path)
	}
	own := data != nil
	if !own {
		parentPath, _ := splitLastSegment(path)
		if parentPath == "" {
			return ""
		}
		data, err = h.fetchData(r, parentPath)
		if err != nil {
			return ""
		}
	}
	if raw := navigateToNode(data, path); raw != nil {
		return extractScalar(raw)
	}
	if !own {
		return "" // the parent holds no such leaf
	}
	return extractLeafValue(data)
}

// resolveLeafItem populates CurrentValue, UsingDefault, and IsBinary for a leafGroupItem.
// For boolean leaves with no stored value and no YANG default, absent == false.
// For binary leaves the RESTCONF value is base64; we decode it for display as
// plain text.  If decoding fails or the result is not valid UTF-8 the leaf is
// still marked IsBinary=true but CurrentValue is left empty so the template
// can show a "non-text binary data" placeholder instead.
func resolveLeafItem(item *leafGroupItem, val string) {
	node := item.Node
	if node.Type != nil && node.Type.Kind == "binary" {
		item.IsBinary = true
		if val != "" {
			item.HasBinary = true
			if decoded, err := base64.StdEncoding.DecodeString(val); err == nil && utf8.Valid(decoded) {
				item.CurrentValue = string(decoded)
			} else {
				item.RawBase64 = val // non-decodable (DER); show raw base64 for display
			}
		}
		return
	}
	if val == "" && node.Default != "" {
		item.CurrentValue = node.Default
		item.UsingDefault = true
	} else if val == "" && node.Type != nil && node.Type.Kind == "boolean" {
		item.CurrentValue = "false"
		item.UsingDefault = true
	} else {
		item.CurrentValue = val
	}
}

// resolveLeaf is resolveLeafItem, but the status tree leaves a boolean
// the device does not report unset: only the configuration takes it as false.
func (h *TreeHandler) resolveLeaf(item *leafGroupItem, val string) {
	if h.ReadOnly && val == "" && item.Node.Default == "" {
		return
	}
	resolveLeafItem(item, val)
}

// TogglePresence serves PUT and DELETE /configure/tree/presence?path=...
// PUT creates the presence container with an empty body; DELETE removes it.
// Returns the updated yang-tree-node HTML fragment for HTMX outerHTML swap.
func (h *TreeHandler) TogglePresence(w http.ResponseWriter, r *http.Request) {
	if h.ReadOnly {
		http.Error(w, "read-only tree", http.StatusMethodNotAllowed)
		return
	}
	mgr := h.Cache.Manager()
	if mgr == nil {
		http.Error(w, "schema not yet loaded", http.StatusServiceUnavailable)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}

	node, err := mgr.NodeAt(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var exists bool
	if r.Method == http.MethodDelete {
		if delErr := h.RC.Delete(r.Context(), candidateDS+path); delErr != nil {
			http.Error(w, delErr.Error(), rcStatus(delErr))
			return
		}
		exists = false
	} else {
		qualName, qErr := mgr.ModuleQualifiedName(path)
		if qErr != nil {
			http.Error(w, qErr.Error(), http.StatusBadRequest)
			return
		}
		if putErr := h.RC.Put(r.Context(), candidateDS+path, map[string]any{qualName: map[string]any{}}); putErr != nil {
			http.Error(w, putErr.Error(), rcStatus(putErr))
			return
		}
		exists = true
	}

	// Re-render the right-pane leaf group with the updated presence state.
	gd := h.buildLeafGroup(r, mgr, path, node.Name, "container")
	if gd == nil {
		gd = &leafGroupData{Path: path, Name: node.Name, Kind: "container"}
	}
	gd.Presence = node.Presence
	gd.Exists = exists
	h.FragTmpl.ExecuteTemplate(w, "yang-leaf-group", gd)
}
