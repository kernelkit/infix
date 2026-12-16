#!/usr/bin/env python3
r"""
Port Mirroring to a Capture Interface

Test that an interface's traffic can be mirrored to a dummy interface
and captured there on the device itself, in one direction or both, and
that the copy ends when the mirror is removed.  This needs a single
data port, the traffic is a ping to the device's own address.

Also test that a mirror keeps copying when its source or destination
interface is changed or recreated, when the QoS settings of its source
change, and after a reboot with the mirror in the startup configuration.
Its destination cannot be removed, and a user that is not an
administrator can read a mirror but not change it.

....
    ,--------------------------------,
    |            target              |
    |                      dummy1    |
    |             ,------ [10.0.1.1] |
    |   dummy0  <-+ mirror           |
    |  (capture)  `------  data      |
    |                     [10.0.0.2] |
    '--------------------------------'
                              |
                              |
    ,--------------------------------,
    |                     host:data  |
    |                     [10.0.0.1] |
    |           [ HOST ]             |
    '--------------------------------'
....
"""
import subprocess

import infamy
import infamy.iface as iface
from infamy.util import until, reboot_to_startup

REQUEST = "icmp[icmptype] == icmp-echo and src host 10.0.0.1"
REPLY   = "icmp[icmptype] == icmp-echoreply and dst host 10.0.0.1"
LOCAL   = "icmp[icmptype] == icmp-echo and dst host 10.0.1.2"
DUMMY0  = "/ietf-interfaces:interfaces/interface[name='dummy0']"
QOS     = "/ietf-interfaces:interfaces/interface[name='{}']/infix-interfaces:qos"
OPER    = "oper"
OPERPW  = "oper123"
OPERHASH = "$1$gwU5mRgP$1/ASdRwD5ycqdmWpTKHSa0"


def xpath(port):
    return f"/ietf-interfaces:interfaces/interface[name='{port}']/infix-interfaces:mirror"


def mirror(port, direction=None):
    cfg = {"destination": "dummy0"}
    if direction:
        cfg["direction"] = direction
    return interfaces({"name": port, "infix-interfaces:mirror": cfg})


def must_fail(fn, *args, **kwargs):
    try:
        fn(*args, **kwargs)
    except Exception:
        return
    raise AssertionError(f"{args} {kwargs} unexpectedly succeeded")


def interfaces(*ifcs):
    return {"ietf-interfaces": {"interfaces": {"interface": list(ifcs)}}}


def dummy(name, ip=None, mac=None, description=None):
    ifc = {
        "name": name,
        "type": "infix-if-type:dummy",
        "enabled": True,
    }
    if description:
        ifc["description"] = description
    if ip:
        ifc["ipv4"] = {"address": [{"ip": ip, "prefix-length": 24}]}
    if mac:
        ifc["infix-interfaces:custom-phys-address"] = {"static": mac}
    return ifc


def captured(ssh, expr):
    out = ssh.runsh("(sleep 1; ping -c 3 -W 1 10.0.1.2) >/dev/null 2>&1 & "
                    f"sudo timeout 5 tcpdump -n -c 1 -i dummy0 '{expr}'")
    return "1 packet captured" in out.stdout


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        tgtssh = env.attach("target", "mgmt", "ssh")
        _, hdata = env.ltop.xlate("host", "data")
        data = target["data"]

    with test.step("Configure 10.0.0.2/24 on target:data, 10.0.1.1/24 on dummy1, and dummy0"):
        target.put_config_dicts(interfaces(
            {
                "name": data,
                "enabled": True,
                "ipv4": {
                    "address": [{
                        "ip": "10.0.0.2",
                        "prefix-length": 24,
                    }]
                }
            },
            dummy("dummy0"),
            dummy("dummy1", ip="10.0.1.1")))

    with infamy.IsolatedMacVlan(hdata) as ns:
        ns.addip("10.0.0.1")

        with test.step("Verify ping 10.0.0.2 from host:data"):
            ns.must_reach("10.0.0.2")

        with test.step("Start a continuous ping to 10.0.0.2 from host:data"):
            ping = ns.popen("ping -i 0.2 10.0.0.2".split(),
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        try:
            with test.step("Verify no echo request is captured on target:dummy0"):
                assert not captured(tgtssh, REQUEST)

            with test.step("Mirror target:data to target:dummy0"):
                target.put_config_dicts(mirror(data))

            with test.step("Verify target:data reports the mirror, direction both"):
                until(lambda: iface.get_mirror(target, data) ==
                      {"destination": "dummy0", "direction": "both"})

            with test.step("Verify an echo request is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)

            with test.step("Verify an echo reply is captured on target:dummy0"):
                assert captured(tgtssh, REPLY)

            with test.step("Mirror target:data to target:dummy0, direction ingress"):
                target.put_config_dicts(mirror(data, "ingress"))

            with test.step("Verify target:data reports the mirror, direction ingress"):
                until(lambda: iface.get_mirror(target, data) ==
                      {"destination": "dummy0", "direction": "ingress"})

            with test.step("Verify an echo request is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)

            with test.step("Verify no echo reply is captured on target:dummy0"):
                assert not captured(tgtssh, REPLY)

            with test.step("Mirror target:data to target:dummy0, direction egress"):
                target.put_config_dicts(mirror(data, "egress"))

            with test.step("Verify target:data reports the mirror, direction egress"):
                until(lambda: iface.get_mirror(target, data) ==
                      {"destination": "dummy0", "direction": "egress"})

            with test.step("Verify an echo reply is captured on target:dummy0"):
                assert captured(tgtssh, REPLY)

            with test.step("Verify no echo request is captured on target:dummy0"):
                assert not captured(tgtssh, REQUEST)

            with test.step("Remove the mirror of target:data"):
                target.put_config_dicts({}, delete=[xpath(data)])

            with test.step("Verify target:data reports no mirror"):
                until(lambda: not iface.get_mirror(target, data))

            with test.step("Verify no echo request is captured on target:dummy0"):
                assert not captured(tgtssh, REQUEST)

            with test.step("Mirror target:data to target:dummy0"):
                target.put_config_dicts(mirror(data))

            with test.step("Mirror target:dummy1 to target:dummy0"):
                target.put_config_dicts(mirror("dummy1"))

            with test.step("Verify an echo request from 10.0.0.1 is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)

            with test.step("Verify an echo request to 10.0.1.2 is captured on target:dummy0"):
                assert captured(tgtssh, LOCAL)

            with test.step("Set physical address 02:00:00:00:00:01 on target:dummy1"):
                target.put_config_dicts(interfaces(
                    dummy("dummy1", ip="10.0.1.1", mac="02:00:00:00:00:01")))

            with test.step("Verify target:dummy1 reports the mirror, direction both"):
                until(lambda: iface.get_mirror(target, "dummy1") ==
                      {"destination": "dummy0", "direction": "both"})

            with test.step("Verify an echo request to 10.0.1.2 is captured on target:dummy0"):
                assert captured(tgtssh, LOCAL)

            with test.step("Set physical address 02:00:00:00:00:02 on target:dummy0"):
                target.put_config_dicts(interfaces(
                    dummy("dummy0", mac="02:00:00:00:00:02")))

            with test.step("Verify target:data reports the mirror, direction both"):
                until(lambda: iface.get_mirror(target, data) ==
                      {"destination": "dummy0", "direction": "both"})

            with test.step("Verify target:dummy1 reports the mirror, direction both"):
                until(lambda: iface.get_mirror(target, "dummy1") ==
                      {"destination": "dummy0", "direction": "both"})

            with test.step("Verify an echo request from 10.0.0.1 is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)

            with test.step("Verify an echo request to 10.0.1.2 is captured on target:dummy0"):
                assert captured(tgtssh, LOCAL)

            with test.step("Set description capture on target:dummy0"):
                target.put_config_dicts(interfaces(dummy("dummy0", description="capture")))

            with test.step("Verify an echo request from 10.0.0.1 is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)

            with test.step("Configure trust dscp-pcp and default priority 2 on target:data"):
                target.put_config_dicts(interfaces({
                    "name": data,
                    "infix-interfaces:qos": {
                        "ingress": {
                            "trust": "dscp-pcp",
                            "default-priority": 2,
                            "pcp-map": {"preset": "ieee"},
                            "dscp-map": {"preset": "ietf"},
                        }
                    }
                }))

            with test.step("Verify target:data reports the mirror, direction both"):
                until(lambda: iface.get_mirror(target, data) ==
                      {"destination": "dummy0", "direction": "both"})

            with test.step("Verify an echo request from 10.0.0.1 is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)

            with test.step("Remove the QoS settings of target:data"):
                target.put_config_dicts({}, delete=[QOS.format(data)])

            with test.step("Verify an echo request from 10.0.0.1 is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)

            with test.step("Verify target:dummy0 cannot be removed"):
                must_fail(target.put_config_dicts, {}, delete=[DUMMY0])

            with test.step("Add user oper to the operator group"):
                target.put_config_dicts({
                    "ietf-system": {"system": {"authentication": {"user": [{
                        "name": OPER,
                        "password": OPERHASH,
                        "shell": "infix-system:bash",
                    }]}}},
                    "ietf-netconf-acm": {"nacm": {"groups": {"group": [{
                        "name": "operator",
                        "user-name": [OPER],
                    }]}}},
                })
                oper = env.attach("target", "mgmt", username=OPER, password=OPERPW,
                                  test_reset=False)

            with test.step("Verify user oper can set a description on target:data"):
                oper.patch_config("ietf-interfaces", {"interfaces": {"interface": [
                    {"name": data, "description": "set by oper"}
                ]}})

            with test.step("Verify user oper can read the mirror of target:data"):
                cfg = oper.get_config_dict("/ietf-interfaces:interfaces")
                ifc = [i for i in cfg["interfaces"]["interface"] if i["name"] == data][0]
                mir = ifc.get("mirror") or ifc.get("infix-interfaces:mirror")
                assert mir and mir["destination"] == "dummy0", ifc

            with test.step("Verify user oper cannot change the mirror of target:data"):
                must_fail(oper.patch_config, "ietf-interfaces", {"interfaces": {"interface": [
                    {"name": data, "infix-interfaces:mirror": {"direction": "ingress"}}
                ]}})

            with test.step("Verify target:data reports the mirror, direction both"):
                assert iface.get_mirror(target, data) == \
                    {"destination": "dummy0", "direction": "both"}

            with test.step("Save the configuration and reboot target"):
                target = reboot_to_startup(target, env)
                tgtssh = env.attach("target", "mgmt", "ssh")

            with test.step("Verify target:data reports the mirror, direction both"):
                until(lambda: iface.get_mirror(target, data) ==
                      {"destination": "dummy0", "direction": "both"})

            with test.step("Verify an echo request from 10.0.0.1 is captured on target:dummy0"):
                assert captured(tgtssh, REQUEST)
        finally:
            ping.kill()
            ping.wait()

        with test.step("Verify ping 10.0.0.2 from host:data"):
            ns.must_reach("10.0.0.2")

    test.succeed()
