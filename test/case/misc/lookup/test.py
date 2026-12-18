#!/usr/bin/env python3
"""Lookup

Verify the lookup operation of infix-diagnostics.  A session returns
an id at once, reports each address of a name, or each name of an
address, in a notification and ends with a session-ended notification.
A lookup without an answer ends as failed.  The device only answers
for an address family it has an address of its own in, so it is given
an IPv4 address first.
"""
import infamy

MODULE = "infix-diagnostics"


def ended(sid):
    """Match the notification that ends a session"""
    return lambda event: event.get(f"{MODULE}:session-ended", {}).get("id") == sid


def verify_end(events, sid, reason, timeout):
    """Wait for the session to end and check why it did"""
    end = events.wait_for(ended(sid), timeout)
    assert end, "No session-ended notification"
    end = end[f"{MODULE}:session-ended"]
    assert end["reason"] == reason, f"Unexpected reason: {end}"
    return end


def start(target, host, family=None):
    """Start a lookup, return its id"""
    args = {"host": host}
    if family:
        args["address-family"] = family
    out = target.rpc_output(MODULE, "start-lookup", args)

    return int(out["id"])


def answer(sid, leaf, value):
    """Match the notification of one answer"""
    def match(event):
        ans = event.get(f"{MODULE}:lookup-answer", {})
        return (ans.get("id"), ans.get(leaf)) == (sid, value)

    return match


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")

    with test.step("Set IPv4 address 192.0.2.1/32 on lo"):
        target.put_config_dicts({
            "ietf-interfaces": {
                "interfaces": {
                    "interface": [{
                        "name": "lo",
                        "ipv4": {
                            "address": [{
                                "ip": "192.0.2.1",
                                "prefix-length": 32
                            }]
                        }
                    }]
                }
            }
        })

    with test.step("Subscribe to the lookup-answer and session-ended notifications"):
        events = target.subscribe({
            "stream": "NETCONF",
            "stream-xpath-filter": f"/{MODULE}:lookup-answer | /{MODULE}:session-ended"
        })

    with test.step("Start a lookup of the IPv4 addresses of the name localhost"):
        sid = start(target, "localhost", "ipv4")

    with test.step("Verify the address 127.0.0.1 is reported"):
        assert events.wait_for(answer(sid, "address", "127.0.0.1"), 10)

    with test.step("Verify the session ends completed"):
        verify_end(events, sid, "completed", 10)

    with test.step("Start a lookup of the address 127.0.0.1"):
        sid = start(target, "127.0.0.1")

    with test.step("Verify the name localhost is reported"):
        assert events.wait_for(answer(sid, "name", "localhost"), 10)

    with test.step("Verify the session ends completed"):
        verify_end(events, sid, "completed", 10)

    with test.step("Start a lookup of the name no-such-host.invalid"):
        sid = start(target, "no-such-host.invalid")

    with test.step("Verify the session ends failed, with a text that says why"):
        end = verify_end(events, sid, "failed", 30)
        assert end.get("text"), f"No text: {end}"

    test.succeed()
