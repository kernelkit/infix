#!/usr/bin/env python3
"""DHCPv6 Prefix Delegation

Verify DHCPv6 prefix delegation (IA_PD) where a client requests an IPv6
prefix from a DHCPv6 server.  This is commonly used on WAN interfaces of
routers to obtain a prefix for distribution to downstream networks.

The client must install an unreachable route for the delegated prefix,
as a static route, to prevent routing loops.

"""

import ipaddress
import infamy, infamy.dhcp
import infamy.route as route
from infamy.util import parallel, until


def checkrun(dut):
    """Check DUT is running DHCPv6 client"""
    res = dut.runsh(f"pgrep -f 'odhcp6c.*{port}'")
    # print(f"Checking for odhcp6c: {res.stdout}")
    if res.stdout.strip() != "":
        return True
    return False


def delegated_prefix(dut):
    """Prefix delegated to the client, or None"""
    lease = infamy.dhcp.client_lease(dut, port, "ipv6") or {}
    prefixes = lease.get("delegated-prefix", [])
    if isinstance(prefixes, dict):
        prefixes = [prefixes]
    for entry in prefixes:
        return entry["prefix"]
    return None


with infamy.Test() as test:
    SERVER = '2001:db8::1'
    CLIENT = '2001:db8::42'
    PREFIX = '2001:db8:1::/48'

    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        client, tgtssh = parallel(lambda: env.attach("client", "mgmt"),
                                  lambda: env.attach("client", "mgmt", "ssh"))
        host = env["host"]["data"]
        port = client["data"]

    with infamy.IsolatedMacVlan(host) as netns:
        netns.addip(SERVER, prefix_length=48, proto="ipv6")
        with infamy.dhcp.Server6Dhcpd(netns=netns,
                                      start="2001:db8::100",
                                      end="2001:db8::200",
                                      prefix="2001:db8:100::",
                                      prefix_len=64,
                                      dns="2001:db8::1",
                                      iface="iface",
                                      subnet="2001:db8::/48"):

            with test.step("Configure DHCPv6 client w/ prefix delegation"):
                config = {
                    "interfaces": {
                        "interface": [{
                            "name": f"{port}",
                            "ipv6": {
                                "enabled": True,
                                "infix-dhcpv6-client:dhcp": {
                                    "option": [
                                        {"id": "dns-server"},
                                        {"id": "ia-pd"}
                                    ]
                                }
                            }
                        }]
                    }
                }
                client.put_config_dicts({"ietf-interfaces": config})

            with test.step("Verify DHCPv6 client is running"):
                until(lambda: checkrun(tgtssh), attempts=20)

            with test.step("Verify lease is bound with a delegated /64 prefix"):
                pd = until(lambda: delegated_prefix(client))
                lease = infamy.dhcp.client_lease(client, port, "ipv6")
                assert lease["state"] == "bound", lease
                assert ipaddress.ip_network(pd).prefixlen == 64, pd

            with test.step("Verify unreachable route for the delegated prefix"):
                until(lambda: route.ipv6_route_exist(client, pd, proto="ietf-routing:static"),
                      attempts=30)

    test.succeed()
