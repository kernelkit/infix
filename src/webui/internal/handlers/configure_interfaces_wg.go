// SPDX-License-Identifier: MIT

package handlers

import (
	"encoding/base64"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"infix/webui/internal/restconf"
)

const truststoreBagsPath = candidatePath + "/ietf-truststore:truststore/public-key-bags"

type truststoreBagsWrapper struct {
	Truststore struct {
		PublicKeyBags struct {
			PublicKeyBag []struct {
				Name string `json:"name"`
			} `json:"public-key-bag"`
		} `json:"public-key-bags"`
	} `json:"ietf-truststore:truststore"`
}

func wgTarget(name string) string {
	return ifaceTarget(name) + "/infix-interfaces:wireguard"
}

// optPort reads an optional port number field, nil when empty.
func optPort(r *http.Request, field, label string) (*uint16, error) {
	v := strings.TrimSpace(r.FormValue(field))
	if v == "" {
		return nil, nil
	}
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("%s: %q is not a number from 0 to 65535", label, v)
	}
	p := uint16(n)
	return &p, nil
}

// SaveWireGuard sets the listen port and private key of a WireGuard
// interface.
// POST /configure/interfaces/{name}/wireguard
func (h *ConfigureInterfacesHandler) SaveWireGuard(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	key := strings.TrimSpace(r.FormValue("private-key"))
	if key == "" {
		renderSaveError(w, fmt.Errorf("private key is required"))
		return
	}
	port, err := optPort(r, "listen-port", "listen port")
	if err != nil {
		renderSaveError(w, err)
		return
	}

	p := restconf.NewYangPatch(candidatePath)
	p.Merge(wgTarget(name)+"/private-key", map[string]any{"infix-interfaces:private-key": key})
	if port != nil {
		p.Merge(wgTarget(name)+"/listen-port", map[string]any{"infix-interfaces:listen-port": *port})
	} else {
		p.Remove(wgTarget(name) + "/listen-port")
	}
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s wireguard: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSaved(w, "WireGuard settings staged")
}

// wgPeerState reports whether a key bag is in the truststore, and whether
// it is a peer of the interface already.
func (h *ConfigureInterfacesHandler) wgPeerState(r *http.Request, name, bag string) (inStore, isPeer bool, err error) {
	var bags truststoreBagsWrapper
	if err := h.RC.Get(r.Context(), truststoreBagsPath, &bags); err != nil && !restconf.IsNotFound(err) {
		return false, false, err
	}
	for _, b := range bags.Truststore.PublicKeyBags.PublicKeyBag {
		inStore = inStore || b.Name == bag
	}
	var ifs struct {
		Interfaces struct {
			Interface []struct {
				WireGuard struct {
					Peers []struct {
						Bag string `json:"public-key-bag"`
					} `json:"peers"`
				} `json:"infix-interfaces:wireguard"`
			} `json:"interface"`
		} `json:"ietf-interfaces:interfaces"`
	}
	if err := h.RC.Get(r.Context(), candidatePath+wgTarget(name), &ifs); err != nil && !restconf.IsNotFound(err) {
		return false, false, err
	}
	for _, i := range ifs.Interfaces.Interface {
		for _, p := range i.WireGuard.Peers {
			isPeer = isPeer || p.Bag == bag
		}
	}
	return inStore, isPeer, nil
}

// AddWireGuardPeer adds the peers of a truststore public key bag to a
// WireGuard interface.  Given a public key it also creates the bag, with
// that as its only key, so a peer can be added in one step.
// POST /configure/interfaces/{name}/wireguard/peers
func (h *ConfigureInterfacesHandler) AddWireGuardPeer(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	peer, bagKey, err := parseWGPeer(r)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	bag := peer["public-key-bag"].(string)

	inStore, isPeer, err := h.wgPeerState(r, name, bag)
	switch {
	case err != nil:
	case isPeer:
		err = fmt.Errorf("%s is a peer of %s already, remove it first to change it", bag, name)
	case inStore && bagKey != "":
		err = fmt.Errorf("key bag %s exists already, leave the public key empty to use it", bag)
	case !inStore && bagKey == "":
		err = fmt.Errorf("key bag %s does not exist, give the peer's public key to create it", bag)
	}
	if err != nil {
		renderSaveError(w, err)
		return
	}

	p := restconf.NewYangPatch(candidatePath)
	if bagKey != "" {
		p.Merge("/ietf-truststore:truststore/public-key-bags/public-key-bag="+restconf.EscapeKey(bag),
			map[string]any{"ietf-truststore:public-key-bag": []map[string]any{{
				"name": bag,
				"public-key": []map[string]any{{
					"name":              bag,
					"public-key-format": x25519PublicKeyFormat,
					"public-key":        bagKey,
				}},
			}}})
	}
	p.Replace(wgTarget(name)+"/peers="+restconf.EscapeKey(bag),
		map[string]any{"infix-interfaces:peers": []map[string]any{peer}})
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure interfaces %s wireguard peer %q: %v", name, bag, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "WireGuard peer staged", "/configure/interfaces")
}

// parseWGPeer reads the add peer form: the peers entry, and the public
// key to store in a new bag, empty when the bag exists already.
func parseWGPeer(r *http.Request) (map[string]any, string, error) {
	bag := strings.TrimSpace(r.FormValue("bag"))
	if bag == "" {
		return nil, "", fmt.Errorf("key bag is required")
	}
	peer := map[string]any{"public-key-bag": bag}

	key := strings.TrimSpace(r.FormValue("public-key"))
	if key != "" {
		raw, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(raw) != 32 {
			return nil, "", fmt.Errorf("public key: not a WireGuard key, expected 44 characters of base64")
		}
	}
	if ep := strings.TrimSpace(r.FormValue("endpoint")); ep != "" {
		if _, err := netip.ParseAddr(ep); err != nil {
			return nil, "", fmt.Errorf("endpoint: %q is not an IP address", ep)
		}
		peer["endpoint"] = ep
	}
	port, err := optPort(r, "endpoint-port", "endpoint port")
	if err != nil {
		return nil, "", err
	}
	if port != nil {
		peer["endpoint-port"] = *port
	}
	var ips []string
	for _, f := range strings.FieldsFunc(r.FormValue("allowed-ips"), func(c rune) bool {
		return c == ',' || c == ' ' || c == '\n' || c == '\r' || c == '\t'
	}) {
		if _, err := netip.ParsePrefix(f); err != nil {
			return nil, "", fmt.Errorf("allowed IPs: %q is not a prefix like 10.0.0.2/32", f)
		}
		ips = append(ips, f)
	}
	if len(ips) > 0 {
		peer["allowed-ips"] = ips
	}
	if v := strings.TrimSpace(r.FormValue("persistent-keepalive")); v != "" {
		n, err := strconv.ParseUint(v, 10, 16)
		if err != nil || n == 0 {
			return nil, "", fmt.Errorf("keepalive: %q is not a number of seconds from 1 to 65535", v)
		}
		peer["persistent-keepalive"] = n
	}
	if psk := strings.TrimSpace(r.FormValue("preshared-key")); psk != "" {
		peer["preshared-key"] = psk
	}
	return peer, key, nil
}

// DeleteWireGuardPeer removes the peers of one key bag from a WireGuard
// interface.  The bag stays in the truststore, other interfaces may use it.
// DELETE /configure/interfaces/{name}/wireguard/peers/{bag}
func (h *ConfigureInterfacesHandler) DeleteWireGuardPeer(w http.ResponseWriter, r *http.Request) {
	name, bag := r.PathValue("name"), r.PathValue("bag")
	if err := h.RC.Delete(r.Context(), candidatePath+wgTarget(name)+"/peers="+restconf.EscapeKey(bag)); err != nil {
		log.Printf("configure interfaces %s wireguard peer %q delete: %v", name, bag, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "WireGuard peer removed", "/configure/interfaces")
}
