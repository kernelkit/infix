#!/usr/bin/env python3
r"""
Port Mirroring

Test that an interface's traffic can be copied to another interface
with a mirror in its configuration, in one direction or both, and that
the copy ends when the mirror is removed.  Also test mirroring to a
dummy interface, where the traffic can be captured on the device itself.

....
    ,--------------------------------------------,
    |                  target                    |
    |                                            |
    |            br0                             |
    |           /   \                            |
    |     data1      data2             data3     |
    '--------------------------------------------'
          |            |                 |
          |            |                 |
    ,--------------------------------------------,
    | host:data1    host:data2      host:data3   |
    | [10.0.0.1]    [10.0.0.2]      (analyzer)   |
    |                                            |
    |                 [ HOST ]                   |
    '--------------------------------------------'
....
"""
import subprocess

import infamy
import infamy.iface as iface
from infamy.util import until

REQUEST = "icmp[icmptype] == icmp-echo and src host 10.0.0.1"
REPLY   = "icmp[icmptype] == icmp-echoreply and dst host 10.0.0.1"


def xpath(port):
    return f"/ietf-interfaces:interfaces/interface[name='{port}']/infix-interfaces:mirror"


def mirror(port, destination, direction=None):
    cfg = {"destination": destination}
    if direction:
        cfg["direction"] = direction
    return {"ietf-interfaces": {"interfaces": {"interface": [
        {"name": port, "infix-interfaces:mirror": cfg}
    ]}}}


def must_fail(fn, *args):
    try:
        fn(*args)
    except Exception:
        return
    raise AssertionError(f"{args} unexpectedly succeeded")


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        tgtssh = env.attach("target", "mgmt", "ssh")
        _, hdata1 = env.ltop.xlate("host", "data1")
        _, hdata2 = env.ltop.xlate("host", "data2")
        _, hdata3 = env.ltop.xlate("host", "data3")
        data1 = target["data1"]
        data2 = target["data2"]
        data3 = target["data3"]

    with test.step("Configure a bridge with target:data1 and target:data2, and dummy0"):
        target.put_config_dicts({"ietf-interfaces": {
            "interfaces": {
                "interface": [
                    {
                        "name": "br0",
                        "type": "infix-if-type:bridge",
                        "enabled": True,
                    },
                    {
                        "name": data1,
                        "enabled": True,
                        "infix-interfaces:bridge-port": {"bridge": "br0"},
                    },
                    {
                        "name": data2,
                        "enabled": True,
                        "infix-interfaces:bridge-port": {"bridge": "br0"},
                    },
                    {
                        "name": data3,
                        "enabled": True,
                    },
                    {
                        "name": "dummy0",
                        "type": "infix-if-type:dummy",
                        "enabled": True,
                    },
                ]
            }
        }})

    with infamy.IsolatedMacVlan(hdata1) as ns1, \
         infamy.IsolatedMacVlan(hdata2) as ns2, \
         infamy.IsolatedMacVlan(hdata3) as ns3:
        ns1.addip("10.0.0.1")
        ns2.addip("10.0.0.2")

        with test.step("Verify ping 10.0.0.2 from host:data1"):
            ns1.must_reach("10.0.0.2")

        with test.step("Start a continuous ping to 10.0.0.2 from host:data1"):
            ping = ns1.popen("ping -i 0.2 10.0.0.2".split(),
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        try:
            with test.step("Verify no echo request is received on host:data3"):
                ns3.must_not_receive(REQUEST)

            with test.step("Verify target:data1 cannot be mirrored to itself"):
                must_fail(target.put_config_dicts, mirror(data1, data1))

            with test.step("Mirror target:data1 to target:data3"):
                target.put_config_dicts(mirror(data1, data3))

            with test.step("Verify target:data1 reports the mirror, direction both"):
                until(lambda: iface.get_mirror(target, data1) ==
                      {"destination": data3, "direction": "both"})

            with test.step("Verify echo requests are received on host:data3"):
                ns3.must_receive(REQUEST)

            with test.step("Verify echo replies are received on host:data3"):
                ns3.must_receive(REPLY)

            with test.step("Mirror target:data1 to target:data3, direction egress"):
                target.put_config_dicts(mirror(data1, data3, "egress"))

            with test.step("Verify target:data1 reports the mirror, direction egress"):
                until(lambda: iface.get_mirror(target, data1) ==
                      {"destination": data3, "direction": "egress"})

            with test.step("Verify echo replies are received on host:data3"):
                ns3.must_receive(REPLY)

            with test.step("Verify no echo request is received on host:data3"):
                ns3.must_not_receive(REQUEST)

            with test.step("Mirror target:data1 to target:data3, direction ingress"):
                target.put_config_dicts(mirror(data1, data3, "ingress"))

            with test.step("Verify target:data1 reports the mirror, direction ingress"):
                until(lambda: iface.get_mirror(target, data1) ==
                      {"destination": data3, "direction": "ingress"})

            with test.step("Verify echo requests are received on host:data3"):
                ns3.must_receive(REQUEST)

            with test.step("Verify no echo reply is received on host:data3"):
                ns3.must_not_receive(REPLY)

            with test.step("Remove the mirror of target:data1"):
                target.put_config_dicts({}, delete=[xpath(data1)])

            with test.step("Verify target:data1 reports no mirror"):
                until(lambda: not iface.get_mirror(target, data1))

            with test.step("Verify no echo reply is received on host:data3"):
                ns3.must_not_receive(REPLY)

            with test.step("Mirror target:data2 to target:dummy0"):
                target.put_config_dicts(mirror(data2, "dummy0"))

            with test.step("Verify an echo reply is captured on target:dummy0"):
                out = tgtssh.runsh(f"sudo timeout 10 tcpdump -n -c 1 -i dummy0 '{REPLY}'")
                assert "1 packet captured" in out.stdout, out.stdout

            with test.step("Remove the mirror of target:data2"):
                target.put_config_dicts({}, delete=[xpath(data2)])
        finally:
            ping.kill()
            ping.wait()

        with test.step("Verify ping 10.0.0.2 from host:data1"):
            ns1.must_reach("10.0.0.2")

    test.succeed()
