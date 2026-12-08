#!/usr/bin/env python3
"""
QoS Defaults Out of the Box

An interface without any qos configuration is fully specified by the
model's defaults, and every physical port runs them from boot:

 - trust PCP, the tag of VLAN-tagged frames, with default priority 0
   for everything else
 - one traffic class per transmit queue, eight on a single-queue port,
   mapped per IEEE 802.1Q-2022 Table 8-5 with strict priority throughout

Verify that the running configuration carries no qos container, that the
class count follows the queue count rule, that the root qdisc carries the
Table 8-5 map for it, and that classification is in place: in the DCB
tables on a port whose driver has them, as tc flower rules otherwise.
A switch that picks the queue where a frame comes in takes the map in
its DCB table instead, and its root qdisc has one class per priority.
"""
import json
import infamy
import infamy.qos as qos
from infamy.util import until

def running_qos(target, port):
    running = target.get_config_dict("/ietf-interfaces:interfaces")
    for iface in running["interfaces"]["interface"]:
        if iface["name"] == port:
            return iface.get("qos") or iface.get("infix-interfaces:qos")
    return None


def tx_queues(ssh, port):
    out = ssh.runsh(f"ls /sys/class/net/{port}/queues").stdout
    return len([q for q in out.split() if q.startswith("tx-")])


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        tgtssh = env.attach("target", "mgmt", "ssh")
        port = target["data"]

    with test.step("Verify the running configuration has no qos container"):
        assert running_qos(target, port) is None, f"{port} has qos configuration"

    with test.step("Verify the class count is the queue count, or eight for one queue"):
        cap = infamy.capability.Port(target, port, tgtssh)
        caps = cap.caps
        queues = tx_queues(tgtssh, port)
        expected = min(queues, 8) if queues > 1 else 8
        print(f"{port}: {queues} tx queues")
        assert caps.get("max-traffic-classes", 8) == expected, caps
        num_tc = expected

    with test.step("Verify the port runs the Table 8-5 map, all strict"):
        until(lambda: qos.runs_table(cap, num_tc, qos.TABLE_8_5[num_tc], strict=num_tc))

    with test.step("Verify classification trusts PCP by default"):
        if caps.get("supported-trust-order"):
            out = tgtssh.runsh(f"dcb apptrust show dev {port}").stdout
            assert out.replace(":", "").split() == ["order", "pcp"], out
        else:
            out = tgtssh.runsh(f"tc -j filter show dev {port} ingress").stdout
            keys = [f["options"].get("keys", {}) for f in json.loads(out or "[]") if f.get("options")]
            assert sum(1 for k in keys if "vlan_prio" in k) == 8, keys
            assert not any("ip_tos" in k for k in keys), keys

    test.succeed()
