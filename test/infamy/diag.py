"""Run the network diagnostics of a DUT, infix-diagnostics"""

MODULE = "infix-diagnostics"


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
        out = self.target.rpc_output(MODULE, "start-reachability",
                                     {"destination": destination, "count": 1, **args})
        sid = int(out["id"])

        end = self.events.wait_for(
            lambda event: event.get(f"{MODULE}:session-ended", {}).get("id") == sid, 30)
        assert end, f"No session-ended notification for session {sid}"

        return end[f"{MODULE}:session-ended"].get("summary", {}).get("received", 0) > 0
