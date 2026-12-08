import os

from .ethnl import Ethtool


def probe_ptp_capabilities(out):
    """Probe PTP timestamping capabilities per physical interface.

    Only physical interfaces (those with a 'device' sysfs symlink) are probed;
    virtual interfaces such as bridges, VLANs, and tun/tap devices are skipped.
    Results are stored under out["interfaces"][<ifname>]["ptp-capabilities"].
    """
    net_base = "/sys/class/net"
    if not os.path.exists(net_base):
        return

    try:
        ethtool = Ethtool()
    except Exception:
        return

    ifaces = {}
    for ifname in sorted(os.listdir(net_base)):
        if ifname == "lo":
            continue
        # Physical interfaces have a 'device' symlink; virtual ones do not.
        if not os.path.exists(os.path.join(net_base, ifname, "device")):
            continue

        try:
            caps = ethtool.tsinfo(ifname)
        except Exception:
            continue

        ifaces[ifname] = {"ptp-capabilities": caps}

    ethtool.close()
    if ifaces:
        out.setdefault("interfaces", {}).update(ifaces)
