#!/usr/bin/env python3
"""
Interface Forced Speed Duplex (Copper)

Verify that a copper link between two devices comes up at a fixed
speed and duplex with auto-negotiation disabled on both ends, the
escape hatch for link partners that don't speak auto-negotiation.

Disabling auto-negotiation also disables Auto-MDIX, so the two ends
must use opposite MDI/MDI-X pinouts.  The pinouts are swapped between
the two forced modes, so both values are set on both devices.

Each device bridges its link port to a host port, the forced link is
verified with a ping between the two host ports.
"""

import infamy
import infamy.iface as iface
from infamy.util import parallel, until

MODES = {
    "100full": ("ieee802-ethernet-phy-type:pmd-type-100BASE-TX", "full", 100),
    "10full":  ("ieee802-ethernet-phy-type:pmd-type-10BASE-T",   "full", 10),
}


def bridge(dut, data, link):
    dut.put_config_dicts({
        "ietf-interfaces": {
            "interfaces": {
                "interface": [{
                    "name": "br0",
                    "type": "infix-if-type:bridge",
                    "enabled": True,
                }, {
                    "name": data,
                    "enabled": True,
                    "infix-interfaces:bridge-port": {"bridge": "br0"},
                }, {
                    "name": link,
                    "enabled": True,
                    "infix-interfaces:bridge-port": {"bridge": "br0"},
                }]
            }
        }
    })


def force(dut, link, mode, mdi_x, delete=()):
    pmd, duplex, _ = MODES[mode]
    dut.put_config_dicts({
        "ietf-interfaces": {
            "interfaces": {
                "interface": [{
                    "name": link,
                    "ethernet": {
                        "auto-negotiation": {
                            "enable": False,
                            "infix-ethernet-interface:advertised-pmd-types": [pmd],
                        },
                        "duplex": duplex,
                        "infix-ethernet-interface:mdi-x": mdi_x,
                    },
                }]
            }
        }
    }, delete=delete)


def ethernet_xpath(link):
    return iface.get_xpath(link, "ieee802-ethernet-interface:ethernet")


def operates_at(dut, link, mode):
    _, duplex, mbps = MODES[mode]
    data = dut.get_data(iface.get_xpath(link))["interfaces"]["interface"][link]
    speed = data.get("speed")
    if not speed or int(speed) // 1_000_000 != mbps:
        return False
    return data.get("ethernet", {}).get("duplex", "").lower() == duplex


def reaches(ns, addr):
    try:
        ns.ping(addr, timeout=3)
    except Exception:
        return False
    return True


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUTs"):
        env = infamy.Env()
        dut1, dut2 = parallel(lambda: env.attach("dut1", "mgmt"),
                              lambda: env.attach("dut2", "mgmt"))
        link1 = dut1["link"]
        link2 = dut2["link"]

    with test.step("Bridge the data and link ports on both DUTs"):
        parallel(lambda: bridge(dut1, dut1["data"], link1),
                 lambda: bridge(dut2, dut2["data"], link2))

    with infamy.IsolatedMacVlan(env["host"]["data1"]) as ns1, \
         infamy.IsolatedMacVlan(env["host"]["data2"]) as ns2:
        ns1.addip("10.0.0.1")
        ns2.addip("10.0.0.2")

        with test.step("Force the link to 100/full, dut1 MDI and dut2 MDI-X"):
            parallel(lambda: force(dut1, link1, "100full", False),
                     lambda: force(dut2, link2, "100full", True))

        with test.step("Verify dut1:link operates at 100 Mbps, full duplex"):
            until(lambda: operates_at(dut1, link1, "100full"), attempts=30)

        with test.step("Verify dut2:link operates at 100 Mbps, full duplex"):
            until(lambda: operates_at(dut2, link2, "100full"), attempts=30)

        with test.step("Verify host:data1 reaches 10.0.0.2 over the 100/full link"):
            until(lambda: reaches(ns1, "10.0.0.2"), attempts=30)

        with test.step("Force the link to 10/full, dut1 MDI-X and dut2 MDI"):
            parallel(lambda: force(dut1, link1, "10full", True,
                                   delete=[ethernet_xpath(link1)]),
                     lambda: force(dut2, link2, "10full", False,
                                   delete=[ethernet_xpath(link2)]))

        with test.step("Verify dut1:link operates at 10 Mbps, full duplex"):
            until(lambda: operates_at(dut1, link1, "10full"), attempts=30)

        with test.step("Verify dut2:link operates at 10 Mbps, full duplex"):
            until(lambda: operates_at(dut2, link2, "10full"), attempts=30)

        with test.step("Verify host:data1 reaches 10.0.0.2 over the 10/full link"):
            until(lambda: reaches(ns1, "10.0.0.2"), attempts=30)

    test.succeed()
