#!/usr/bin/env python3
"""Connectivity-lost alarm

Two connectivity checks ping addresses on the host: *gateway* only the
default gateway, *lan* the default gateway and a server.  When the
gateway stops answering, only *gateway* must raise a connectivity-lost
alarm, since *lan* still gets replies from the server.  When the server
stops answering too, *lan* must raise its alarm.  An alarm must clear
when a target answers again, and when its check is removed.

A third check, *web*, connects to a TCP port of the server.  It must
raise its alarm when the port is closed, while the server still answers
ping.

A static route follows *lan*.  It must be withdrawn while the alarm on
*lan* is raised, and installed again when it is cleared.  An alarm that
is purged while raised must come back, and the route stay withdrawn.

"""
import time
import infamy
import infamy.file_server as srv
import infamy.route as route
from infamy.util import until

ALARMS = "/ietf-alarms:alarms"
CHECK = "/ietf-system:system/infix-system:connectivity-check"

TARGET = "192.168.2.2"
GATEWAY = "192.168.2.1"
SERVER = "192.168.2.10"
PORT = 8080
ROUTE = "198.51.100.0/24"
STATIC = "/ietf-routing:routing/control-plane-protocols/control-plane-protocol" \
    "[type='infix-routing:static'][name='default']/static-routes/ietf-ipv4-unicast-routing:ipv4"


def find(target, check):
    data = target.get_data(f"{ALARMS}/alarm-list")
    for alarm in data["alarms"]["alarm-list"].get("alarm", []):
        if alarm["alarm-type-id"] == "infix-alarms:connectivity-lost" \
           and alarm["resource"] == f"{CHECK}[name='{check}']":
            return alarm
    return None


def is_cleared(alarm):
    return str(alarm["is-cleared"]).lower() == "true"


def raised(target, check):
    alarm = find(target, check)
    return alarm and not is_cleared(alarm)


def cleared(target, check):
    alarm = find(target, check)
    return alarm and is_cleared(alarm)


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        hdata = env["host"]["data"]
        tdata = target["data"]

    with infamy.IsolatedMacVlan(hdata) as host:
        with test.step("Set up server 192.168.2.10 and gateway 192.168.2.1 on the host"):
            host.addip(SERVER)
            host.addip(GATEWAY)

        with test.step("Configure target with default route via 192.168.2.1"):
            target.put_config_dicts({
                "ietf-interfaces": {
                    "interfaces": {
                        "interface": [{
                            "name": tdata,
                            "enabled": True,
                            "ipv4": {
                                "address": [{
                                    "ip": TARGET,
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
                                            "destination-prefix": "0.0.0.0/0",
                                            "next-hop": {"next-hop-address": GATEWAY}
                                        }]
                                    }
                                }
                            }]
                        }
                    }
                }
            })
            host.must_reach(TARGET)

        with test.step("Configure checks 'gateway' and 'lan', probing every second, down-count 3 and up-count 3"):
            target.put_config_dicts({
                "ietf-system": {
                    "system": {
                        "infix-system:connectivity-check": [{
                            "name": "gateway",
                            "target": ["default-gateway"],
                            "interval": 1000,
                            "timeout": 1000,
                            "down-count": 3,
                            "up-count": 3
                        }, {
                            "name": "lan",
                            "target": [GATEWAY, SERVER],
                            "interface": tdata,
                            "interval": 1000,
                            "timeout": 1000,
                            "down-count": 3,
                            "up-count": 3
                        }]
                    }
                }
            })

        with test.step("Configure route 198.51.100.0/24 via 192.168.2.10, following check 'lan'"):
            target.put_config_dicts({
                "ietf-routing": {
                    "routing": {
                        "control-plane-protocols": {
                            "control-plane-protocol": [{
                                "type": "infix-routing:static",
                                "name": "default",
                                "static-routes": {
                                    "ipv4": {
                                        "route": [{
                                            "destination-prefix": ROUTE,
                                            "next-hop": {"next-hop-address": SERVER},
                                            "infix-routing:connectivity-check": "lan"
                                        }]
                                    }
                                }
                            }]
                        }
                    }
                }
            })

        with test.step("Verify route 198.51.100.0/24 is installed"):
            until(lambda: route.ipv4_route_exist(target, ROUTE, proto="ietf-routing:static"))

        with test.step("Remove 192.168.2.1 from the host"):
            host.runsh(f"ip addr del {GATEWAY}/24 dev iface")

        with test.step("Verify connectivity-lost alarm on 'gateway', severity major"):
            until(lambda: raised(target, "gateway"), attempts=30)
            alarm = find(target, "gateway")
            assert alarm["perceived-severity"] == "major", alarm
            assert alarm["alarm-text"] == "No reply from default-gateway", alarm

        with test.step("Verify no alarm on 'lan', 192.168.2.10 still answers"):
            assert find(target, "lan") is None

        with test.step("Remove 192.168.2.10 from the host"):
            host.runsh(f"ip addr del {SERVER}/24 dev iface")

        with test.step("Verify connectivity-lost alarm on 'lan'"):
            until(lambda: raised(target, "lan"), attempts=30)

        with test.step("Verify route 198.51.100.0/24 is withdrawn"):
            until(lambda: not route.ipv4_route_exist(target, ROUTE))

        with test.step("Purge the raised alarms"):
            created = find(target, "lan")["time-created"]
            target.call_action_output(f"{ALARMS}/alarm-list/purge-alarms",
                                      {"alarm-clearance-status": "not-cleared"})

        with test.step("Verify a new connectivity-lost alarm on 'lan' is raised"):
            until(lambda: raised(target, "lan") and
                  find(target, "lan")["time-created"] != created, attempts=30)

        with test.step("Verify route 198.51.100.0/24 is still withdrawn"):
            until(lambda: not route.ipv4_route_exist(target, ROUTE))

        with test.step("Restore 192.168.2.10 on the host"):
            host.addip(SERVER)

        with test.step("Verify alarm on 'lan' is cleared, and still raised on 'gateway'"):
            until(lambda: cleared(target, "lan"), attempts=30)
            assert raised(target, "gateway")

        with test.step("Verify route 198.51.100.0/24 is installed again"):
            until(lambda: route.ipv4_route_exist(target, ROUTE, proto="ietf-routing:static"))

        with test.step("Restore 192.168.2.1 on the host"):
            host.addip(GATEWAY)

        with test.step("Verify alarm on 'gateway' is cleared"):
            until(lambda: cleared(target, "gateway"), attempts=30)

        with srv.FileServer(host, SERVER, PORT, "/srv"):
            with test.step("Configure check 'web', TCP port 8080 of 192.168.2.10 every second"):
                target.put_config_dicts({
                    "ietf-system": {
                        "system": {
                            "infix-system:connectivity-check": [{
                                "name": "web",
                                "target": [SERVER],
                                "method": "tcp",
                                "port": PORT,
                                "interval": 1000,
                                "timeout": 1000,
                                "down-count": 3,
                                "up-count": 3
                            }]
                        }
                    }
                })

            with test.step("Verify no alarm on 'web' after 10 seconds"):
                time.sleep(10)
                assert find(target, "web") is None

        with test.step("Verify connectivity-lost alarm on 'web' when port 8080 is closed"):
            until(lambda: raised(target, "web"), attempts=30)
            alarm = find(target, "web")
            assert alarm["alarm-text"] == "No reply from 192.168.2.10 on TCP port 8080", alarm

        with test.step("Verify no alarm on 'lan', 192.168.2.10 still answers ping"):
            assert not raised(target, "lan")

        with srv.FileServer(host, SERVER, PORT, "/srv"):
            with test.step("Verify alarm on 'web' is cleared when port 8080 is open again"):
                until(lambda: cleared(target, "web"), attempts=30)

            with test.step("Remove check 'web'"):
                target.put_config_dicts({}, delete=[f"{CHECK}[name='web']"])

        with test.step("Remove 192.168.2.1 from the host again"):
            host.runsh(f"ip addr del {GATEWAY}/24 dev iface")

        with test.step("Verify connectivity-lost alarm on 'gateway' is raised again"):
            until(lambda: raised(target, "gateway"), attempts=30)

        with test.step("Remove check 'gateway'"):
            target.put_config_dicts({}, delete=[f"{CHECK}[name='gateway']"])

        with test.step("Verify alarm on 'gateway' is cleared"):
            until(lambda: cleared(target, "gateway"), attempts=30)

        with test.step("Remove 192.168.2.10 from the host"):
            host.runsh(f"ip addr del {SERVER}/24 dev iface")

        with test.step("Verify connectivity-lost alarm on 'lan'"):
            until(lambda: raised(target, "lan"), attempts=30)

        with test.step("Remove route 198.51.100.0/24 and check 'lan', the last one"):
            target.put_config_dicts({}, delete=[f"{STATIC}/route[destination-prefix='{ROUTE}']",
                                                f"{CHECK}[name='lan']"])

        with test.step("Verify alarm on 'lan' is cleared"):
            until(lambda: cleared(target, "lan"), attempts=30)

        with test.step("Purge cleared alarms"):
            target.call_action_output(f"{ALARMS}/alarm-list/purge-alarms",
                                      {"alarm-clearance-status": "cleared"})

    test.succeed()
