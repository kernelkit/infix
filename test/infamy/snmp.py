"""SNMP client helpers

Run the net-snmp tools in a network namespace of the host.  Queries use
numeric OIDs, so no MIB text files are needed in the container.
"""

import time


def retry(fn, attempts=15, interval=3):
    """Poll fn until it returns something truthy, None on timeout.

    infamy.until() raises instead, which reports a quiet agent as a
    traceback rather than a step saying what was missing.
    """
    for _ in range(attempts):
        val = fn()
        if val:
            return val
        time.sleep(interval)

    return None


def _value(val):
    return val.strip().strip('"').strip()


def get(netns, host, community, oid):
    """Value of oid, None when the agent has no such object."""
    rc = netns.runsh(f"snmpget -v2c -c {community} -r 1 -t 5 -On -Oqv "
                     f"{host} {oid}")
    if rc.returncode != 0:
        return None

    out = _value(rc.stdout)
    if not out or "No Such" in out or "Timeout" in out:
        return None

    return out


def walk(netns, host, community, oid):
    """Map of index to value for the objects under oid."""
    rc = netns.runsh(f"snmpwalk -v2c -c {community} -r 1 -t 5 -On -Oq "
                     f"{host} {oid}")
    out = {}
    if rc.returncode != 0:
        return out

    for line in rc.stdout.splitlines():
        name, _, val = line.strip().partition(" ")
        if not name.startswith(oid + ".") or "No Such" in val:
            continue
        out[name[len(oid) + 1:]] = _value(val)

    return out


def set_int(netns, host, community, oid, val):
    """Try to set oid to the integer val, True when the agent took it."""
    rc = netns.runsh(f"snmpset -v2c -c {community} -r 0 -t 3 "
                     f"{host} {oid} i {val}")
    return rc.returncode == 0
