package handlers

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"infix/webui/internal/testutil"
)

// The modem form merges what it shows and removes what was left empty.
// postBridgeForm names the interface br0.
func TestSaveWwan(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureInterfacesHandler{RC: rc}
	postBridgeForm(t, h.SaveWwan, "/configure/interfaces/br0/wwan", url.Values{
		"modem": {"modem0"},
		"apn":   {"internet"},
	})
	if len(rc.Patches) != 1 {
		t.Fatalf("patches: %+v", rc.Patches)
	}
	var merged string
	removed := map[string]bool{}
	for _, e := range rc.Patches[0].Edits {
		switch e.Op {
		case "merge":
			got, _ := json.Marshal(e.Value)
			merged = string(got)
		case "remove":
			removed[e.Target[strings.Index(e.Target, "/infix-interfaces:wwan"):]] = true
		}
	}
	want := `{"ietf-interfaces:interface":[{"infix-interfaces:wwan":{"bearer":{"apn":"internet","roaming":false},"modem":"modem0"},"name":"br0"}]}`
	if merged != want {
		t.Errorf("merge: %s", merged)
	}
	for _, leaf := range []string{"/sim", "/bearer/authentication", "/bearer/ip-type", "/bearer/route-preference"} {
		if !removed["/infix-interfaces:wwan"+leaf] {
			t.Errorf("%s not removed: %v", leaf, removed)
		}
	}
}

func TestSaveWwanAuthNeedsCredentials(t *testing.T) {
	rc := testutil.NewMockFetcher()
	h := &ConfigureInterfacesHandler{RC: rc}
	w := postBridgeForm(t, h.SaveWwan, "/configure/interfaces/br0/wwan", url.Values{"auth": {"on"}})
	if len(rc.Patches) != 0 || w.Code != 422 {
		t.Errorf("code %d, patches %+v", w.Code, rc.Patches)
	}
}
