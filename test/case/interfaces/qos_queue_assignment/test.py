#!/usr/bin/env python3
"""
QoS Queue Assignment

Every frame has a priority, and a port's traffic class table says
which queue each priority uses.  This test checks that frames end up
in the queue the table names, for the `ieee` preset, the `ieee-sr`
preset and a custom table.

Datagrams are sent at each priority, routed through the DUT to the
listener.  Which queue they took is read in one of two ways:

 - where the port counts the frames each queue sends, a hundred are sent
   at each priority and its counters per traffic class are read before
   and after with the get-statistics action.  The class the table names
   must grow by at least a hundred, and no other class by anywhere near
   it
 - a switch that counts per priority cannot show the queue that way.
   There a gate control list opens the gate of one traffic class at a
   time, twenty datagrams are sent at each priority, and only those of
   the priorities the table puts in that class may reach the listener.
   The listener is a static neighbour of the egress port for this, since
   the DUT's own ARP would otherwise wait behind a closed gate

Frames enter tagged, on a VLAN interface that takes the priority
straight from the PCP, so the table on the egress port is all that is
under test.  The rate is low, so no queue fills.  mDNS is switched off
on the DUT, since its announcements would add over a hundred frames at
priority 0.  What remains of the system's own traffic is a handful of
frames.
"""
import itertools
import json
import re
import infamy
import infamy.qos as qos
from infamy.util import until

PRIORITIES = range(8)
COUNT = 100     # per priority; the DUT's own chatter is a few frames
BURST = 20      # per priority under gates, where nothing else gets through


def gates(port, tc=None):
    """Gate control list that keeps only the gate of tc open, off without one"""
    table = {"gate-enabled": False}
    if tc is not None:
        table = qos.gate_table([(1 << tc, 1_000_000)], cycle=1_000_000)
    return {"ietf-interfaces": {"interfaces": {"interface": [
        {"name": port, "ieee802-dot1dc-sched-if:gate-parameter-table": table}]}}}


def open_gates(target, port):
    """Gate states the port runs now, None while a new list is pending or none runs"""
    data = target.get_data(f"/ietf-interfaces:interfaces/interface[name='{port}']")
    iface = next(iter(data["interfaces"]["interface"]), {})
    table = (iface.get("ieee802-dot1dc-sched-if:gate-parameter-table")
             or iface.get("gate-parameter-table") or {})
    entries = list(table.get("oper-control-list", {}).get("gate-control-entry", []))
    if table.get("config-pending") or len(entries) != 1:
        return None
    return entries[0]["gate-states-value"]


def arrived(packets, base):
    """Datagrams per priority in tcpdump output, by the port they were sent to"""
    ports = [int(port) for port in re.findall(r" > [0-9.]+\.(\d+): ", packets)]
    return [ports.count(base + prio) for prio in PRIORITIES]

with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        tgtssh = env.attach("target", "mgmt", "ssh")
        td0 = target["data1"]
        td1 = target["data2"]
        hd0 = env["host"]["data1"]
        hd1 = env["host"]["data2"]

        port = infamy.capability.Port(target, td1, tgtssh)
        num_tc = port.traffic_classes
        by_gates = not port.queue_counters
        if by_gates:
            if not target.has_model("ieee802-dot1dc-sched-if"):
                test.skip(f"{td1} counts per priority and the product has no gates")
            port.require_offload(test, "time-aware-shaper")
        elif not qos.class_stats(target, td1):
            test.skip(f"{td1} keeps no counters per traffic class")
        print(f"{td1}: {num_tc} traffic classes, queues read from "
              f"{'the gates' if by_gates else 'the counters'}")
        tables = {
            "ieee": ({"preset": "ieee"}, qos.TABLE_8_5[num_tc]),
            "ieee-sr": ({"preset": "ieee-sr"}, qos.TABLE_34_1[num_tc]),
        }
        # Table 8-5 with the two lowest classes swapped, custom on any class count
        custom = [1 if tc == 0 else 0 if tc == 1 else tc for tc in qos.TABLE_8_5[num_tc]]
        tables["custom"] = ({f"priority{p}": tc for p, tc in enumerate(custom)}, custom)

    with test.step("Configure a routed path, tagged ingress with priority from PCP, egress under test"):
        target.put_config_dicts({"infix-services": {"mdns": {"enabled": False}}})
        target.put_config_dicts({"ietf-interfaces": {
            "interfaces": {
                "interface": [
                    {"name": td0, "enabled": True},
                    {
                        "name": f"{td0}.10",
                        "type": "infix-if-type:vlan",
                        "vlan": {
                            "id": 10,
                            "lower-layer-if": td0,
                            "ingress-qos": {"priority": "from-pcp"},
                        },
                        "ipv4": {
                            "forwarding": True,
                            "address": [{"ip": "192.168.10.1", "prefix-length": 24}]
                        }
                    },
                    {
                        "name": td1,
                        "enabled": True,
                        "ipv4": {
                            "forwarding": True,
                            "address": [{"ip": "192.168.11.1", "prefix-length": 24}]
                        }
                    },
                ]
            }
        }})

    with infamy.IsolatedMacVlan(hd0) as ns0, \
         infamy.IsolatedMacVlan(hd1) as ns1:

        with test.step("Set up the talker on VLAN 10 and the listener, resolve neighbours"):
            ns0.runsh("""
            set -ex
            ip link set iface up
            ip link add dev vlan10 link iface up type vlan id 10
            ip addr add 192.168.10.2/24 dev vlan10
            """)
            ns0.addroute("default", "192.168.10.1")
            ns1.runsh("""
            set -ex
            ip link set iface up
            ip addr add 192.168.11.2/24 dev iface
            """)
            ns1.addroute("default", "192.168.11.1")
            ns0.must_reach("192.168.11.2")
            dut_mac = qos.neighbour_mac(ns0, "192.168.10.1")
            assert dut_mac, "DUT MAC not resolved"
            print(f"DUT {td0}.10 is {dut_mac}")

        if by_gates:
            # The DUT's own ARP has priority 0, and would wait behind a closed gate
            with test.step("Add the listener as a static neighbour of the egress port"):
                mac = json.loads(ns1.runsh("ip -j link show dev iface").stdout)[0]["address"]
                target.put_config_dicts({"ietf-interfaces": {"interfaces": {"interface": [{
                    "name": td1,
                    "ipv4": {"neighbor": [{"ip": "192.168.11.2", "link-layer-address": mac}]}
                }]}}})

        cleared = []
        # A closed gate keeps its datagrams, so each round sends to ports of its own
        bases = itertools.count(7000, 8)
        for name, (table, prio_map) in tables.items():
            with test.step(f"Apply the {name} traffic class table on the egress port"):
                # Preset and custom leaves are a choice, so clear the previous table
                target.put_config_dicts({"ietf-interfaces": {
                    "interfaces": {
                        "interface": [{
                            "name": td1,
                            "infix-interfaces:qos": {"egress": {"traffic-class-table": table}}
                        }]
                    }
                }}, delete=cleared)
                cleared = [qos.xpath(td1, "/egress/traffic-class-table")]
                until(lambda: qos.runs_table(port, num_tc, prio_map))
                ns0.must_reach("192.168.11.2")

            if by_gates:
                with test.step("Open the gate of one class at a time, verify only its priorities get through"):
                    for tc in sorted(set(prio_map)):
                        target.put_config_dicts(gates(td1, tc))
                        until(lambda: open_gates(target, td1) == 1 << tc)
                        qos.wait_offload(port, "time-aware-shaper")

                        base = next(bases)
                        pcap = ns1.pcap(f"udp and dst portrange {base}-{base + 7}")
                        with pcap:
                            for prio in PRIORITIES:
                                qos.mausezahn(ns0, "iface", "192.168.10.2", "192.168.11.2", dut_mac,
                                              count=BURST, vid=10, pcp=prio, dport=base + prio)
                        got = arrived(pcap.tcpdump(), base)
                        print(f"{name}: gate of class {tc} open, datagrams per priority: {got}")

                        for prio in PRIORITIES:
                            if prio_map[prio] == tc:
                                assert got[prio] == BURST, \
                                    f"class {tc}: {got[prio]} of {BURST} datagrams at priority {prio} arrived"
                            else:
                                assert got[prio] == 0, \
                                    f"class {tc}: {got[prio]} datagrams at priority {prio} got through a closed gate"

                with test.step("Turn the gates off"):
                    target.put_config_dicts(gates(td1))
                    until(lambda: qos.root_kind(tgtssh, td1) == "ets")
                continue

            with test.step(f"Send {COUNT} frames at each priority, verify the class each reached"):
                for prio in PRIORITIES:
                    before = qos.class_stats(target, td1)
                    qos.mausezahn(ns0, "iface", "192.168.10.2", "192.168.11.2", dut_mac,
                                  count=COUNT, vid=10, pcp=prio)

                    def landed():
                        delta = qos.stats_delta(before, qos.class_stats(target, td1))
                        return delta.get(prio_map[prio], {}).get("packets", 0) >= COUNT

                    until(landed, attempts=20)
                    delta = qos.stats_delta(before, qos.class_stats(target, td1))
                    got = {tc: d["packets"] for tc, d in delta.items() if d["packets"]}
                    print(f"{name}: priority {prio} -> class {prio_map[prio]}: {got}")

                    for tc, d in delta.items():
                        if tc == prio_map[prio]:
                            assert d["packets"] >= COUNT, \
                                f"priority {prio}: class {tc} got {d['packets']}, expected at least {COUNT}"
                        else:
                            assert d["packets"] < COUNT // 2, \
                                f"priority {prio}: class {tc} got {d['packets']} frames it should not have"

    test.succeed()
