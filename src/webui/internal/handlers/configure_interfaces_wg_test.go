// SPDX-License-Identifier: MIT

package handlers

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"infix/webui/internal/testutil"
)

func TestParseWGPrivateKey(t *testing.T) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw := base64.StdEncoding.EncodeToString(priv.Bytes())
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	for _, in := range []string{raw, pemKey} {
		got, err := parseWGPrivateKey(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if !got.Equal(priv) {
			t.Fatalf("%q: key mismatch", in)
		}
	}

	rsaDER, _ := x509.MarshalPKCS8PrivateKey(mustRSA(t))
	rsaPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rsaDER}))
	for _, in := range []string{"not a key", base64.StdEncoding.EncodeToString([]byte("short")), rsaPEM} {
		if _, err := parseWGPrivateKey(in); err == nil {
			t.Fatalf("%q: expected error", in)
		}
	}
}

func mustRSA(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestAddWireGuardPeer(t *testing.T) {
	const key = "KJGZSLIZ721uZAuDDo/sEToc+MPSsbY+/CUNPL9nmAM="
	add := func(bag, pub string) (*httptest.ResponseRecorder, *testutil.MockFetcher) {
		rc := testutil.NewMockFetcher()
		rc.SetResponse(truststoreBagsPath, map[string]any{"ietf-truststore:truststore": map[string]any{
			"public-key-bags": map[string]any{"public-key-bag": []any{
				map[string]any{"name": "laptop"}, map[string]any{"name": "site-b"}}}}})
		rc.SetResponse(candidatePath+wgTarget("wg0"), map[string]any{"ietf-interfaces:interfaces": map[string]any{
			"interface": []any{map[string]any{"name": "wg0", "infix-interfaces:wireguard": map[string]any{
				"peers": []any{map[string]any{"public-key-bag": "laptop"}}}}}}})
		h := &ConfigureInterfacesHandler{RC: rc}
		r := httptest.NewRequest("POST", "/", strings.NewReader(url.Values{"bag": {bag}, "public-key": {pub}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("name", "wg0")
		w := httptest.NewRecorder()
		h.AddWireGuardPeer(w, r)
		return w, rc
	}

	for _, c := range []struct{ what, bag, pub string }{
		{"a bag that is a peer already", "laptop", ""},
		{"a key for an existing bag", "site-b", key},
		{"a missing bag without a key", "phone", ""},
	} {
		if w, rc := add(c.bag, c.pub); w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
			t.Errorf("%s: status %d, patches %d", c.what, w.Code, len(rc.Patches))
		}
	}

	_, rc := add("site-b", "")
	if len(rc.Patches) != 1 || len(rc.Patches[0].Edits) != 1 {
		t.Fatalf("existing bag: patches %+v", rc.Patches)
	}
	_, rc = add("my phone", key)
	if len(rc.Patches) != 1 {
		t.Fatalf("new bag: patches %+v", rc.Patches)
	}
	var got []string
	for _, e := range rc.Patches[0].Edits {
		got = append(got, e.Op+" "+e.Target)
	}
	want := "merge /ietf-truststore:truststore/public-key-bags/public-key-bag=my%20phone\n" +
		"replace /ietf-interfaces:interfaces/interface=wg0/infix-interfaces:wireguard/peers=my%20phone"
	if strings.Join(got, "\n") != want {
		t.Errorf("edits\n%s", strings.Join(got, "\n"))
	}
}

func TestParseWGPeer(t *testing.T) {
	form := func(v url.Values) (map[string]any, string, error) {
		r := httptest.NewRequest("POST", "/", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return parseWGPeer(r)
	}

	peer, key, err := form(url.Values{
		"bag":                  {"laptop"},
		"public-key":           {"KJGZSLIZ721uZAuDDo/sEToc+MPSsbY+/CUNPL9nmAM="},
		"endpoint":             {"192.0.2.1"},
		"endpoint-port":        {"51820"},
		"allowed-ips":          {"10.0.0.2/32, fd00::2/128"},
		"persistent-keepalive": {"25"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"public-key-bag":       "laptop",
		"endpoint":             "192.0.2.1",
		"endpoint-port":        uint16(51820),
		"allowed-ips":          []string{"10.0.0.2/32", "fd00::2/128"},
		"persistent-keepalive": uint64(25),
	}
	if !reflect.DeepEqual(peer, want) || key != "KJGZSLIZ721uZAuDDo/sEToc+MPSsbY+/CUNPL9nmAM=" {
		t.Errorf("got %v %q", peer, key)
	}

	for _, bad := range []url.Values{
		{"bag": {""}},
		{"bag": {"b"}, "public-key": {"short"}},
		{"bag": {"b"}, "endpoint": {"vpn.example.com"}},
		{"bag": {"b"}, "allowed-ips": {"10.0.0.2"}},
		{"bag": {"b"}, "persistent-keepalive": {"0"}},
	} {
		if _, _, err := form(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
