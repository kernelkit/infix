#!/usr/bin/env python3
r"""
Container with VETH pair

Verify connectivity with a simple web server container from behind a
regular bridge, a VETH pair connects the container to the bridge.

....
  .-------------.         .---------------.     .--------.
  |      | mgmt |---------| mgmt |        |     |  web-  |
  | host | data |---------| data | target |     | server |
  '-------------'         '---------------'     '--------'
                             |                    /
                            br0                  /
                              `----- veth0 -----'
....

"""
import infamy
from   infamy.util import until, curl

with infamy.Test() as test:
    NAME  = "web-br0-veth"
    DUTIP = "10.0.0.2"
    NEWIP = "10.0.0.3"
    OURIP = "10.0.0.1"
    URL   = f"http://{DUTIP}:91/index.html"
    NEWURL = f"http://{NEWIP}:91/index.html"
    MESG  = "It works"

    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")

        if not target.has_model("infix-containers"):
            test.skip()

    with test.step("Create 'web-br0-veth' container from bundled OCI image"):
        ifname = target["data"]
        target.put_config_dicts({
            "ietf-interfaces": {
                "interfaces": {
                    "interface": [
                        {
                            "name": f"{ifname}",
                            "infix-interfaces:bridge-port": {
                                "bridge": "br0"
                            }
                        },
                        {
                            "name": "br0",
                            "type": "infix-if-type:bridge"
                        },
                        {
                            "name": f"{NAME}",
                            "type": "infix-if-type:veth",
                            "infix-interfaces:veth": {
                                "peer": "veth0b"
                            },
                            "ipv4": {
                                "address": [{
                                    "ip": f"{DUTIP}",
                                    "prefix-length": 24
                                }]
                            },
                            "container-network": {}
                        },
                        {
                            "name": "veth0b",
                            "type": "infix-if-type:veth",
                            "infix-interfaces:veth": {
                                "peer": f"{NAME}"
                            },
                            "infix-interfaces:bridge-port": {
                                "bridge": "br0"
                            }
                        },
                    ]
                }
            },
            "infix-containers": {
                "containers": {
                    "container": [
                        {
                            "name": f"{NAME}",
                            "image": infamy.Container.HTTPD_IMAGE,
                            "command": "/usr/sbin/httpd -f -v -p 91",
                            "network": {
                                "interface": [
                                    { "name": f"{NAME}" }
                                ]
                            }
                        }
                    ]
                }
            }
        })

    with test.step("Verify container 'web-br0-veth' has started"):
        c = infamy.Container(target)
        until(lambda: c.running(NAME))

    hport = env["host"]["data"]

    with infamy.IsolatedMacVlan(hport) as ns:
        ns.addip(OURIP)
        with test.step("Verify basic DUT connectivity, host:data can ping DUT 10.0.0.2"):
            ns.must_reach(DUTIP)
        with test.step("Verify container 'web-br0-veth' is reachable on http://10.0.0.2:91"):
            until(lambda: MESG in ns.call(lambda: curl(URL)))

        with test.step("Change address of container 'web-br0-veth' to 10.0.0.3"):
            target.put_config_dicts({
                "ietf-interfaces": {
                    "interfaces": {
                        "interface": [{
                            "name": f"{NAME}",
                            "ipv4": {
                                "address": [{
                                    "ip": f"{NEWIP}",
                                    "prefix-length": 24
                                }]
                            }
                        }]
                    }
                }
            }, delete=[
                f"/ietf-interfaces:interfaces/interface[name='{NAME}']"
                f"/ietf-ip:ipv4/address[ip='{DUTIP}']",
            ])
        with test.step("Verify container 'web-br0-veth' is reachable on http://10.0.0.3:91"):
            until(lambda: MESG in ns.call(lambda: curl(NEWURL)))
        with test.step("Verify container 'web-br0-veth' no longer answers on 10.0.0.2"):
            ns.must_not_reach(DUTIP)

    with test.step("Remove container and VETH pair, verify clean teardown"):
        # Regression test for #941/#1546: removing a veth pair with one end
        # in a container must tear the pair down cleanly, leaving nothing
        # behind in the host namespace.
        target.put_config_dicts({}, delete=[
            f"/infix-containers:containers/container[name='{NAME}']",
            f"/ietf-interfaces:interfaces/interface[name='{NAME}']",
            "/ietf-interfaces:interfaces/interface[name='veth0b']",
        ])

        def removed():
            ifaces = target.get_data("/ietf-interfaces:interfaces")["interfaces"]["interface"]
            names = [iface["name"] for iface in ifaces]
            return NAME not in names and "veth0b" not in names

        until(removed, attempts=30)

    test.succeed()
