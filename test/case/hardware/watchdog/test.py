#!/usr/bin/env python3
"""Watchdog reset on system lockup

Verify that a system's watchdog trips and successfully reboots the
system back to a working state if a lockup occurs.

This is tested by using the Linux kernel's `test_lockup` module to
inject a hard lockup (i.e., blocking servicing of all interrupts) on
all CPU cores that lasts for twice as long as the watchdog's reported
timeout.

"""
import base64
import infamy
from infamy.util import parallel, until
import json
import subprocess
import time


def boot_id(ssh):
    res = ssh.run(["cat", "/proc/sys/kernel/random/boot_id"], timeout=10,
                  stdout=subprocess.PIPE, text=True, check=True)
    return res.stdout.strip()


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target, tgtssh = parallel(lambda: env.attach("target", "mgmt"),
                                  lambda: env.attach("target", "mgmt", "ssh"))

    with test.step("Verify the presence of a watchdog device"):
        def status():
            wctl = tgtssh.run(["watchdogctl"], stdout=subprocess.PIPE, check=True)
            return json.loads(wctl.stdout)

        conf = until(status)

        dogs = [ dog for dog in conf.get("device", []) if dog.get("name", "") == "/dev/watchdog" ]
        if len(dogs) < 1:
            test.fail("No watchdog device available")
        else:
            dog = dogs[0]

    print(f"Found {dog['name']} ({dog['identity']}), timeout:{dog['timeout']}s")

    with test.step("Verify the presence of the test_lockup module"):
        if tgtssh.run(["modprobe", "-q", "-n", "test_lockup"]).returncode != 0:
            test.fail("test_lockup module is not available")

    with test.step("Trigger a hard lockup on all CPU cores"):
        booted = boot_id(tgtssh)
        tgtssh.runsh(f"""
        lockup()
        {{
            # Detach: a backgrounded function in POSIX sh holds a copy
            # of the session's stdout, keeping the SSH channel open
            exec </dev/null >/dev/null 2>&1

            # Give the SSH session some time to properly shut down
            sleep 3

            sudo modprobe test_lockup \
                disable_irq=1 \
                all_cpus=1 \
                time_secs={dog['timeout'] * 2}
        }}

        lockup &
        """)

    with test.step("Wait for the watchdog to trip"):
        time.sleep(dog["timeout"])

    with test.step("Verify that the system reboots"):
        def rebooted():
            current = boot_id(tgtssh)
            return current and current != booted

        until(rebooted, attempts=300)

    test.succeed()
