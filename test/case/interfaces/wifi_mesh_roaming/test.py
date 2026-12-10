#!/usr/bin/env python3
"""
WiFi Mesh backhaul with roaming Access Points

Verifies the setup from the blog post "Seamless Wi-Fi with Mesh Backhaul
and Roaming", https://www.kernelkit.org/posts/wifi-mesh-roaming/

Three gateway nodes, gw1, gw2 and gw3, each have two radios:

- the mesh radio is an 802.11s mesh point.  The three join one mesh,
  "backhaul", on 5GHz.  It carries traffic between the nodes, so only
  gw1 needs a wire to the rest of the LAN
- the ap radio is a WPA2/WPA3-personal Access Point on 2.4GHz.  All three use
  the same SSID, "campus", and the same 802.11r mobility domain, so a
  client roams between them as in one network

Each node bridges its mesh and AP into br0, gw1 also its wired uplink, so
the mesh is a transparent layer-2 backhaul.  A fourth node is the client.

The test verifies that:

1. the three nodes form a mesh: each lists the other two as peers, and
   reports its mesh id and that forwarding is enabled
2. the client associates to the "campus" SSID
3. traffic reaches the client across the mesh backhaul: the host behind
   gw1 pings the client, which is attached to one of the gw APs
4. a node lists the paths it uses through the mesh: after the host
   behind gw1 has pinged gw2 and gw3, gw1 has an active path to each
5. the client roams: it is connected to one of the three gw APs, and when
   that AP is taken down it moves to another gw with the same SSID and
   mobility domain, its BSSID changes, and traffic recovers
6. the mesh survives a change of its settings: with a new mesh id on all
   three nodes they form the mesh again

In simulation every radio hears every other at the same strength, so
nothing makes the client drift between APs.  Step 5 forces the move
instead, which checks that a second AP accepts the client and that the
backhaul re-converges.
"""
import infamy
import infamy.wifi as wifi
from infamy.util import until, parallel

SSID = "campus"
MESH_ID = "backhaul"
MESH_PSK = "meshmeshmesh"
WIFI_PSK = "infixinfix"

CLIENT_IP = "10.0.0.9"
HOST_IP = "10.0.0.1"
GWS = ["gw1", "gw2", "gw3"]
GW_IPS = {"gw1": "10.0.0.11", "gw2": "10.0.0.12", "gw3": "10.0.0.13"}

SECRETS = {"mesh-secret": MESH_PSK, "wifi-secret": WIFI_PSK}


def gw_config(mesh, ap, ip, uplink=None):
    interfaces = [
        {"name": "br0", "type": "infix-if-type:bridge", "enabled": True,
         "ietf-ip:ipv4": {"address": [{"ip": ip, "prefix-length": 24}]}},
        wifi.iface("wifi0", {
            "radio": mesh,
            "mesh-point": {
                "mesh-id": MESH_ID,
                "security": {"secret": "mesh-secret"},
            },
        }, bridge="br0"),
        wifi.iface("wifi1", {
            "radio": ap,
            "access-point": {
                "ssid": SSID,
                "security": {"mode": "wpa2-wpa3-personal", "secret": "wifi-secret"},
                "roaming": {
                    "dot11r": {"mobility-domain": "hash"},
                    "dot11k": {},
                    "dot11v": {},
                },
            },
        }, bridge="br0"),
    ]
    if uplink:
        interfaces.append({
            "name": uplink, "enabled": True,
            "infix-interfaces:bridge-port": {"bridge": "br0"},
        })
    return {
        "ietf-hardware": wifi.hardware(
            wifi.radio(mesh, band="5GHz", channel=36),
            wifi.radio(ap, band="2.4GHz", channel=1)),
        "ietf-keystore": wifi.keystore(SECRETS),
        "ietf-interfaces": {"interfaces": {"interface": interfaces}},
    }


with infamy.Test() as test:
    with test.step("Set up topology and attach to gw1, gw2, gw3 and the client"):
        env = infamy.Env()
        # Connect to all four nodes concurrently -- each attach probes the
        # node and downloads its YANG models, so doing them in parallel cuts
        # the setup time roughly four-fold.
        gw1, gw2, gw3, client, gw1sh, gw2sh, gw3sh, clientsh = parallel(
            lambda: env.attach("gw1", "mgmt"),
            lambda: env.attach("gw2", "mgmt"),
            lambda: env.attach("gw3", "mgmt"),
            lambda: env.attach("client", "mgmt"),
            lambda: env.attach("gw1", "mgmt", "ssh"),
            lambda: env.attach("gw2", "mgmt", "ssh"),
            lambda: env.attach("gw3", "mgmt", "ssh"),
            lambda: env.attach("client", "mgmt", "ssh"),
        )
        gw_duts = [gw1, gw2, gw3]
        shells = {"gw1": gw1sh, "gw2": gw2sh, "gw3": gw3sh}
        gws = list(zip(GWS, gw_duts))

        wifi.skip_unless_supported(test, client, *gw_duts)

    with test.step("Configure gw1, gw2, gw3 as mesh nodes with a roaming AP"):
        gw1_uplink = gw1["uplink"]
        parallel(*[lambda name=name, dut=dut:
                   dut.put_config_dicts(gw_config(dut["mesh"], dut["ap"], GW_IPS[name],
                                                  uplink=gw1_uplink if name == "gw1" else None))
                   for name, dut in gws])

    with test.step("Configure the client as a station for the 'campus' SSID"):
        client.put_config_dicts({
            "ietf-hardware": wifi.hardware(wifi.radio(client["wifi"], band="2.4GHz", channel=1)),
            "ietf-keystore": wifi.keystore(SECRETS),
            "ietf-interfaces": {"interfaces": {"interface": [
                wifi.iface("wifi0", {
                    "radio": client["wifi"],
                    "station": {
                        "ssid": SSID,
                        "security": {"mode": "auto", "secret": "wifi-secret"},
                    },
                }, ipv4={"address": [{"ip": CLIENT_IP, "prefix-length": 24}]}),
            ]}},
        })

    with test.step("Verify each node lists the other two nodes as mesh peers"):
        mesh_macs = {name: wifi.phys_address(dut, "wifi0") for name, dut in gws}
        for name, dut in gws:
            until(lambda dut=dut, mesh_mac=mesh_macs[name]:
                  wifi.mesh_peer_macs(dut) == set(mesh_macs.values()) - {mesh_mac},
                  interval=2)

    with test.step("Verify each node reports mesh-id 'backhaul' with forwarding enabled"):
        for name, dut in gws:
            until(lambda dut=dut: wifi.mesh_point(dut).get("mesh-id") == MESH_ID and
                  wifi.mesh_point(dut).get("forwarding") is True,
                  attempts=30, interval=2)

    with test.step("Verify the client associates to the 'campus' SSID"):
        wifi.until_diagnosed(env, lambda: wifi.associated(client, SSID),
                             interval=2, ap=("gw1", "gw2", "gw3"),
                             ap_ifaces=("wifi1",), clients=("client",))

    # The client reports the BSSID it is on; with all three APs sharing the
    # SSID, that BSSID is what tells them apart.
    aps = {wifi.phys_address(dut, "wifi1"): (name, dut) for name, dut in gws}

    def on_campus_ap(*not_on):
        bssid = wifi.station_bssid(client)
        return bssid if bssid in aps and bssid not in not_on else None

    with test.step("Verify the client is connected to one of the campus APs"):
        first_bssid = until(on_campus_ap, interval=2)
        first_ap, first_dut = aps[first_bssid]
        print(f"client is on {first_ap} ({first_bssid})")

    # The host sits on the wired LAN behind gw1; reaching the client proves
    # the frames cross the mesh backhaul (the client may be on any gw's AP).
    hlan = env["host"]["lan"]
    with infamy.IsolatedMacVlan(hlan) as ns:
        ns.addip(HOST_IP)

        # Give a ping a few tries, the radios have just come up.
        def reaches(addr):
            try:
                ns.ping(addr)
                return True
            except Exception:
                return False

        with test.step("Verify the client is reachable across the mesh"):
            until(lambda: reaches(CLIENT_IP), interval=2)

        with test.step("Verify gw2 and gw3 answer ping from the host across the mesh"):
            until(lambda: reaches(GW_IPS["gw2"]) and reaches(GW_IPS["gw3"]), interval=2)

        with test.step("Verify gw1 lists an active mesh path to gw2 and to gw3"):
            def paths_to_peers():
                paths = wifi.mesh_paths(gw1)
                return all(paths.get(mac, {}).get("active") and
                           paths[mac].get("next-hop", "").lower() in (mesh_macs["gw2"], mesh_macs["gw3"])
                           for mac in (mesh_macs["gw2"], mesh_macs["gw3"]))
            until(lambda: reaches(GW_IPS["gw2"]) and reaches(GW_IPS["gw3"]) and paths_to_peers(),
                  interval=2)

        with test.step("Take down the client's current AP to force a roam"):
            first_dut.put_config_dicts({"ietf-interfaces": {"interfaces": {
                "interface": [{"name": "wifi1", "enabled": False}]}}})

        with test.step("Verify the client roams to another node's AP"):
            new_bssid = wifi.until_diagnosed(env, lambda: on_campus_ap(first_bssid),
                                             attempts=90, interval=2, ap=("gw1", "gw2", "gw3"),
                                             ap_ifaces=("wifi1",), clients=("client",))
            new_ap, _ = aps[new_bssid]
            print(f"client roamed from {first_ap} to {new_ap}")

        with test.step("Verify connectivity is restored after roaming"):
            until(lambda: reaches(CLIENT_IP), attempts=15, interval=2)

        # A node going down for a reboot or an upgrade asks its clients
        # to move first, so a client with a strong signal roams instead
        # of waiting for the beacons to stop.
        second_bssid = wifi.station_bssid(client)
        second_ap, _ = aps[second_bssid]
        mark = int(clientsh.runsh("wc -l < /var/log/syslog").stdout)

        with test.step("Stop the WiFi service on the client's current node"):
            shells[second_ap].runsh("initctl stop hostapd")

        with test.step("Verify the client roams to the remaining node's AP"):
            third_bssid = until(lambda: on_campus_ap(first_bssid, second_bssid),
                                attempts=30, interval=1)
            third_ap, _ = aps[third_bssid]
            print(f"client roamed from {second_ap} to {third_ap}")

        with test.step("Verify the client was asked to move, given candidates, and roamed without disconnecting"):
            def log():
                return clientsh.runsh(f"tail -n +{mark + 1} /var/log/syslog").stdout
            until(lambda: "Disassociation Imminent" in log(), interval=1)
            assert "Preferred List Available" in log(), log()
            assert "CTRL-EVENT-DISCONNECTED" not in log(), log()

        with test.step("Verify connectivity is restored after the handover"):
            until(lambda: reaches(CLIENT_IP), attempts=15, interval=2)

        with test.step("Start the WiFi service again on the stopped node"):
            shells[second_ap].runsh("initctl start hostapd")

    with test.step("Change the mesh id to 'backhaul2' on gw1, gw2 and gw3"):
        parallel(*[lambda dut=dut: dut.put_config_dicts({"ietf-interfaces": {"interfaces": {
            "interface": [{"name": "wifi0", "infix-interfaces:wifi": {
                "mesh-point": {"mesh-id": "backhaul2"}}}]}}})
                   for name, dut in gws])

    with test.step("Verify each node reports mesh-id 'backhaul2'"):
        for name, dut in gws:
            until(lambda dut=dut: wifi.mesh_point(dut).get("mesh-id") == "backhaul2",
                  attempts=30, interval=2)

    with test.step("Verify each node lists the other two nodes as mesh peers again"):
        for name, dut in gws:
            until(lambda dut=dut, mesh_mac=mesh_macs[name]:
                  wifi.mesh_peer_macs(dut) == set(mesh_macs.values()) - {mesh_mac},
                  interval=2)

    test.succeed()
