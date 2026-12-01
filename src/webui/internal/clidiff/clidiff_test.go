// SPDX-License-Identifier: MIT

package clidiff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infix/webui/internal/schema"
)

const testYang = `module test-box {
  namespace "urn:test:box";
  prefix tb;

  identity proto;
  identity static { base proto; }

  container box {
    leaf hostname { type string; }
    leaf location { type string; }
    leaf contact { type string; }
    leaf-list search { type string; ordered-by user; }
    container clock {
      leaf timezone { type string; }
    }
    list port {
      key name;
      leaf name { type string; }
      leaf speed { type uint32; }
      leaf mtu { type uint16; default 1500; }
      leaf shutdown { type empty; }
      list option {
        key id;
        leaf id { type string; }
        leaf value { type string; }
      }
    }
    list protocol {
      key "type name";
      leaf type { type identityref { base proto; } }
      leaf name { type string; }
      leaf metric { type uint8; }
    }
    list rule {
      key name;
      ordered-by user;
      leaf name { type string; }
      leaf action { type string; }
      list match {
        key name;
        ordered-by user;
        leaf name { type string; }
      }
    }
  }
}
`

const testAugYang = `module test-aug {
  namespace "urn:test:aug";
  prefix ta;
  import test-box { prefix tb; }

  augment "/tb:box/tb:port" {
    container dhcp {
      presence "Enable";
      leaf hostname { type string; }
    }
  }
}
`

func testSchema(t *testing.T) *schema.Manager {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"test-box.yang": testYang, "test-aug.yang": testAugYang} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mgr, err := schema.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func render(t *testing.T, mgr *schema.Manager, from, to string) string {
	t.Helper()
	lines, err := Diff(mgr, []byte(from), []byte(to))
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, l := range lines {
		if (l.Op == None) != (l.Text[0] != '+' && l.Text[0] != '-' && l.Text[0] != '=') {
			t.Errorf("line %q has operation %q", l.Text, l.Op)
		}
		sb.WriteString(l.Text + "\n")
	}
	return sb.String()
}

// The expected texts follow what the CLI's diff prints for the same
// kind of change, captured from a device.
func TestDiff(t *testing.T) {
	mgr := testSchema(t)

	for _, tc := range []struct {
		name, from, to, want string
	}{
		{
			name: "same",
			from: `{"test-box:box": {"hostname": "a"}}`,
			to:   `{"test-box:box": {"hostname": "a"}}`,
			want: "",
		},
		{
			name: "leaf replaced, created and deleted",
			from: `{"test-box:box": {"hostname": "a", "location": "hallway"}}`,
			to:   `{"test-box:box": {"hostname": "b", "contact": "it's a \"test\""}}`,
			want: `box {
=  hostname b;
-  location hallway;
+  contact "it\'s a \"test\"";
}
`,
		},
		{
			name: "container created, with all it holds",
			from: `{}`,
			to:   `{"test-box:box": {"clock": {"timezone": "Europe/Stockholm"}}}`,
			want: `+box {
+  clock {
+    timezone Europe/Stockholm;
+  }
+}
`,
		},
		{
			name: "leaf-list",
			from: `{"test-box:box": {"search": ["b.example", "a.example"]}}`,
			to:   `{"test-box:box": {"search": ["b.example", "c.example"]}}`,
			want: `box {
-  search a.example;
+  search c.example;
}
`,
		},
		{
			name: "list entries, sorted, an entry without children has no brackets",
			from: `{"test-box:box": {"port": [
				{"name": "e10", "speed": 100},
				{"name": "e2", "option": [{"id": "router"}, {"id": "hostname", "value": "auto"}]},
				{"name": "e1", "speed": 1000}]}}`,
			to: `{"test-box:box": {"port": [
				{"name": "e10", "speed": 1000, "shutdown": [null]},
				{"name": "e3"},
				{"name": "e1", "speed": 1000}]}}`,
			want: `box {
-  port e2 {
-    option hostname {
-      value auto;
-    }
-    option router
-  }
+  port e3
  port e10 {
=    speed 1000;
+    shutdown;
  }
}
`,
		},
		{
			name: "keys: an identity without its module, the second key named",
			from: `{"test-box:box": {"protocol": [{"type": "test-box:static", "name": "default", "metric": 1}]}}`,
			to:   `{"test-box:box": {"protocol": [{"type": "test-box:static", "name": "default", "metric": 2}]}}`,
			want: `box {
  protocol static name default {
=    metric 2;
  }
}
`,
		},
		{
			name: "a list the user orders is not sorted",
			from: `{"test-box:box": {}}`,
			to:   `{"test-box:box": {"rule": [{"name": "permit", "action": "permit"}, {"name": "deny", "action": "deny"}]}}`,
			want: `+box {
+  rule permit {
+    action permit;
+  }
+  rule deny {
+    action deny;
+  }
+}
`,
		},
		{
			name: "the last entry the user ordered is made the first",
			from: `{"test-box:box": {"search": ["a", "b", "c", "d"]}}`,
			to:   `{"test-box:box": {"search": ["d", "a", "b", "c"]}}`,
			want: `box {
=  search d;
}
`,
		},
		{
			name: "two pairs of entries the user ordered swap",
			from: `{"test-box:box": {"search": ["a", "b", "c", "d"]}}`,
			to:   `{"test-box:box": {"search": ["b", "a", "d", "c"]}}`,
			want: `box {
=  search b;
=  search d;
}
`,
		},
		{
			name: "entries the user ordered are deleted, moved and created",
			from: `{"test-box:box": {"search": ["a", "b", "c", "d"]}}`,
			to:   `{"test-box:box": {"search": ["c", "e", "a", "d"]}}`,
			want: `box {
-  search b;
=  search c;
+  search e;
}
`,
		},
		{
			name: "a moved list entry goes after one that changed in place",
			from: `{"test-box:box": {"rule": [{"name": "admin"}, {"name": "operator"},
				{"name": "guest", "match": [{"name": "whoami"}, {"name": "deny"}]}, {"name": "default"}]}}`,
			to: `{"test-box:box": {"rule": [{"name": "operator"}, {"name": "admin"},
				{"name": "guest", "match": [{"name": "deny"}, {"name": "whoami"}]}, {"name": "default"}]}}`,
			want: `box {
  rule guest {
=    match deny
  }
=  rule operator
}
`,
		},
		{
			name: "what changed in a moved list entry has its own mark",
			from: `{"test-box:box": {"rule": [{"name": "admin"}, {"name": "operator", "match": [{"name": "rpcs"}], "action": "a"},
				{"name": "guest"}, {"name": "default", "match": [{"name": "password"}], "action": "a"}]}}`,
			to: `{"test-box:box": {"rule": [{"name": "default", "match": [{"name": "password"}], "action": "b"}, {"name": "admin"},
				{"name": "operator", "match": [{"name": "rpcs"}], "action": "b"}, {"name": "guest"}]}}`,
			want: `box {
  rule operator {
=    action b;
  }
=  rule default {
=    action b;
=  }
}
`,
		},
		{
			name: "an augmented node goes after the parent's own",
			from: `{"test-box:box": {"port": [{"name": "e1", "test-aug:dhcp": {"hostname": "x"}}]}}`,
			to:   `{"test-box:box": {"port": [{"name": "e1", "speed": 10}]}}`,
			want: `box {
  port e1 {
+    speed 10;
-    dhcp {
-      hostname x;
-    }
  }
}
`,
		},
		{
			// What an explicit read gives for containers nothing is set in
			name: "containers that hold nothing are no change",
			from: `{"test-box:box": {"hostname": "a"}}`,
			to:   `{"test-box:box": {"hostname": "a", "clock": {}}, "test-box:other": {"deep": {}}}`,
			want: "",
		},
		{
			name: "a container that held nothing is created by its first leaf",
			from: `{"test-box:box": {"hostname": "a", "clock": {}}}`,
			to:   `{"test-box:box": {"hostname": "a", "clock": {"timezone": "UTC"}}}`,
			want: `box {
+  clock {
+    timezone UTC;
+  }
}
`,
		},
		{
			name: "an empty presence container is a change",
			from: `{"test-box:box": {"port": [{"name": "e1"}]}}`,
			to:   `{"test-box:box": {"port": [{"name": "e1", "test-aug:dhcp": {}}]}}`,
			want: `box {
  port e1 {
+    dhcp
  }
}
`,
		},
		{
			name: "a default value is a change only in an entry one side has",
			from: `{"test-box:box": {"port": [{"name": "e1"}, {"name": "e2", "mtu": 1500}, {"name": "e3", "mtu": 1500}]}}`,
			to:   `{"test-box:box": {"port": [{"name": "e1", "mtu": 1500}, {"name": "e2"}, {"name": "e3", "mtu": 9000}, {"name": "e4", "mtu": 1500}]}}`,
			want: `box {
  port e3 {
=    mtu 9000;
  }
+  port e4 {
+    mtu 1500;
+  }
}
`,
		},
	} {
		if got := render(t, mgr, tc.from, tc.to); got != tc.want {
			t.Errorf("%s:\n--- got\n%s--- want\n%s", tc.name, got, tc.want)
		}
	}
}

// Without a schema the shape of the JSON has to do.
func TestDiffNoSchema(t *testing.T) {
	got := render(t, nil,
		`{"m:top": {"item": [{"name": "a", "x": 1}], "tags": ["one"]}}`,
		`{"m:top": {"item": [{"name": "a", "x": 2}], "tags": ["one", "two"]}}`)
	want := `top {
  item a {
=    x 2;
  }
+  tags two;
}
`
	if got != want {
		t.Errorf("--- got\n%s--- want\n%s", got, want)
	}
}

func TestDiffBadJSON(t *testing.T) {
	if _, err := Diff(nil, []byte(`{"a": `), []byte(`{}`)); err == nil {
		t.Error("truncated JSON accepted")
	}
	if _, err := Diff(nil, []byte(`[]`), []byte(`{}`)); err == nil {
		t.Error("a datastore that is not an object accepted")
	}
}

func TestNumCmp(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"e2", "e10", -1}, {"e10", "e2", 1}, {"e1", "e1", 0},
		{"e1", "e1.100", -1}, {"a", "b", -1}, {"10.0.0.2", "10.0.0.10", -1},
		{"e01", "e1", 0}, {"", "a", -1},
	} {
		got := numCmp(tc.a, tc.b)
		if (got < 0) != (tc.want < 0) || (got > 0) != (tc.want > 0) {
			t.Errorf("numCmp(%q, %q) = %d, want sign of %d", tc.a, tc.b, got, tc.want)
		}
	}
}
