#!/usr/bin/env python3
"""Ping

Verify the ping operations of infix-diagnostics.  A ping session
returns an id at once, reports each probe in a notification and ends
with a session-ended notification, also when it is stopped or cannot
run.  A guest is refused, the factory NACM rules deny guests all
operations.
"""
import infamy

MODULE = "infix-diagnostics"
USER = "jane"
PASS = "guest123"
HASH = "$1$4rdUOhNN$vw3i4FyPvIkzRFwrUXQod1"


def start(target, destination, count):
    """Start a ping session with probes 200 ms apart, return its id"""
    out = target.rpc_output(MODULE, "start-ping", {
        "destination": destination,
        "count": count,
        "interval": 200
    })

    return int(out["id"])


def reply(sid, seq):
    """Match the notification of an answered probe"""
    def match(event):
        probe = event.get(f"{MODULE}:ping-probe", {})
        return (probe.get("id"), probe.get("sequence"), probe.get("result")) == (sid, seq, "reply")

    return match


def ended(sid):
    """Match the notification that ends a session"""
    return lambda event: event.get(f"{MODULE}:session-ended", {}).get("id") == sid


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")

    with test.step("Add user jane to NACM group guest"):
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
                            "name": "guest",
                            "user-name": [USER]
                        }]
                    }
                }
            }
        })

    with test.step("Subscribe to the ping-probe and session-ended notifications"):
        events = target.subscribe({
            "stream": "NETCONF",
            "stream-xpath-filter": f"/{MODULE}:ping-probe | /{MODULE}:session-ended"
        })

    with test.step("Start a ping session of 3 probes to 127.0.0.1"):
        sid = start(target, "127.0.0.1", 3)

    with test.step("Verify probe 1 is reported as a reply"):
        assert events.wait_for(reply(sid, 1), 10)

    with test.step("Verify probe 2 is reported as a reply"):
        assert events.wait_for(reply(sid, 2), 10)

    with test.step("Verify probe 3 is reported as a reply"):
        assert events.wait_for(reply(sid, 3), 10)

    with test.step("Verify the session ends completed, with 3 probes sent, 3 received and 0 percent lost"):
        end = events.wait_for(ended(sid), 10)
        assert end, "No session-ended notification"
        end = end[f"{MODULE}:session-ended"]
        assert end["reason"] == "completed", f"Unexpected reason: {end}"
        totals = (end["summary"]["sent"], end["summary"]["received"], end["summary"]["loss"])
        assert totals == (3, 3, 0), f"Unexpected totals: {end}"

    with test.step("Start a ping session of 3600 probes to 127.0.0.1"):
        sid = start(target, "127.0.0.1", 3600)

    with test.step("Verify probe 1 is reported as a reply"):
        assert events.wait_for(reply(sid, 1), 10)

    with test.step("Stop the session"):
        target.call_dict(MODULE, {"stop": {"id": sid}})

    with test.step("Verify the session ends stopped"):
        end = events.wait_for(ended(sid), 10)
        assert end, "No session-ended notification"
        end = end[f"{MODULE}:session-ended"]
        assert end["reason"] == "stopped", f"Unexpected reason: {end}"

    with test.step("Start a ping session to the name no-such-host.invalid"):
        sid = start(target, "no-such-host.invalid", 3)

    with test.step("Verify the session ends failed, with a text that says why"):
        end = events.wait_for(ended(sid), 30)
        assert end, "No session-ended notification"
        end = end[f"{MODULE}:session-ended"]
        assert end["reason"] == "failed", f"Unexpected reason: {end}"
        assert end.get("text"), f"No text: {end}"

    with test.step("Verify jane is refused to start a ping session to 127.0.0.1"):
        jane = env.attach("target", "mgmt", username=USER, password=PASS,
                          test_reset=False)
        try:
            start(jane, "127.0.0.1", 3)
        except Exception as err:
            msg = str(err)
            assert any(word in msg for word in ["403", "Forbidden", "denied"]), \
                f"Unexpected error: {msg}"
        else:
            raise AssertionError("A guest was allowed to ping")

    test.succeed()
