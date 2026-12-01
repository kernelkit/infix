package relaymonitor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kernelkit/infix/src/yangerd/internal/tree"
)

const sample = `{
  "servers": [
    { "address": "192.168.2.2", "port": 67, "requests": 4, "replies": 3, "last-reply": "2026-12-01T12:56:41Z" }
  ],
  "interfaces": [
    { "name": "br0", "gateway-address": "192.168.1.1",
      "servers": [
      ],
      "ports": [
        { "name": "e1", "vid": 0, "requests": 3, "relayed": 2, "dropped": 1, "replies": 2,
          "client": { "mac": "02:00:00:00:00:AA", "time": "2026-12-01T12:56:41Z", "address": "192.168.1.42", "server": "192.168.2.2" } },
        { "name": "e2", "vid": 0, "requests": 2, "relayed": 2, "dropped": 0, "replies": 1,
          "client": { "mac": "02:00:00:00:00:BB", "time": "2026-12-01T12:56:40Z" } },
        { "name": "e3", "vid": 0, "requests": 0, "relayed": 0, "dropped": 0, "replies": 0 }
      ] },
    { "name": "e5", "gateway-address": "10.0.0.1",
      "servers": [
        { "address": "10.0.9.9", "port": 67, "requests": 1, "replies": 0 }
      ],
      "ports": [
        { "name": "e5", "vid": 0, "requests": 1, "relayed": 1, "dropped": 0, "replies": 0,
          "client": { "mac": "02:00:00:00:00:CC", "time": "2026-12-01T12:56:39Z" } }
      ] }
  ]
}`

// get returns the value at a path of object keys and list indexes.
func get(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, step := range path {
		switch s := step.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("%v: not an object at %q", path, s)
			}
			v = m[s]
		case int:
			l, ok := v.([]any)
			if !ok || s >= len(l) {
				t.Fatalf("%v: no element %d", path, s)
			}
			v = l[s]
		}
	}
	return v
}

func decode(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTransform(t *testing.T) {
	var st status
	if err := json.Unmarshal([]byte(sample), &st); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(transform(st))
	if err != nil {
		t.Fatal(err)
	}
	v := decode(t, raw)

	checks := []struct {
		want any
		path []any
	}{
		{"192.168.2.2", []any{"server", 0, "address"}},
		{4.0, []any{"server", 0, "statistics", "requests-sent"}},
		{"2026-12-01T12:56:41Z", []any{"server", 0, "statistics", "last-reply"}},
		{"192.168.1.1", []any{"interface", 0, "gateway-address"}},
		// A bridge sums its ports and has no client of its own
		{5.0, []any{"interface", 0, "statistics", "requests-received"}},
		{1.0, []any{"interface", 0, "statistics", "requests-dropped"}},
		{nil, []any{"interface", 0, "client"}},
		{nil, []any{"interface", 0, "server"}},
		{"e1", []any{"interface", 0, "port", 0, "name"}},
		{"02:00:00:00:00:aa", []any{"interface", 0, "port", 0, "client", "phys-address"}},
		{"192.168.1.42", []any{"interface", 0, "port", 0, "client", "address"}},
		{nil, []any{"interface", 0, "port", 1, "client", "address"}},
		{nil, []any{"interface", 0, "port", 2, "client"}},
		// Not a bridge: no port list, the client is the interface's
		{nil, []any{"interface", 1, "port"}},
		{"02:00:00:00:00:cc", []any{"interface", 1, "client", "phys-address"}},
		{1.0, []any{"interface", 1, "statistics", "requests-relayed"}},
		{"10.0.9.9", []any{"interface", 1, "server", 0, "address"}},
		{nil, []any{"interface", 1, "server", 0, "statistics", "last-reply"}},
	}
	for _, c := range checks {
		if got := get(t, v, c.path...); got != c.want {
			t.Errorf("%v = %v, want %v", c.path, got, c.want)
		}
	}
}

// The relay agent counts in unsigned long.
func TestCounterWraps(t *testing.T) {
	var p port
	if err := json.Unmarshal([]byte(`{"requests": 4294967298}`), &p); err != nil || p.Requests != 2 {
		t.Errorf("requests %d, %v", p.Requests, err)
	}
}

func wait(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// The file is replaced with rename(), and removed when the daemon exits.
func TestFollowsFile(t *testing.T) {
	tr := tree.New()
	m := New(tr, nil)
	m.path = filepath.Join(t.TempDir(), "run", "status.json")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	wait(t, func() bool {
		_, err := os.Stat(filepath.Dir(m.path))
		return err == nil
	}, "the directory")
	if tr.Get(treeKey) != nil {
		t.Fatal("state without a status file")
	}

	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(sample), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, m.path); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { return tr.Get(treeKey) != nil }, "state after rename")
	if got := get(t, decode(t, tr.Get(treeKey)), "interface", 0, "name"); got != "br0" {
		t.Errorf("interface = %v, want br0", got)
	}

	if err := os.Remove(m.path); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { return tr.Get(treeKey) == nil }, "state removed")
}
