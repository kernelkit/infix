import os


def generic_usb_ports(out):
    """Generic USB port discovery - works for all systems.

    Each root hub gets its own uniquely-named entry so it can be independently
    enabled or disabled.  Boards that need explicit per-port control (e.g. to
    exclude internal buses) should annotate their DT with usb-ports /
    usb-port-names in the chosen/infix node instead.
    """
    ports = []
    usb_base = "/sys/bus/usb/devices"

    if not os.path.exists(usb_base):
        return

    for entry in sorted(os.listdir(usb_base)):
        if not entry.startswith("usb"):
            continue
        device_path = os.path.join(usb_base, entry)
        if not os.path.exists(os.path.join(device_path, "authorized")):
            continue
        # The virtual modem's bus (00-modemsim) is not a port
        if "/dummy_hcd." in os.path.realpath(device_path):
            continue
        num = entry.replace("usb", "")
        ports.append({"num": num, "path": device_path})

    if not ports:
        return

    # Single bus → "usb"; multiple → "usb1", "usb2", ... (by bus number)
    if len(ports) == 1:
        out["usb-ports"] = [{"name": "usb", "paths": [ports[0]["path"]]}]
    else:
        out["usb-ports"] = [{"name": f"usb{p['num']}", "paths": [p["path"]]}
                            for p in ports]
