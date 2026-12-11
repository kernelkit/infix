#!/usr/bin/env python3
"""DHCPv6 Basic

Enable a DHCPv6 client and verify it requests an IPv6 lease from a
DHCPv6 server that is then set on the interface.

The default route, learned from the router advertisement, must be a
static route with the DHCPv6 route preference, the same as a route
from a DHCPv4 server.  A changed route preference must reach the route,
and the route must be removed with the client.

"""

import infamy
from infamy.util import parallel
import infamy.dhcp
import infamy.iface as iface
import infamy.route as route
from   infamy.util import until


def checkrun():
    """Check DHCPv6 client is running"""
    res = tgtssh.runsh(f"pgrep -f 'odhcp6c.*{port}'")
    return res.returncode == 0


def check_dns_resolution():
    """Check if DNS resolution works by pinging FQDN"""
    rc = tgtssh.runsh(f"ping -6 -c1 -w5 {VERIFY}")
    return rc.returncode == 0


with infamy.Test() as test:
    SERVER = '2001:db8::1'
    CLIENT = '2001:db8::42'
    DOMAIN = 'example.com'
    VERIFY = 'server.' + DOMAIN

    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        client, tgtssh = parallel(lambda: env.attach("client", "mgmt"),
                                  lambda: env.attach("client", "mgmt", "ssh"))
        host = env["host"]["data"]
        port = client["data"]

    with infamy.IsolatedMacVlan(host) as netns:
        netns.addip(SERVER, prefix_length=64, proto="ipv6")
        with infamy.dhcp.Server6Dnsmasq(netns,
                                        start=CLIENT,
                                        end=CLIENT,
                                        dns=SERVER,
                                        domain=DOMAIN,
                                        address=SERVER):

            with test.step("Configure DHCPv6 client"):
                config = {
                    "interfaces": {
                        "interface": [{
                            "name": f"{port}",
                            "ipv6": {
                                "enabled": True,
                                "infix-dhcpv6-client:dhcp": {
                                    "option": [
                                        {"id": "dns-server"},
                                        {"id": "domain-search"}
                                    ]
                                }
                            }
                        }]
                    }
                }
                client.put_config_dicts({"ietf-interfaces": config})

            with test.step("Verify DHCPv6 client is running"):
                until(checkrun)

            with test.step(f"Verify client lease for {CLIENT}"):
                until(lambda: iface.address_exist(client, port, CLIENT, prefix_length=128), attempts=30)

            with test.step("Verify client default route ::/0 is static with preference 5"):
                until(lambda: route.ipv6_route_exist(client, "::/0", proto="ietf-routing:static",
                                                     pref=5, active_check=True), attempts=20)

            with test.step("Verify client domain name resolution"):
                # DNS configuration may take a moment, especially on ARM hardware
                until(check_dns_resolution, attempts=20)

            with test.step("Verify the lease lists DNS server 2001:db8::1 and search domain example.com"):
                until(lambda: infamy.dhcp.client_lease_option(client, port, "dns-server", "ipv6") == [SERVER])
                assert infamy.dhcp.client_lease_option(client, port, "search", "ipv6") == [DOMAIN]

            with test.step("Set DHCPv6 route preference 20"):
                config["interfaces"]["interface"][0]["ipv6"]["infix-dhcpv6-client:dhcp"]["route-preference"] = 20
                client.put_config_dicts({"ietf-interfaces": config})

            with test.step("Verify client default route ::/0 has preference 20"):
                until(lambda: route.ipv6_route_exist(client, "::/0", proto="ietf-routing:static",
                                                     pref=20, active_check=True), attempts=30)

            with test.step("Remove DHCPv6 client"):
                client.put_config_dicts({}, delete=[
                    f"/ietf-interfaces:interfaces/interface[name='{port}']"
                    "/ietf-ip:ipv6/infix-dhcpv6-client:dhcp"
                ])

            with test.step("Verify client default route ::/0 is removed"):
                until(lambda: not route.ipv6_route_exist(client, "::/0", proto="ietf-routing:static"),
                      attempts=30)

    test.succeed()
