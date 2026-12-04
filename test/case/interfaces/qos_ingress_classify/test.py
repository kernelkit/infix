#!/usr/bin/env python3
"""
QoS Ingress Classification and Egress Remarking

Classification is how a port decides the priority of each frame it
receives, from the frame's VLAN priority (PCP) or its IP marking
(DSCP).  Remarking writes the priority back into those fields when the
frame leaves.  This test configures both on a port and checks that
the port has set up what was configured.  It sends no traffic: the
DSCP Classification and Bridge Classification tests do that.

The configuration:

 - trust dscp-pcp: use the DSCP where a frame has one, the PCP
   otherwise
 - default priority 2 for a frame with neither
 - PCP preset ieee: PCP n to priority n
 - DSCP preset ietf: RFC 4594 groups, e.g. EF (46) to priority 5
 - remark pcp and dscp from priority: priority 5 to PCP 5 and DSCP 40

A switch that picks the queue where a frame comes in holds the traffic
class of each priority in its tables, so there PCP 0 reads as class 1
with the default traffic class table, and the remark tables map the
class back to the priority.

On a switch port whose driver supports it, the settings go to the
switch hardware: the kernel's DCB tables must match and the
operational datastore must report classification and remarking as
offloaded.  On any other port the kernel does the work: the same
classification must be installed as tc flower rules on the port's
ingress, in trust order, with a catch-all for the default priority,
and DSCP remarking as pedit rules on its egress.  PCP remarking needs
driver support.

Removing the configuration returns the port to the defaults: trust pcp
with default priority 0, and no remarking.
"""
import json
import re
import infamy
import infamy.qos as qos
from infamy.util import until


def dcb_tokens(ssh, cmd, port):
    """Return {table: [tokens]} from dcb ... show dev PORT text output, DSCP as numbers"""
    out = ssh.runsh(f"dcb {cmd} show dev {port}").stdout
    tables = {}
    for line in out.splitlines():
        name, _, rest = line.partition(" ")
        name = name.rstrip(":")
        if not name:
            continue
        tokens = rest.split()
        if name == "dscp-prio":
            tokens = [f"{qos.dscp_name_to_num(k)}:{v}" for k, v in (t.split(":") for t in tokens)]
        elif name == "prio-dscp":
            tokens = [f"{k}:{qos.dscp_name_to_num(v)}" for k, v in (t.split(":") for t in tokens)]
        tables[name] = tokens
    return tables


def skbedit_priority(act):
    """tc prints the priority as a classid: 'none' for 0, else e.g. ':5' in hex"""
    prio = str(act["priority"])
    if prio == "none":
        return 0
    return int(prio.rsplit(":", 1)[-1] or "0", 16)


def flower_rules(ssh, port):
    """Return [(pref, keys, priority)] for skbedit filters on the port's ingress"""
    out = ssh.runsh(f"tc -j filter show dev {port} ingress").stdout
    rules = []
    for flt in json.loads(out or "[]"):
        opts = flt.get("options")
        if not opts:
            continue
        for act in opts.get("actions", []):
            if act.get("kind") == "skbedit" and "priority" in act:
                rules.append((flt["pref"], opts.get("keys", {}), skbedit_priority(act)))
    return rules


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")
        tgtssh = env.attach("target", "mgmt", "ssh")
        port = target["data"]
        cap = infamy.capability.Port(target, port, tgtssh)
        dcb = bool(cap.trust_orders)
        print(f"{port}: DCB {'supported' if dcb else 'not supported'}")

        table = list(range(8))
        if dcb and cap.class_at_ingress:
            table = qos.TABLE_8_5[cap.traffic_classes]
            print(f"{port}: DCB tables hold the traffic class, {table}")

    with test.step("Configure trust dscp-pcp, default priority 2, presets, and remarking"):
        target.put_config_dicts({"ietf-interfaces": {
            "interfaces": {
                "interface": [{
                    "name": port,
                    "enabled": True,
                    "infix-interfaces:qos": {
                        "ingress": {
                            "trust": "dscp-pcp",
                            "default-priority": 2,
                            "pcp-map": {"preset": "ieee"},
                            "dscp-map": {"preset": "ietf"},
                        },
                        "egress": {
                            "remark": {"pcp": "from-priority", "dscp": "from-priority"}
                        }
                    }
                }]
            }
        }})

    if dcb:
        with test.step("Verify dcb apptrust order is dscp pcp"):
            until(lambda: dcb_tokens(tgtssh, "apptrust", port).get("order") == ["dscp", "pcp"])

        with test.step("Verify dcb app default priority and PCP and DSCP maps"):
            app = dcb_tokens(tgtssh, "app", port)
            print(app)
            assert app.get("default-prio") == [str(table[2])], \
                f"default-prio {app.get('default-prio')}"
            pcp = set(app.get("pcp-prio", []))
            for code, prio in (("0nd", 0), ("1nd", 1), ("0de", 0), ("1de", 1),
                               ("7nd", 7), ("7de", 7)):
                want = f"{code}:{table[prio]}"
                assert want in pcp, f"missing {want} in pcp-prio {sorted(pcp)}"
            dscp = set(app.get("dscp-prio", []))
            for code, prio in ((0, 0), (8, 1), (26, 3), (46, 5), (48, 6), (56, 7)):
                want = f"{code}:{table[prio]}"
                assert want in dscp, f"missing {want} in dscp-prio {sorted(dscp)}"

        with test.step("Verify dcb rewr priority to PCP and DSCP maps"):
            rewr = dcb_tokens(tgtssh, "rewr", port)
            print(rewr)
            pcp = set(rewr.get("prio-pcp", []))
            dscp = set(rewr.get("prio-dscp", []))
            if len(set(table)) == 8:
                for prio in (0, 5, 7):
                    want = f"{table[prio]}:{prio}nd"
                    assert want in pcp, f"missing {want} in prio-pcp {sorted(pcp)}"
                for prio, code in ((0, 0), (1, 8), (5, 40), (7, 56)):
                    want = f"{table[prio]}:{code}"
                    assert want in dscp, f"missing {want} in prio-dscp {sorted(dscp)}"
            else:
                assert not pcp and not dscp, f"rewrite with priorities sharing a class: {rewr}"

        with test.step("Verify classification and remarking are reported as offloaded"):
            until(lambda: {"classification", "remarking"} <= set(cap.offload))
    else:
        with test.step("Verify tc flower rules: DSCP block before PCP block, then default"):
            until(lambda: len(flower_rules(tgtssh, port)) > 0)
            rules = flower_rules(tgtssh, port)
            print(f"{len(rules)} skbedit rules")

            # ip_tos is printed as value/mask, e.g. 0xb8/0xfc; key on the DSCP
            dscp = {}
            for r in rules:
                if "ip_tos" in r[1]:
                    tos = int(str(r[1]["ip_tos"]).split("/")[0], 0)
                    dscp.setdefault(tos >> 2, set()).add(r[2])
            pcp = {r[1]["vlan_prio"]: r for r in rules if "vlan_prio" in r[1]}
            dflt = [r for r in rules if not r[1]]
            print(f"dscp {dscp}\npcp {pcp}\ndefault {dflt}")

            assert dscp.get(46) == {5}, f"EF: {dscp.get(46)}"
            assert dscp.get(8) == {1}, f"CS1: {dscp.get(8)}"
            assert all(pcp[p][2] == p for p in range(8)), pcp
            assert dflt and dflt[0][2] == 2, dflt
            # four variants per codepoint: IPv4, IPv6, tagged IPv4, tagged IPv6
            assert sum(1 for r in rules if "ip_tos" in r[1]) == 4 * len(dscp), len(rules)

            dscp_pref = {r[0] for r in rules if "ip_tos" in r[1]}
            pcp_pref = {r[0] for r in pcp.values()}
            assert max(dscp_pref) < min(pcp_pref) < dflt[0][0], (dscp_pref, pcp_pref, dflt)

        with test.step("Verify DSCP remarking as pedit rules on egress"):
            # tc -j is not valid JSON for basic filters with ematches, so count in text
            out = tgtssh.runsh(f"tc filter show dev {port} egress").stdout
            pedits = [l for l in out.splitlines() if re.match(r"\s*action order \d+:\s+pedit", l)]
            assert len(pedits) == 32, f"{len(pedits)} pedit rules"

        with test.step("Verify classification is not reported as offloaded"):
            assert not cap.offloads("classification")

    with test.step("Remove qos configuration and verify the defaults are back"):
        target.put_config_dicts({}, delete=[f"/ietf-interfaces:interfaces/interface[name='{port}']"
                            "/infix-interfaces:qos"])
        if dcb:
            until(lambda: dcb_tokens(tgtssh, "app", port).get("default-prio") == [str(table[0])])
            assert dcb_tokens(tgtssh, "apptrust", port).get("order") == ["pcp"]
            assert not dcb_tokens(tgtssh, "rewr", port).get("prio-dscp")
        else:
            until(lambda: [r for r in flower_rules(tgtssh, port) if not r[1]] == [(900, {}, 0)])
            assert not tgtssh.runsh(f"tc filter show dev {port} egress").stdout.strip()

    test.succeed()
