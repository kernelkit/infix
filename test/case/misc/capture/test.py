#!/usr/bin/env python3
"""Capture

Verify the capture operation of infix-diagnostics.  A session returns
an id at once, reports each packet that matches the filter in a
notification and ends with a session-ended notification when the
count or the duration is reached, when it is stopped and when it
cannot run.  With the raw format a packet is reported as its bytes.
An operator can neither start a capture nor follow the
one of an administrator.
"""
import base64

import infamy

MODULE = "infix-diagnostics"
FILTER = f"/{MODULE}:packet | /{MODULE}:session-ended"
USER = "jane"
PASS = "guest123"
HASH = "$1$4rdUOhNN$vw3i4FyPvIkzRFwrUXQod1"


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


def start(target, **args):
    """Start a capture on lo, return its id"""
    out = target.rpc_output(MODULE, "start-capture", {"interface": "lo", **args})

    return int(out["id"])


def packet(sid, text):
    """Match the notification of a packet"""
    def match(event):
        found = event.get(f"{MODULE}:packet", {})
        return found.get("id") == sid and found.get("time") and text in found.get("text", "")

    return match


def raw_packet(sid):
    """Match the notification of a raw packet"""
    return lambda event: event.get(f"{MODULE}:packet", {}).get("id") == sid and \
        "data" in event[f"{MODULE}:packet"]


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")

    with test.step("Add user jane to NACM group operator"):
        target.put_config_dicts({
            "ietf-system": {
                "system": {
                    "authentication": {
                        "user": [{
                            "name": USER,
                            "password": HASH,
                            "shell": "infix-system:bash"
                        }]
                    }
                }
            },
            "ietf-netconf-acm": {
                "nacm": {
                    "groups": {
                        "group": [{
                            "name": "operator",
                            "user-name": [USER]
                        }]
                    }
                }
            }
        })

    with test.step("Subscribe to the packet and session-ended notifications"):
        events = target.subscribe({"stream": "NETCONF", "stream-xpath-filter": FILTER})

    with test.step("Start a capture of 2 packets on lo, with the filter 'icmp and host 127.0.0.1'"):
        sid = start(target, count=2, filter="icmp and host 127.0.0.1")

    with test.step("Start a reachability test of 127.0.0.1"):
        target.rpc_output(MODULE, "start-reachability", {"destination": "127.0.0.1", "count": 5})

    with test.step("Verify an ICMP echo request from 127.0.0.1 is reported"):
        assert events.wait_for(packet(sid, "127.0.0.1 > 127.0.0.1: ICMP echo request"), 30)

    with test.step("Verify the session ends completed, with 2 packets captured"):
        end = verify_end(events, sid, "completed", 30)
        assert end["capture"]["packets"] == 2, f"Unexpected totals: {end}"

    with test.step("Start a capture on lo for 2 seconds, with the filter 'udp port 9'"):
        sid = start(target, duration=2, filter="udp port 9")

    with test.step("Verify the session ends completed, with 0 packets captured"):
        end = verify_end(events, sid, "completed", 30)
        assert end["capture"]["packets"] == 0, f"Unexpected totals: {end}"

    with test.step("Start a capture on lo, with the filter 'udp port 9'"):
        sid = start(target, filter="udp port 9")

    with test.step("Stop the session"):
        target.call_dict(MODULE, {"stop": {"id": sid}})

    with test.step("Verify the session ends stopped"):
        verify_end(events, sid, "stopped", 30)

    with test.step("Start a capture on lo, with the filter 'no such thing'"):
        sid = start(target, filter="no such thing")

    with test.step("Verify the session ends failed, with a text that says why"):
        end = verify_end(events, sid, "failed", 30)
        assert end.get("text"), f"No text: {end}"

    with test.step("Start a capture of 2 packets on lo, with format raw and the filter 'icmp and host 127.0.0.1'"):
        sid = start(target, count=2, filter="icmp and host 127.0.0.1", format="raw")

    with test.step("Start a reachability test of 127.0.0.1"):
        target.rpc_output(MODULE, "start-reachability", {"destination": "127.0.0.1", "count": 5})

    with test.step("Verify a packet is reported with length 98, link-type 1 and 98 bytes of data"):
        found = events.wait_for(raw_packet(sid), 30)
        assert found, "No raw packet"
        found = found[f"{MODULE}:packet"]
        data = base64.b64decode(found["data"])
        assert found["length"] == 98 and found["link-type"] == 1 and len(data) == 98, \
            f"Unexpected packet: {found}"

    with test.step("Verify bytes 26 to 33 of the data are 7f 00 00 01 7f 00 00 01"):
        assert data[26:34].hex(" ") == "7f 00 00 01 7f 00 00 01", f"Unexpected data: {data.hex(' ')}"

    with test.step("Verify the session ends completed, with 2 packets captured"):
        end = verify_end(events, sid, "completed", 30)
        assert end["capture"]["packets"] == 2, f"Unexpected totals: {end}"

    with test.step("Verify jane is refused to start a capture on lo"):
        jane = env.attach("target", "mgmt", username=USER, password=PASS,
                          test_reset=False)
        try:
            start(jane)
        except Exception as err:
            msg = str(err)
            assert any(word in msg for word in ["403", "Forbidden", "denied"]), \
                f"Unexpected error: {msg}"
        else:
            raise AssertionError("An operator was allowed to capture")

    with test.step("Subscribe as jane to the packet notifications"):
        hers = jane.subscribe({"stream": "NETCONF", "stream-xpath-filter": f"/{MODULE}:packet"})

    with test.step("Start a capture of 2 packets on lo, with the filter 'icmp and host 127.0.0.1'"):
        sid = start(target, count=2, filter="icmp and host 127.0.0.1")

    with test.step("Start a reachability test of 127.0.0.1"):
        target.rpc_output(MODULE, "start-reachability", {"destination": "127.0.0.1", "count": 5})

    with test.step("Verify the session ends completed, with 2 packets captured"):
        end = verify_end(events, sid, "completed", 30)
        assert end["capture"]["packets"] == 2, f"Unexpected totals: {end}"

    with test.step("Verify jane got no notification"):
        assert hers.wait_for(lambda event: True, 5) is None, "An operator can follow a capture"

    test.succeed()
