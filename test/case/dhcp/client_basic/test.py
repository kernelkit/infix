#!/usr/bin/env python3
"""DHCP Basic

This is a very basic DHCP test that requests an IPv4 lease
from a DHCP server and checks that the lease is set on the
interface, and that the state of the lease can be read.

"""

import infamy, infamy.dhcp
import infamy.iface as iface
from infamy.util import until

with infamy.Test() as test:
    ADDRESS = '10.0.0.42'

    with test.step("Initialize"):
        env = infamy.Env()
        client = env.attach("client", "mgmt")
        host = env["host"]["data"]

    with infamy.IsolatedMacVlan(host) as netns:
        netns.addip("10.0.0.1")
        with infamy.dhcp.Server(netns, ip=ADDRESS):
            port = client["data"]
            config = {
                "interfaces": {
                    "interface": [{
                        "name": f"{port}",
                        "ipv4": {
                            "infix-dhcp-client:dhcp": {}
                        }
                    }]
                }
            }

            with test.step("Configure DHCP client"):
                client.put_config_dicts({"ietf-interfaces": config})

            with test.step("Verify client lease for 10.0.0.42"):
                until(lambda: iface.address_exist(client, port, ADDRESS))

            with test.step("Verify lease is bound, from server 10.0.0.1 with lease time 864000 seconds"):
                def bound():
                    lease = infamy.dhcp.client_lease(client, port)
                    return lease and lease.get("state") == "bound" and lease
                lease = until(bound)
                assert lease["server"] == "10.0.0.1", lease
                assert int(lease["lease-time"]) == 864000, lease
                assert lease["acquired"] < lease["expires"], lease

            with test.step("Remove DHCP client"):
                client.put_config_dicts({}, delete=[
                    f"/ietf-interfaces:interfaces/interface[name='{port}']"
                    "/ietf-ip:ipv4/infix-dhcp-client:dhcp"
                ])

            with test.step("Verify lease is gone"):
                until(lambda: infamy.dhcp.client_lease(client, port) is None)

    test.succeed()
