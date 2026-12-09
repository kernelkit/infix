#!/usr/bin/env python3
r"""SNMP bridge and entity MIBs

Verify the MIBs served from the operational datastore.  On a VLAN
filtering bridge with a physical port and a veth, read the ports, the aging time, the VLAN membership
and the PVIDs from BRIDGE-MIB and Q-BRIDGE-MIB, and find the address of
the host in the forwarding database of VLAN 10.  The ports are numbered
as in the operational datastore.  Verify that ENTITY-MIB
names every hardware component, and that the agent refuses a SET.

....

,------------------------------------------,
|               vlan10 [10.0.0.10]         |
|                    br0 (VLAN 10)         |
|                   /     \                |
| target:mgmt   target:data   veth0a-veth0b |
'------------------------------------------'
        |                |
        |                |
,------------------------------------------,
|   host:mgmt   host:data                  |
|               [10.0.0.1]                 |
|                  (ns1)                   |
|                                          |
|                 [ HOST ]                 |
'------------------------------------------'

....

Queries use numeric OIDs, so the test does not depend on MIB text files
being installed in the container.

"""

import infamy
import infamy.iface as iface
import infamy.snmp as snmp

SYSOBJECTID = ".1.3.6.1.2.1.1.2.0"

# BRIDGE-MIB
BASE_NUM_PORTS = ".1.3.6.1.2.1.17.1.2.0"
BASE_PORT_IFINDEX = ".1.3.6.1.2.1.17.1.4.1.2"
TP_AGING_TIME = ".1.3.6.1.2.1.17.4.2.0"

# Q-BRIDGE-MIB
TP_FDB_PORT = ".1.3.6.1.2.1.17.7.1.2.2.1.2"
TP_FDB_STATUS = ".1.3.6.1.2.1.17.7.1.2.2.1.3"
VLAN_EGRESS_PORTS = ".1.3.6.1.2.1.17.7.1.4.2.1.4"
VLAN_UNTAGGED_PORTS = ".1.3.6.1.2.1.17.7.1.4.2.1.5"
PVID = ".1.3.6.1.2.1.17.7.1.4.5.1.1"

# ENTITY-MIB
PHYSICAL_NAME = ".1.3.6.1.2.1.47.1.1.1.1.7"

FDB_LEARNED = "3"

COMMUNITY = "infix-test"
TARGET_IP = "10.0.0.10"
VID = 10


def snmpget(netns, oid):
    return snmp.get(netns, TARGET_IP, COMMUNITY, oid)


def snmpwalk(netns, oid):
    return snmp.walk(netns, TARGET_IP, COMMUNITY, oid)


def portlist(val):
    """Port numbers set in a PortList, printed as hex octets."""
    ports = set()
    for i, octet in enumerate(val.split()):
        for bit in range(8):
            if int(octet, 16) & (0x80 >> bit):
                ports.add(i * 8 + bit + 1)

    return ports


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        tport1 = target["data"]
        tport2 = "veth0a"

        if not target.has_model("ietf-snmp"):
            test.skip()

    with test.step("Configure VLAN 10 bridge with target:data and a veth pair"):
        target.put_config_dicts({"ietf-interfaces": {
            "interfaces": {
                "interface": [
                    {
                        "name": "br0",
                        "type": "infix-if-type:bridge",
                        "enabled": True,
                        "infix-interfaces:bridge": {
                            "vlans": {
                                "vlan": [{
                                    "vid": VID,
                                    "untagged": [tport1, tport2],
                                    "tagged": ["br0"],
                                }]
                            }
                        }
                    }, {
                        "name": tport1,
                        "enabled": True,
                        "infix-interfaces:bridge-port": {
                            "bridge": "br0",
                            "pvid": VID,
                        }
                    }, {
                        "name": tport2,
                        "type": "infix-if-type:veth",
                        "enabled": True,
                        "infix-interfaces:veth": {
                            "peer": "veth0b",
                        },
                        "infix-interfaces:bridge-port": {
                            "bridge": "br0",
                            "pvid": VID,
                        }
                    }, {
                        "name": "veth0b",
                        "type": "infix-if-type:veth",
                        "enabled": True,
                        "infix-interfaces:veth": {
                            "peer": "veth0a",
                        },
                    }, {
                        "name": "vlan10",
                        "type": "infix-if-type:vlan",
                        "enabled": True,
                        "infix-interfaces:vlan": {
                            "id": VID,
                            "lower-layer-if": "br0",
                        },
                        "ipv4": {
                            "address": [{
                                "ip": TARGET_IP,
                                "prefix-length": 24
                            }]
                        }
                    }
                ]
            }
        }})

    with test.step("Enable SNMP agent with a read-only community"):
        target.put_config_dicts({
            "ietf-snmp": {
                "snmp": {
                    "engine": {"enabled": True},
                    "community": [{
                        "index": "monitor",
                        "text-name": COMMUNITY,
                        "security-name": "monitor"
                    }]
                }
            }
        })

    with infamy.IsolatedMacVlan(env["host"]["data"]) as ns1:
        ns1.addip("10.0.0.1")

        with test.step("Verify the host has the net-snmp client tools"):
            if ns1.runsh("command -v snmpget").returncode != 0:
                print("host: snmpget not found, the test container image "
                      "needs the net-snmp-tools package")
                test.fail()

        with test.step("Wait for the agent to answer"):
            if not snmp.retry(lambda: snmpget(ns1, SYSOBJECTID)):
                print("host: agent never answered")
                test.fail()

        with test.step("Verify dot1dBaseNumPorts is 2"):
            # The sub-agent attaches to the agent after it has started
            val = snmp.retry(lambda: snmpget(ns1, BASE_NUM_PORTS))
            print(f"host: dot1dBaseNumPorts.0 = {val}")
            if val != "2":
                test.fail()

        with test.step("Verify dot1dBasePortIfIndex has the if-index of both ports"):
            ifindex = {str(iface.get_param(target, port, "if-index")): port
                       for port in (tport1, tport2)}
            ports = {ifindex.get(val): int(num)
                     for num, val in snmpwalk(ns1, BASE_PORT_IFINDEX).items()}
            print(f"host: bridge ports {ports}")
            if set(ports) != {tport1, tport2}:
                test.fail()

        with test.step("Verify dot1dBasePort is the port-number of both ports"):
            for port in (tport1, tport2):
                oper = target.get_iface(port)
                bport = oper.get("bridge-port") or oper.get("infix-interfaces:bridge-port") or {}
                print(f"target: {port} port-number {bport.get('port-number')}")
                if bport.get("port-number") != ports[port]:
                    test.fail()

        with test.step("Verify dot1dTpAgingTime is 300"):
            val = snmpget(ns1, TP_AGING_TIME)
            print(f"host: dot1dTpAgingTime.0 = {val}")
            if val != "300":
                test.fail()

        with test.step("Verify dot1qPvid is 10 on both ports"):
            pvid = snmpwalk(ns1, PVID)
            print(f"host: dot1qPvid {pvid}")
            if pvid != {str(num): str(VID) for num in ports.values()}:
                test.fail()

        with test.step("Verify both ports are untagged members of VLAN 10"):
            for oid in (VLAN_EGRESS_PORTS, VLAN_UNTAGGED_PORTS):
                val = snmpget(ns1, f"{oid}.0.{VID}")
                print(f"host: {oid}.0.{VID} = {val}")
                if val is None or portlist(val) != set(ports.values()):
                    test.fail()

        with test.step("Verify host:data is learned on target:data in VLAN 10"):
            index = f"{VID}." + ".".join(str(int(x, 16)) for x in ns1.mac.split(":"))
            port = snmp.retry(lambda: snmpget(ns1, f"{TP_FDB_PORT}.{index}"))
            status = snmpget(ns1, f"{TP_FDB_STATUS}.{index}")
            print(f"host: dot1qTpFdbPort.{index} = {port}, status {status}")
            if port != str(ports[tport1]) or status != FDB_LEARNED:
                test.fail()

        with test.step("Verify entPhysicalName has every hardware component"):
            names = set(snmpwalk(ns1, PHYSICAL_NAME).values())
            oper = target.get_data("/ietf-hardware:hardware")
            comps = {comp["name"] for comp in oper["hardware"]["component"]}
            print(f"host: entPhysicalName {sorted(names)}")
            if not comps or names != comps:
                print(f"target: components {sorted(comps)}")
                test.fail()

        with test.step("Verify the agent refuses to set dot1dTpAgingTime"):
            taken = snmp.set_int(ns1, TARGET_IP, COMMUNITY, TP_AGING_TIME, 600)
            val = snmpget(ns1, TP_AGING_TIME)
            print(f"host: set taken: {taken}, dot1dTpAgingTime.0 = {val}")
            if taken or val != "300":
                test.fail()

    test.succeed()
