import os

from .mac import fallback_base_mac
from .usb import generic_usb_ports
from .vpd import vpd_inject


class DMISystem:
    BASE = "/sys/class/dmi/id"

    def read_dmi(self, attr):
        """Read DMI attribute from /sys/class/dmi/id/"""
        path = os.path.join(DMISystem.BASE, attr)
        if not os.path.exists(path):
            return None
        try:
            with open(path, 'r', encoding='utf-8') as f:
                value = f.read().strip()
                return value if value else None
        except:
            return None

    def populate(self, out):
        """Read DMI/SMBIOS data and populate output dictionary"""
        vendor = self.read_dmi("sys_vendor")
        if vendor:
            out["vendor"] = vendor

        product_name = self.read_dmi("product_name")
        if product_name:
            out["product-name"] = product_name

        serial = self.read_dmi("product_serial")
        if serial:
            out["serial-number"] = serial

        version = self.read_dmi("product_version")
        if version:
            out["product-version"] = version

    def vpds(self):
        """DMI systems don't have VPD in the traditional sense"""
        return []


def probe_dmisystem(out):
    """Probe DMI/SMBIOS based system (x86/AMD64)"""
    dmisys = DMISystem()

    dmisys.populate(out)
    generic_usb_ports(out)

    if not out["mac-address"]:
        out["mac-address"] = fallback_base_mac()

    vpd_inject(out, dmisys.vpds())

    return 0
