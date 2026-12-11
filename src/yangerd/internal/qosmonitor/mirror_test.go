package qosmonitor

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const mirrorFilters = `[
	{"protocol":"all","pref":10,"kind":"matchall","chain":0},
	{"protocol":"all","pref":10,"kind":"matchall","chain":0,"options":{"handle":1,"not_in_hw":true,
	 "actions":[{"order":1,"kind":"mirred","mirred_action":"mirror","direction":"egress","to_dev":"e5",
	             "control_action":{"type":"continue"},"index":1,"ref":1,"bind":1}]}},
	{"protocol":"all","pref":900,"kind":"matchall","chain":0,"options":{"handle":1,
	 "actions":[{"order":1,"kind":"skbedit","priority":":3","control_action":{"type":"pipe"}}]}}]`

func TestMirrorTo(t *testing.T) {
	if got := mirrorTo(json.RawMessage(mirrorFilters)); got != "e5" {
		t.Fatalf("want e5, got %q", got)
	}
	gone := strings.Replace(mirrorFilters, `"to_dev":"e5"`, `"to_dev":"*"`, 1)
	if got := mirrorTo(json.RawMessage(gone)); got != "" {
		t.Fatalf("want nothing, got %q", got)
	}
	if got := mirrorTo(json.RawMessage(`[]`)); got != "" {
		t.Fatalf("want nothing, got %q", got)
	}
}

func TestBuildMirror(t *testing.T) {
	for _, tc := range []struct {
		in, out, dir string
	}{
		{"e5", "e5", "both"},
		{"e5", "", "ingress"},
		{"", "e5", "egress"},
	} {
		got := buildJSON(t, port{TxQueues: 1, MirrorIn: tc.in, MirrorOut: tc.out}, Modules{})
		want := map[string]any{"infix-interfaces:mirror": map[string]any{
			"destination": "e5", "direction": tc.dir,
		}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: want %v, got %v", tc.dir, want, got)
		}
	}
}
