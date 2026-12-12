#!/usr/bin/env python3
"""
Interface IPv6 autoconf for bridges

Verify IPv6 autoconf on a bridge is properly set up for global prefix.
See issue #473 for details.
"""
import ipaddress
import infamy
import infamy.iface as iface
from infamy.util import until
from scapy.config import conf
from scapy.layers.inet6 import IPv6, ICMPv6ND_RA, ICMPv6NDOptPrefixInfo
from scapy.layers.l2 import Ether
from scapy.sendrecv import sendp

PREFIX = ipaddress.ip_network("2001:db8::/64")


def send_ra():
    conf.ifaces.reload()
    conf.route6.resync()
    sendp(Ether(dst="33:33:00:00:00:01") / IPv6(dst="ff02::1") / ICMPv6ND_RA() /
          ICMPv6NDOptPrefixInfo(prefix=str(PREFIX.network_address), prefixlen=64),
          iface="iface", verbose=False)


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")

    with test.step("Setting up bridge with IPv6 SLAAC for global prefix on target:data"):
        tport = target["data"]

        target.put_config_dicts({"ietf-interfaces": {
            "interfaces": {
                "interface": [
                    {
                        "name": "br0",
                        "type": "infix-if-type:bridge",
                        "enabled": True,
                        "ipv6": {
                            "enabled": True,
                            "autoconf": {
                                    "create-global-addresses": True
                            }
                        }
                    },
                    {
                        "name": tport,
                        "enabled": True,
                        "infix-interfaces:bridge-port": {
                            "bridge": "br0"
                        }
                    },
                ]
            }
        }})

    with infamy.IsolatedMacVlan(env["host"]["data"]) as ns:
        with test.step("Send router advertisement for 2001:db8::/64 from host:data"):
            ns.call(send_ra)

        with test.step("Verify br0 has an autoconfigured address in 2001:db8::/64"):
            def autoconfigured():
                ns.call(send_ra)
                addrs = iface.get_ipv6_address(target, "br0") or []
                return any(addr["origin"] == "link-layer" and
                           ipaddress.ip_address(addr["ip"]) in PREFIX
                           for addr in addrs)
            until(autoconfigured)

    test.succeed()
