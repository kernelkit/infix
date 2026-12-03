#!/usr/bin/env python3
"""
System upgrade

Verify system upgrade functionality.

The bundle reaches the device in one of two ways.  Follow the steps
marked with one of them and skip the steps marked with the other:

 - URL: the device fetches the bundle from an HTTP server on the host
 - Upload: the bundle is sent to the device with an HTTP PUT, using a
   token from the request-upload RPC, no server is needed
"""
import contextlib
import os
import random
import time
import requests
import infamy
import infamy.file_server as srv
from infamy.util import wait_boot, until

SRVPORT = 8008

BUNDLEDIR = os.path.join(
    os.path.dirname(__file__),
    "bundles"
)

bootloader=None
PKGPATH = os.path.join(
    BUNDLEDIR,
    "package"
)


def default_source():
    """Pick the source like the transport, same for a given $PYTHONHASHSEED"""
    seed = os.environ.get('PYTHONHASHSEED', 0)
    return random.Random(f"upgrade-source-{seed}").choice(["url", "upload"])


class ArgumentParser(infamy.ArgumentParser):
    def __init__(self):
        super().__init__()
        self.args.add_argument("--source", choices=["url", "upload"],
                               default=default_source())


def get_boot_order(target):
    # yangerd populates boot-order from the bootloader env via the
    # fswatcher; right after a reboot/restart it may not be there yet, so
    # return None rather than KeyError and let callers poll.
    oper = target.get_dict("/ietf-system:system-state/infix-system:software")
    bo = (oper or {}).get("system-state", {}).get("software", {}).get("boot-order")
    return " ".join(bo) if bo else None

def get_booted(target):
    oper = target.get_dict("/ietf-system:system-state/infix-system:software")
    return (oper or {}).get("system-state", {}).get("software", {}).get("booted")

def get_installer(target):
    # Empty while yangerd restarts, e.g. after the OOM killer picks it
    # during the install; callers poll.
    try:
        oper = target.get_dict("/ietf-system:system-state/infix-system:software")
    except Exception:
        return None
    return (oper or {}).get("system-state", {}).get("software", {}).get("installer")

def set_boot_order(target, order):
    target.call_dict("infix-system", {
        "set-boot-order": {
            "boot-order": order.split(" ")
        }
    })


def upload(target, token, data):
    """PUT data to the upload path of token, return the HTTP status"""
    url = f"https://[{target.location.host}]/upload/{token}"
    session = requests.Session()
    request = session.prepare_request(requests.Request("PUT", url, data=data))
    request.url = url
    return session.send(request, verify=False, timeout=600).status_code


def cleanup(env, old_bootorder):
    print(f"Restore boot order to {old_bootorder}")
    target = env.attach("target", "mgmt")
    set_boot_order(target, old_bootorder)
    target.reboot()
    if not wait_boot(target, env):
        test.fail()
    target = env.attach("target", "mgmt")

    print("Verify the boot order is the orignal configured")
    until(lambda: get_boot_order(target) == old_bootorder, attempts=30)

with infamy.Test() as test, contextlib.ExitStack() as stack:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env(args=ArgumentParser())
        if not env.args.package:
            print("No package supplied")
            test.skip()

        source = env.args.source
        print(f"Bundle source: {source}")

        target = env.attach("target", "mgmt")

        old_bootorder=get_boot_order(target)
        print(f"Initial bootorder: {repr(old_bootorder)}")

        test.push_test_cleanup(lambda: cleanup(env, old_bootorder))

    if source == "url":
        with test.step("URL: set IPv4 address 192.168.0.1/24 on host:data"):
            netns = infamy.IsolatedMacVlan(env["host"]["data"]).start()
            netns.addip("192.168.0.1")

        with test.step("URL: set IPv4 address 192.168.0.2/24 on target:data"):
            target.put_config_dicts({
                "ietf-interfaces": {
                    "interfaces": {
                        "interface": [
                            {
                                "name": target["data"],
                                "ipv4": {
                                    "address": [
                                        {
                                            "ip": "192.168.0.2",
                                            "prefix-length": 24
                                        }
                                    ]
                                }
                            }
                        ]
                    }
                }
            })
            netns.must_reach("192.168.0.2")

        with test.step("URL: serve the bundle on http://192.168.0.1:8008/package from host:data"):
            try:
                os.unlink(PKGPATH)
            except FileNotFoundError:
                pass
            os.symlink(os.path.abspath(env.args.package), PKGPATH)

            stack.enter_context(srv.FileServer(netns, "192.168.0.1", SRVPORT, BUNDLEDIR))

        with test.step("URL: install the bundle from http://192.168.0.1:8008/package"):
            print(f"Installing {os.path.basename(env.args.package)}")

            target.call_dict("infix-system", {
                "install-bundle": {
                    "url": f"http://192.168.0.1:{SRVPORT}/package",
                }
            })
    else:
        with test.step("Upload: verify a PUT to the token 00000000-0000-0000-0000-000000000000 is rejected with status 404"):
            status = upload(target, "00000000-0000-0000-0000-000000000000", b"infix")
            assert status == 404, f"Status {status}"

        with test.step("Upload: request an upload token"):
            token = target.rpc_output("infix-system", "request-upload")["token"]

        with test.step("Upload: send the bundle with a PUT to /upload/ followed by the token"):
            with open(env.args.package, "rb") as bundle:
                status = upload(target, token, bundle)
            assert status in (201, 204), f"Status {status}"

        with test.step("Upload: verify install-bundle with the token 00000000-0000-0000-0000-000000000000 is rejected"):
            try:
                target.call_dict("infix-system", {
                    "install-bundle": {"upload-token": "00000000-0000-0000-0000-000000000000"}
                })
            except Exception as err:
                print(f"Rejected: {err}")
            else:
                test.fail("A bundle was installed with the wrong token")

        with test.step("Upload: install the bundle with the upload token"):
            target.call_dict("infix-system", {
                "install-bundle": {"upload-token": token}
            })

        with test.step("Upload: verify a PUT to the token is rejected with status 404 after the install has started"):
            status = upload(target, token, b"infix")
            assert status == 404, f"Status {status}"

    with test.step("Wait for upgrade to start"):
        for _ in range(600):
            installer = get_installer(target)
            if installer and installer["operation"] != "idle":
                print(installer)
                error = installer.get("last-error")
                message = installer.get("progress", {}).get("message", "")
                if error or "failed" in message.lower():
                    test.fail(f"Install failed: {error or message}")

                break
            time.sleep(1)
        else:
            print("Timeout, last state:", installer)
            test.fail()

    with test.step("Wait for upgrade to finish"):
        for _ in range(600):
            installer = get_installer(target)
            if installer and installer["operation"] == "idle":
                print(installer)
                if "last-error" in installer:
                    print("Install failed:", installer["last-error"])
                    test.fail()

                break
            time.sleep(1)
        else:
            print("Timeout, last state:", installer)
            test.fail()

    with test.step("Verify boot order has changed and reboot"):
        print(get_boot_order(target))
        print(old_bootorder)
        # Wait for a populated boot-order that differs from the
        # original; None means operational has not caught up yet.
        until(lambda: get_boot_order(target) not in (None, old_bootorder),
              attempts=30)
        target.reboot()

        if not wait_boot(target, env):
            test.fail()
        target = env.attach("target", "mgmt")


    with test.step("Verify that the partition is the booted"):
        # After the reboot yangerd repopulates boot-order from the
        # bootloader env on startup; poll until it is available.
        until(lambda: get_boot_order(target) is not None, attempts=30)
        should_boot = get_boot_order(target).split()[0]
        booted = until(lambda: get_booted(target), attempts=30)
        print(f"Should boot: {should_boot}, booted: {booted}")
        assert(booted == should_boot)

    test.succeed()
