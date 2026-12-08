import os
import subprocess

import onieprom

from .dmi import DMISystem
from .mac import fallback_base_mac
from .vpd import vpd_inject


class QEMUSystem:
    BASE = "/sys/firmware/qemu_fw_cfg"
    REV = BASE + "/rev"
    VPD = BASE + "/by_name/opt/vpd/raw"

    def product_vpd(self):
        data = {}
        if os.path.exists(QEMUSystem.VPD):
            try:
                with open(QEMUSystem.VPD, "rb", 0) as f:
                    data = onieprom.from_tlv(f)
            except:
                pass

        return {
            "board": "product",
            "available": os.path.exists(QEMUSystem.VPD),
            "trusted": True,
            "data": data,
        }

    def vpds(self):
        return [self.product_vpd()]

    def usb_ports(self):
        ports = [{
            "name": "usb1",
            "paths": ["/sys/bus/usb/devices/usb1"]
        }, {
            "name": "usb2",
            "paths": ["/sys/bus/usb/devices/usb2"]
        }]
        return ports


def qemu_base_mac():
    """Find MAC address of first non-loopback interface, subtract with 1"""
    mac = fallback_base_mac()
    if mac:
        mac  = int(mac.replace(':', ''), 16)
        mac -= 1
        mac %= 1 << 48
        mac  = ':'.join(f"{(mac >> 8 * i) & 0xff:02x}" for i in range(5, -1, -1))
        return mac

    return None


def probe_qemusystem(out):
    """Probe Qemu based test systems and 'make run'"""
    admin_hash = "$5$mI/zpOAqZYKLC2WU$i7iPzZiIjOjrBF3NyftS9CCq8dfYwHwrmUK097Jca9A"

    qsys = QEMUSystem()
    vpds = qsys.vpds()
    usb_ports = qsys.usb_ports()
    vpd_inject(out, vpds)
    out["usb-ports"] = usb_ports
    for (attr, default) in (
            ("vendor", "QEMU"),
            ("product-name", "VM"),
            ("mac-address", qemu_base_mac()),
    ):
        if not out[attr]:
            out[attr] = default

    if os.path.exists(DMISystem.BASE):
        DMISystem().populate(out)

    if not out["factory-password-hash"] and \
       not out["vpd"]["product"]["available"]:
        # Virtual instance without VPD emulation, fallback to
        # admin/admin
        out["factory-password-hash"] = admin_hash

    # Let others react to the fact that we are running in QEMU
    subprocess.run("initctl -nbq cond set qemu".split(), check=False)
    return 0
