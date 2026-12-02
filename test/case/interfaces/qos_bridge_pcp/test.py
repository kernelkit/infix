#!/usr/bin/env python3
"""
QoS Bridge PCP Preservation

A frame should cross a bridge with its priority unchanged, whatever the
traffic class table does to its queue.  Bridge two ports, send frames
straight through, and read the PCP they leave with at the egress port:

 - default settings, the `ieee` table: a tagged frame leaves with the PCP
   it came in with, all eight values, so PCP 0 and 1 are not swapped
 - the `ieee-sr` table: the same
 - an untagged frame, tagged on the way out: it leaves with the default
   priority of the ingress port as PCP, not with its traffic class
 - a table where two priorities share a traffic class: a tagged frame
   keeps its PCP, since the class does not tell the priorities apart
 - a custom `pcp-map`, PCP 3 to priority 6, PCP 0 to priority 4, PCP 7
   unmapped to the default priority 2: a switch fabric writes the
   priority as PCP, a frame the kernel forwards keeps its PCP

On a device with several switch chips the two ports may sit on different
chips, and the frame must come out the same.  The test prints which case
it ran.  The PCP of an untagged frame is checked only on a switch fabric,
since the kernel does not write the priority to a tag it adds.
"""
import re
import infamy
import infamy.qos as qos
from infamy.util import until

PCPS = range(8)


def parse(packets):
    """Return {icmp id: (vid, pcp)} from tcpdump -e -v output"""
    seen = {}
    for m in re.finditer(r"vlan (\d+), p (\d+), .*?ICMP echo request, id (\d+)", packets, re.S):
        seen[int(m.group(3))] = (int(m.group(1)), int(m.group(2)))
    return seen


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        tgtssh = env.attach("target", "mgmt", "ssh")
        td0 = target["data1"]
        td1 = target["data2"]
        hd0 = env["host"]["data1"]
        hd1 = env["host"]["data2"]

        ingress = infamy.capability.Port(target, td0, tgtssh)
        num_tc = ingress.traffic_classes
        dcb = bool(ingress.trust_orders)
        if ingress.switched and not dcb:
            test.skip(f"{td0} forwards in hardware and its driver has no DCB tables")

        if ingress.switched:
            chips = [tgtssh.runsh(f"readlink -f /sys/class/net/{port}/device").stdout.strip()
                     for port in (td0, td1)]
            where = "one switch chip" if chips[0] == chips[1] else "different switch chips"
            print(f"{td0} and {td1} are on {where}")
        else:
            print(f"{td0} is not a switch port, the kernel forwards")

    def qos_config(ingress_qos, table, clear=False):
        """Ingress settings on the first port, one traffic class table on both"""
        delete = [qos.xpath(port, "/egress/traffic-class-table") for port in (td0, td1)]
        target.put_config_dicts({"ietf-interfaces": {
            "interfaces": {
                "interface": [
                    {"name": td0, "infix-interfaces:qos": {
                        "ingress": ingress_qos, "egress": {"traffic-class-table": table}}},
                    {"name": td1, "infix-interfaces:qos": {
                        "egress": {"traffic-class-table": table}}},
                ]
            }
        }}, delete=delete if clear else [])

    with test.step("Configure a VLAN bridge, VLAN 10 tagged and VLAN 20 untagged on ingress"):
        target.put_config_dicts({"ietf-interfaces": {
            "interfaces": {
                "interface": [
                    {
                        "name": "br0",
                        "type": "infix-if-type:bridge",
                        "enabled": True,
                        "bridge": {
                            "vlans": {
                                "vlan": [
                                    {"vid": 10, "tagged": [td0, td1]},
                                    {"vid": 20, "untagged": [td0], "tagged": [td1]},
                                ]
                            }
                        }
                    },
                    {
                        "name": td0,
                        "enabled": True,
                        "infix-interfaces:bridge-port": {"pvid": 20, "bridge": "br0"},
                    },
                    {
                        "name": td1,
                        "enabled": True,
                        "infix-interfaces:bridge-port": {"bridge": "br0"},
                    },
                ]
            }
        }})

    with infamy.IsolatedMacVlan(hd0) as ns0, \
         infamy.IsolatedMacVlan(hd1) as ns1:

        with test.step("Set up host namespaces, VLAN 10 tagged on both, VLAN 20 untagged on the sender"):
            ns0.runsh("""
            set -ex
            ip link set iface up
            ip addr add 192.168.20.1/24 dev iface
            ip link add dev vlan10 link iface up type vlan id 10
            ip addr add 192.168.10.1/24 dev vlan10
            """)
            ns1.runsh("""
            set -ex
            ip link set iface up
            ip link add dev vlan10 link iface up type vlan id 10
            ip addr add 192.168.10.2/24 dev vlan10
            ip link add dev vlan20 link iface up type vlan id 20
            ip addr add 192.168.20.2/24 dev vlan20
            """)
            ns0.must_reach("192.168.20.2")
            ns0.must_reach("192.168.10.2")

        if dcb:
            with test.step("Verify classification is offloaded"):
                until(lambda: ingress.offloads("classification"))

        def fabric():
            """Whether the egress port writes the PCP from the priority right now"""
            return "prio-pcp" in tgtssh.runsh(f"dcb rewr show dev {td1} 2>/dev/null").stdout

        def send(pcps):
            """One tagged echo request per PCP and one untagged, captured at the egress port

            The ICMP id of a tagged request is its PCP, 8 for the untagged one.
            """
            pcap = ns1.pcap("icmp[icmptype] == icmp-echo")
            with pcap:
                for pcp in pcps:
                    qmap = " ".join(f"{prio}:{pcp}" for prio in range(8))
                    ns0.runsh(f"ip link set dev vlan10 type vlan egress-qos-map {qmap}")
                    ns0.runsh(f"ping -c1 -w2 -e {pcp} 192.168.10.2")
                ns0.runsh(f"ping -c1 -w2 -e 8 192.168.20.2")
            packets = pcap.tcpdump("-e -v")
            print(packets)
            return parse(packets)

        def tagged(seen, pcp, want, what):
            assert pcp in seen, f"{what}: no echo request with PCP {pcp} captured"
            assert seen[pcp] == (10, want), \
                f"{what}: PCP {pcp} left as (vid, pcp) {seen[pcp]}, expected {(10, want)}"

        def untagged(seen, want, what):
            assert 8 in seen, f"{what}: no untagged echo request captured"
            if not fabric():
                print(f"{what}: untagged frame left as {seen[8]}, not checked in software")
                return
            assert seen[8] == (20, want), \
                f"{what}: untagged frame left as (vid, pcp) {seen[8]}, expected {(20, want)}"

        with test.step("Send tagged frames with PCP 0 to 7 and default settings, verify the PCP is unchanged"):
            seen = send(PCPS)
            for pcp in PCPS:
                tagged(seen, pcp, pcp, "ieee")

        with test.step("Verify an untagged frame leaves with PCP 0, the default priority"):
            untagged(seen, 0, "ieee")

        with test.step("Set default priority 1 on ingress"):
            qos_config({"default-priority": 1}, {"preset": "ieee"})
            ns0.must_reach("192.168.20.2")

        with test.step("Verify an untagged frame leaves with PCP 1 and tagged frames are unchanged"):
            seen = send(PCPS)
            for pcp in PCPS:
                tagged(seen, pcp, pcp, "ieee, default priority 1")
            untagged(seen, 1, "ieee, default priority 1")

        with test.step("Set the ieee-sr table and default priority 3"):
            qos_config({"default-priority": 3}, {"preset": "ieee-sr"})
            ns0.must_reach("192.168.20.2")

        with test.step("Verify tagged frames are unchanged and an untagged frame leaves with PCP 3"):
            seen = send(PCPS)
            for pcp in PCPS:
                tagged(seen, pcp, pcp, "ieee-sr")
            untagged(seen, 3, "ieee-sr, default priority 3")

        with test.step("Set a table where two priorities share each traffic class"):
            shared = {f"priority{prio}": min(prio // 2, num_tc - 1) for prio in PCPS}
            qos_config({"default-priority": 3}, shared, clear=True)
            ns0.must_reach("192.168.10.2")

        with test.step("Verify tagged frames keep their PCP"):
            seen = send(PCPS)
            for pcp in PCPS:
                tagged(seen, pcp, pcp, "shared classes")

        with test.step("Set the ieee table, default priority 2 and a custom pcp-map"):
            custom = {
                "default-priority": 2,
                "pcp-map": {
                    "entry": [
                        {"pcp": 3, "dei": "false", "priority": 6},
                        {"pcp": 3, "dei": "true", "priority": 6},
                        {"pcp": 0, "dei": "false", "priority": 4},
                        {"pcp": 0, "dei": "true", "priority": 4},
                    ]
                },
            }
            qos_config(custom, {"preset": "ieee"}, clear=True)
            ns0.must_reach("192.168.10.2")

        with test.step("Verify a fabric writes the mapped priority as PCP and the kernel leaves the PCP"):
            rewrites = fabric()
            print(f"{td1} writes the PCP from the priority: {rewrites}")
            seen = send((3, 0, 7))
            tagged(seen, 3, 6 if rewrites else 3, "custom pcp-map")
            tagged(seen, 0, 4 if rewrites else 0, "custom pcp-map")
            tagged(seen, 7, 2 if rewrites else 7, "custom pcp-map, unmapped PCP")
            untagged(seen, 2, "custom pcp-map")

    test.succeed()
