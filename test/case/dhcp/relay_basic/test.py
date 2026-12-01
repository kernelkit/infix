#!/usr/bin/env python3
"""DHCP Relay Basic

Verify that the relay agent relays requests from a bridge port to a
DHCP server on another subnet, and adds option 82 to them.  The port
has a configured circuit-id, and the relay agent a remote-id.  The
server has a static host that matches both, and a pool of one other
address, which the client gets if option 82 is missing or wrong.

The bridge has a second port, to the host.  A relayed request must not
be seen there, the relay agent takes it.  With relaying disabled on the
client port the request is bridged as usual, and is seen there.

The operational state of the relay agent shows the client on its port,
with the address it got.

"""
import infamy
import infamy.iface as iface
from infamy.util import parallel, until


def relay_client(dut, port):
    """The client last relayed for on a bridge port, from the operational state"""
    data = dut.get_data("/infix-dhcp-relay:dhcp-relay") or {}
    for ifc in data.get("dhcp-relay", {}).get("interface", []):
        for entry in ifc.get("port", []):
            if entry.get("name") == port:
                return entry.get("client", {})
    return {}


with infamy.Test() as test:
    POOL    = '192.168.1.100'
    ADDRESS = '192.168.1.42'
    CIRCUIT = 'camera-18'
    REMOTE  = 'switch-17'
    NEWMAC  = '02:00:00:00:00:99'
    REQUEST = 'udp dst port 67'

    with test.step("Set up topology and attach to client, relay and server DUTs"):
        env = infamy.Env()
        client, relay, server = parallel(lambda: env.attach("client", "mgmt"),
                                         lambda: env.attach("relay", "mgmt"),
                                         lambda: env.attach("server", "mgmt"))
        _, hport = env.ltop.xlate("host", "data")

    with test.step("Configure DHCP server with static host for circuit-id camera-18"):
        server.put_config_dicts({
            "ietf-interfaces": {
                "interfaces": {
                    "interface": [{
                        "name": server["link"],
                        "ipv4": {
                            "address": [{
                                "ip": "192.168.2.2",
                                "prefix-length": 24
                            }]
                        }
                    }]
                }
            },
            "ietf-routing": {
                "routing": {
                    "control-plane-protocols": {
                        "control-plane-protocol": [{
                            "type": "infix-routing:static",
                            "name": "default",
                            "static-routes": {
                                "ipv4": {
                                    "route": [{
                                        "destination-prefix": "192.168.1.0/24",
                                        "next-hop": {
                                            "next-hop-address": "192.168.2.1"
                                        }
                                    }]
                                }
                            }
                        }]
                    }
                }
            },
            "infix-dhcp-server": {
                "dhcp-server": {
                    "subnet": [{
                        "subnet": "192.168.1.0/24",
                        "pool": {
                            "start-address": POOL,
                            "end-address":   POOL
                        },
                        "host": [{
                            "address": ADDRESS,
                            "match": {
                                "option82": {
                                    "circuit-id": {"str": CIRCUIT},
                                    "remote-id":  {"str": REMOTE}
                                }
                            }
                        }]
                    }]
                }
            }})

    with test.step("Configure bridge and DHCP relay with circuit-id camera-18"):
        relay.put_config_dicts({
            "ietf-interfaces": {
                "interfaces": {
                    "interface": [{
                        "name": "br0",
                        "type": "infix-if-type:bridge",
                        "ipv4": {
                            "address": [{
                                "ip": "192.168.1.1",
                                "prefix-length": 24
                            }]
                        }
                    }, {
                        "name": relay["link1"],
                        "infix-interfaces:bridge-port": {
                            "bridge": "br0"
                        }
                    }, {
                        "name": relay["link3"],
                        "infix-interfaces:bridge-port": {
                            "bridge": "br0"
                        }
                    }, {
                        "name": relay["link2"],
                        "ipv4": {
                            "address": [{
                                "ip": "192.168.2.1",
                                "prefix-length": 24
                            }]
                        }
                    }]
                }
            },
            "infix-dhcp-relay": {
                "dhcp-relay": {
                    "server": [{"address": "192.168.2.2"}],
                    "option82": {
                        "remote-id": {"str": REMOTE}
                    },
                    "interface": [{
                        "name": "br0",
                        "port": [{
                            "name": relay["link1"],
                            "circuit-id": {"str": CIRCUIT}
                        }]
                    }]
                }
            }})

    with infamy.IsolatedMacVlan(hport) as ns:
        with infamy.Sniffer(ns, REQUEST) as sniffer:
            with test.step("Enable DHCP client on client"):
                client.put_config_dicts({
                    "ietf-interfaces": {
                        "interfaces": {
                            "interface": [{
                                "name": client["link"],
                                "ipv4": {
                                    "infix-dhcp-client:dhcp": {}
                                }
                            }]
                        }
                    }})

            with test.step("Verify client gets the address for camera-18, 192.168.1.42"):
                until(lambda: iface.address_exist(client, client["link"], ADDRESS))

        with test.step("Verify no DHCP request is seen on host:data"):
            seen = sniffer.packets().strip()
            assert not seen, seen

        with test.step("Verify relay state has 192.168.1.42 as address of the client on port link1"):
            until(lambda: relay_client(relay, relay["link1"]).get("address") == ADDRESS)

        with test.step("Disable relay on port link1 of relay"):
            relay.put_config_dicts({
                "infix-dhcp-relay": {
                    "dhcp-relay": {
                        "interface": [{
                            "name": "br0",
                            "port": [{
                                "name": relay["link1"],
                                "enabled": False
                            }]
                        }]
                    }
                }})

        with infamy.Sniffer(ns, f"{REQUEST} and ether src {NEWMAC}") as sniffer:
            with test.step("Change MAC address of client to 02:00:00:00:00:99"):
                client.put_config_dicts({
                    "ietf-interfaces": {
                        "interfaces": {
                            "interface": [{
                                "name": client["link"],
                                "infix-interfaces:custom-phys-address": {
                                    "static": NEWMAC
                                }
                            }]
                        }
                    }})

            with test.step("Verify DHCP request from 02:00:00:00:00:99 is seen on host:data"):
                until(lambda: sniffer.packets().strip(), attempts=30)

    test.succeed()
