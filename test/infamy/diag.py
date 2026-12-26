"""Run the network diagnostics of a DUT, infix-diagnostics"""

MODULE = "infix-diagnostics"


def start(target, op, args):
    """Start a session with the operation op, return its id"""
    return int(target.rpc_output(MODULE, op, args)["id"])


def wait_end(events, sid, timeout):
    """Wait for the session to end, return its session-ended notification"""
    end = events.wait_for(
        lambda event: event.get(f"{MODULE}:session-ended", {}).get("id") == sid, timeout)
    assert end, f"No session-ended notification for session {sid}"

    return end[f"{MODULE}:session-ended"]


def verify_end(events, sid, reason, timeout):
    """Wait for the session to end and check why it did"""
    end = wait_end(events, sid, timeout)
    assert end["reason"] == reason, f"Unexpected reason: {end}"

    return end


class Diagnostics:
    """Tests run from the DUT itself, followed on a subscription of its own"""

    def __init__(self, target):
        self.target = target
        self.events = target.subscribe({
            "stream": "NETCONF",
            "stream-xpath-filter": f"/{MODULE}:session-ended"
        })

    def reaches(self, destination, **args):
        """Send one probe to destination, True when it is answered"""
        sid = start(self.target, "start-reachability",
                    {"destination": destination, "count": 1, **args})
        end = wait_end(self.events, sid, 30)

        return end.get("summary", {}).get("received", 0) > 0
