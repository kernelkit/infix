#!/usr/bin/env python3
r"""
WiFi Band Steering: a dual-band AP nudges a client onto 5GHz

One DUT is a dual-band Access Point whose two radios sit on the *same*
wireless cell: one radio serves the SSID "campus" on 2.4GHz and the other
serves the same SSID on 5GHz.  Both BSSes are bridged into br0 with a single DHCP
server, so the two bands are one network.  Infix runs all AP radios in a
single hostapd process, which is what lets the cross-radio band-steering
directive resolve (see src/confd/src/hardware.c).

The other DUT is a client with a *single* dual-band radio.  Because both
BSSes share one cell, that one radio hears "campus" on both bands -- the
device band steering acts on.

Enabling 802.11v (`roaming dot11v`) on both BSSes turns on MBO band steering
by default: hostapd tracks which band it has seen a client on and, on the
2.4GHz BSS, suppresses probe responses to a client it has seen on the 5GHz
BSS (`no_probe_resp_if_seen_on`).  A dual-band client is therefore answered
only on 5GHz and associates there; a 2.4-only client, never seen on 5GHz, is
still answered and works normally.  See doc/wifi.md.

The test asserts the client associates to "campus", that band steering lands
it on the 5GHz BSS (not the 2.4GHz one), and that it leases an address -- a
completed association plus DHCP lease is real bidirectional traffic over the
(relayed) radio link.  A client that got in on 2.4GHz before the 5GHz BSS was
up is asked to move once it scans and the 5GHz BSS has seen it; real clients
scan in the background on their own, this one is told to.  With 802.11r on
both BSSes, a client steered from 2.4GHz to 5GHz moves by a fast transition:
the 5GHz BSS fetches the client's key from its 2.4GHz sibling, so the client
is neither rejected nor disconnected on the way.  That is checked with the
5GHz BSS stopped and started in hostapd alone; a configuration change
restarts hostapd and with it every BSS, so the client then logs in afresh.
Last, both BSSes are set to wpa2-personal, which band steering has to work
with as well.

Topology:
....
                       (( 2.4GHz ))
    host ==(mgmt)== ap            ~ one cell ~  client ==(mgmt)== host
                       ((  5GHz  ))         (single dual-band radio)
....
"""
import infamy
import infamy.iface as iface
import infamy.wifi as wifi
from infamy.util import until, parallel

SSID = "campus"
PSK = "infixinfix"          # 8-63 printable ASCII, see doc/wifi.md

# Both BSSes are bridged into br0 behind one DHCP server: the two bands are
# a single subnet, so a lease proves the client reached the network.  A
# two-address pool keeps the lease deterministic.
SUBNET = "192.168.30.0/24"
AP_IP = "192.168.30.1"
POOL_START = "192.168.30.100"
POOL_END = "192.168.30.101"

def steered(ap, client, client_mac):
    """True once the client is on the 5GHz BSS, else tell it to scan."""
    if client_mac in wifi.ap_stations(ap, "wifi1"):
        return True
    wifi.scan(client, "radio2")
    return False


def wpa2_only(apsh, ifname):
    """True once hostapd runs the BSS with WPA2 key management only."""
    out = apsh.runsh(f"sudo hostapd_cli -i {ifname} get_config").stdout
    return "key_mgmt=" in out and "SAE" not in out


def ap_bss(name, radio_name):
    """A band-steering AP BSS on the given radio, bridged into br0."""
    return wifi.iface(name, {
        "radio": radio_name,
        "access-point": {
            "ssid": SSID,
            "security": {"mode": "wpa2-wpa3-personal", "secret": "wifi"},
            # dot11v enables MBO band steering by default; the two BSSes
            # share the SSID so band steering has another band to point at.
            # dot11r makes the move between them a fast transition.
            "roaming": {"dot11v": {}, "dot11r": {"mobility-domain": "hash"}},
        },
    }, bridge="br0")


with infamy.Test() as test:
    with test.step("Set up topology and attach to the ap and the client"):
        env = infamy.Env()
        ap, client, apsh, clientsh = parallel(
            lambda: env.attach("ap", "mgmt"),
            lambda: env.attach("client", "mgmt"),
            lambda: env.attach("ap", "mgmt", "ssh"),
            lambda: env.attach("client", "mgmt", "ssh"),
        )
        wifi.skip_unless_supported(test, ap, client)

    with test.step("Configure the dual-band AP and the client with a single dual-band station radio"):
        # radio2 and radio3 are dut1's two extra radios, both wired to the
        # dedicated band-steering cell (cell2) in test/virt/quad.
        parallel(
            lambda: ap.put_config_dicts({
                "ietf-hardware": wifi.hardware(
                    wifi.radio("radio2", band="2.4GHz", channel=1),
                    wifi.radio("radio3", band="5GHz", channel=36)),
                "ietf-keystore": wifi.keystore({"wifi": PSK}),
                "ietf-interfaces": {"interfaces": {"interface": [
                    {"name": "br0", "type": "infix-if-type:bridge", "enabled": True,
                     "ietf-ip:ipv4": {"address": [
                         {"ip": AP_IP, "prefix-length": 24}]}},
                    ap_bss("wifi0", "radio2"),
                    ap_bss("wifi1", "radio3"),
                ]}},
                "infix-dhcp-server": {"dhcp-server": {"subnet": [{
                    "subnet": SUBNET,
                    "pool": {"start-address": POOL_START, "end-address": POOL_END},
                }]}},
            }),
            # radio2 is the client DUT's extra radio on the band-steering cell
            # (cell2).  No band/channel pinned: the one radio scans both bands and
            # lets band steering decide where it lands.
            lambda: client.put_config_dicts({
                "ietf-hardware": wifi.hardware(wifi.radio("radio2")),
                "ietf-keystore": wifi.keystore({"wifi": PSK}),
                "ietf-interfaces": {"interfaces": {"interface": [
                    wifi.iface("wifi0", {
                        "radio": "radio2",
                        "station": {
                            "ssid": SSID,
                            "security": {"mode": "auto", "secret": "wifi"},
                        },
                    }, ipv4={"infix-dhcp-client:dhcp": {}}),
                ]}},
            }),
        )

    with test.step("Verify the client associates to the 'campus' SSID"):
        until(lambda: wifi.associated(client, SSID), interval=2)
        client_mac = wifi.phys_address(client, "wifi0")

    with test.step("Verify band steering put the client on the 5GHz BSS"):
        # Steered: the client shows up on the 5GHz BSS (wifi1) and not on the
        # 2.4GHz BSS (wifi0) -- the 2.4GHz BSS suppressed its probe responses
        # once it had been seen on 5GHz, or asked the client to move there.
        wifi.until_diagnosed(env, lambda: steered(ap, client, client_mac),
                             attempts=20, interval=10,
                             ap="ap", ap_ifaces=("wifi0", "wifi1"), clients=("client",))
        assert client_mac not in wifi.ap_stations(ap, "wifi0"), \
            "client associated on 2.4GHz; band steering did not steer it to 5GHz"

    with test.step("Verify the client leases an address over 5GHz"):
        until(lambda: iface.is_oper_up(client, "wifi0"), attempts=30)
        until(lambda: iface.address_exist(client, "wifi0", POOL_START) or
              iface.address_exist(client, "wifi0", POOL_END),
              interval=2)

    # Stopping the 5GHz BSS in hostapd, without a configuration change,
    # leaves the 2.4GHz BSS running: the client falls back to it and logs
    # in there, so that BSS now holds its 802.11r key.  Once the 5GHz BSS
    # is back the client is steered to it again, and the move is a fast
    # transition only if the 5GHz BSS gets the key from its sibling.
    with test.step("Stop the 5GHz BSS in hostapd"):
        apsh.runsh("sudo hostapd_cli -i wifi1 disable")

    with test.step("Verify the client falls back to the 2.4GHz BSS and logs in there"):
        until(lambda: client_mac in wifi.ap_stations(ap, "wifi0"),
              attempts=90, interval=2)

    mark = int(clientsh.runsh("wc -l < /var/log/syslog").stdout)

    with test.step("Start the 5GHz BSS in hostapd again"):
        apsh.runsh("sudo hostapd_cli -i wifi1 enable")

    with test.step("Verify the 5GHz BSS is reported as an access point with the SSID again"):
        until(lambda: wifi.ap_ssid(ap, "wifi1") == SSID, attempts=30, interval=2)

    with test.step("Verify a scanning client is steered to the 5GHz BSS by a fast transition"):
        def client_log():
            return clientsh.runsh(f"tail -n +{mark + 1} /var/log/syslog").stdout
        try:
            until(lambda: steered(ap, client, client_mac), attempts=25, interval=10)
        except Exception as err:
            raise AssertionError(client_log()) from err
        log = client_log()
        assert "CTRL-EVENT-AUTH-REJECT" not in log, log
        assert "CTRL-EVENT-ASSOC-REJECT" not in log, log
        assert "CTRL-EVENT-DISCONNECTED" not in log, log

    # The 5GHz BSS goes away: the client falls back to 2.4GHz once the
    # 5GHz radio has not seen it for a minute.  When the 5GHz BSS comes
    # back, the client is connected on the wrong band.  A client that
    # scans is seen on 5GHz again and gets asked to move there.  Real
    # clients scan in the background on their own, this one is told to.
    with test.step("Disable the 5GHz BSS"):
        ap.put_config_dicts({"ietf-interfaces": {"interfaces": {
            "interface": [{"name": "wifi1", "enabled": False}]}}})

    with test.step("Verify the client falls back to the 2.4GHz BSS"):
        until(lambda: client_mac in wifi.ap_stations(ap, "wifi0"),
              attempts=90, interval=2)

    with test.step("Enable the 5GHz BSS again"):
        ap.put_config_dicts({"ietf-interfaces": {"interfaces": {
            "interface": [{"name": "wifi1", "enabled": True}]}}})
        until(lambda: iface.is_oper_up(ap, "wifi1"), interval=2)

    with test.step("Verify both BSSes are reported as access points with the SSID"):
        until(lambda: wifi.ap_ssid(ap, "wifi1") == SSID, attempts=30, interval=2)
        assert wifi.ap_ssid(ap, "wifi0") == SSID, wifi.ap_ssid(ap, "wifi0")

    with test.step("Verify a scanning client is steered back to the 5GHz BSS"):
        until(lambda: steered(ap, client, client_mac), attempts=20, interval=10)
        assert client_mac not in wifi.ap_stations(ap, "wifi0"), \
            "client still associated on 2.4GHz"

    with test.step("Verify the client still has its address after the move"):
        until(lambda: iface.address_exist(client, "wifi0", POOL_START) or
              iface.address_exist(client, "wifi0", POOL_END),
              attempts=30, interval=2)

    with test.step("Set the security mode of both BSSes to wpa2-personal"):
        ap.put_config_dicts({"ietf-interfaces": {"interfaces": {"interface": [
            {"name": name, "infix-interfaces:wifi": {"access-point": {
                "security": {"mode": "wpa2-personal"}}}}
            for name in ("wifi0", "wifi1")]}}})

    with test.step("Verify both BSSes run in hostapd with wpa2-personal"):
        until(lambda: wpa2_only(apsh, "wifi0"), attempts=30, interval=2)
        until(lambda: wpa2_only(apsh, "wifi1"), attempts=30, interval=2)

    with test.step("Verify the client associates to the 'campus' SSID with wpa2-personal"):
        until(lambda: wifi.associated(client, SSID), attempts=60, interval=2)
        until(lambda: client_mac in wifi.ap_stations(ap, "wifi0") or
              client_mac in wifi.ap_stations(ap, "wifi1"), attempts=30, interval=2)

    test.succeed()
