import os
import struct

import onieprom

from .mac import fallback_base_mac
from .usb import generic_usb_ports
from .vpd import vpd_inject

# Present in every device, never hold a device with an of_node
SYSFS_PRUNE = ("power", "queues", "statistics")


def read_phandle(path):
    try:
        with open(os.path.join(path, "phandle"), "rb") as f:
            ph, = struct.unpack(">L", f.read())
    except (OSError, struct.error):
        return None
    return ph


def of_devices(top, phs, found):
    """Collect the devices below top whose of_node is one of phs, parents first"""
    subdirs = []
    try:
        with os.scandir(top) as it:
            for entry in it:
                if entry.name == "of_node":
                    ph = read_phandle(entry.path)
                    if ph in phs:
                        found[ph].append(top)
                elif entry.name not in SYSFS_PRUNE and \
                     entry.is_dir(follow_symlinks=False):
                    subdirs.append(entry.path)
    except OSError:
        return

    for path in subdirs:
        of_devices(path, phs, found)


class DTSystem:
    BASE = "/sys/firmware/devicetree/base"
    INFIX = BASE + "/chosen/infix"

    def __init__(self):
        self.vpdseq = 0
        self.base = Device(0, None, DTSystem.BASE)
        self.infix = Device(0, None, DTSystem.INFIX)

        phs = set(self.__get_phandle_array("vpds") +
                  self.__get_phandle_array("usb-ports"))
        found = {ph: [] for ph in phs}
        if phs:
            of_devices("/sys/devices", phs, found)

        self.devs = {ph: [Device(ph, os.path.realpath(s + "/of_node"), s)
                          for s in paths]
                     for ph, paths in found.items()}

    def __get_phandle_array(self, name):
        path = os.path.join(DTSystem.INFIX, name)
        if not os.path.exists(path):
            return ()

        with open(path, "rb") as f:
            data = f.read()
        elems = len(data) // struct.calcsize(">L")
        return struct.unpack(">" + elems * "L", data)

    def devices_from_ph(self, ph):
        return self.devs.get(ph, [])

    def into_vpd(self, dev):
        def parse():
            if not dev.available():
                return {}

            try:
                with open(dev.attrpath("nvmem"), "rb", 0) as f:
                    data = onieprom.from_tlv(f)
            except:
                data = {}

            return data

        self.vpdseq += 1
        return {
            "board": dev.dtstr("infix,board", f"UNKNOWN{self.vpdseq}"),
            "available": dev.available(),
            "trusted": dev.hasdtattr("infix,trusted"),
            "data": parse(),
        }

    def infix_usb_devices(self, out):
        def all_ports_hardwired(root):
            types = []
            for intf in os.listdir(root):
                if not intf.endswith("-0:1.0"):
                    continue
                for port in os.listdir(os.path.join(root, intf)):
                    if not port.startswith("usb") or "-port" not in port:
                        continue
                    try:
                        with open(os.path.join(root, intf, port,
                                               "connect_type")) as f:
                            types.append(f.read().strip())
                    except OSError:
                        pass
            return bool(types) and all(t == "hardwired" for t in types)

        names = self.infix.str_array("usb-port-names", ())
        phs = self.__get_phandle_array("usb-ports")
        data = dict(zip(names, phs))
        if data != {}:
            out["usb-ports"] = []

        for name, ph in data.items():
            paths = []
            for dev in self.devices_from_ph(ph):
                # Filter to only USB bus devices (usbN) that have authorized_default
                # This avoids duplicate entries for platform devices and hub interfaces
                if not dev.hasattr("authorized_default"):
                    continue

                # Convert platform path to /sys/bus/usb/devices/usbN path
                # by finding the matching symlink in /sys/bus/usb/devices/
                usb_path = dev.syspath
                try:
                    real_device = os.path.realpath(dev.syspath)
                    usb_bus_dir = "/sys/bus/usb/devices"
                    if os.path.exists(usb_bus_dir):
                        for entry in os.listdir(usb_bus_dir):
                            if not entry.startswith("usb"):
                                continue
                            candidate = os.path.join(usb_bus_dir, entry)
                            if os.path.realpath(candidate) == real_device:
                                usb_path = candidate
                                break
                except:
                    pass  # Fall back to original path if resolution fails

                # A root hub with only hard-wired ports, e.g. an onboard NIC,
                # has nothing for the user to plug in
                if all_ports_hardwired(usb_path):
                    continue

                if usb_path not in paths:
                    paths.append(usb_path)

            # One port per name, a USB 3 controller has a root hub per speed
            if paths:
                out["usb-ports"].append({"name": name, "paths": sorted(paths)})

    def infix_devices(self, kind):
        phs = self.__get_phandle_array(kind)
        return [[d for d in self.devices_from_ph(ph)] for ph in phs]

    def infix_vpds(self):
        flat_devices = [device for sublist in self.infix_devices("vpds") for device in sublist]
        return [self.into_vpd(device) for device in flat_devices]

    def vendor_name(self):
        """Extract vendor name from devicetree compatible property"""
        compatible = self.base.str_array("compatible")
        if not compatible or len(compatible) == 0:
            return None

        # Map of common devicetree vendor prefixes to proper names
        vendor_map = {
            "raspberrypi": "Raspberry Pi Foundation",
            "brcm": "Broadcom Inc.",
            "marvell": "Marvell Technology, Inc.",
            "fsl": "NXP Semiconductors N.V.",
            "nxp": "NXP Semiconductors N.V.",
            "ti": "Texas Instruments Inc.",
            "qcom": "Qualcomm Inc.",
            "rockchip": "Rockchip Electronics Co., Ltd.",
            "amlogic": "Amlogic Inc.",
            "allwinner": "Allwinner Technology Co., Ltd.",
            "mediatek": "MediaTek Inc.",
            "st": "STMicroelectronics N.V.",
            "xlnx": "Xilinx, Inc.",
            "intel": "Intel Corporation",
            "amd": "Advanced Micro Devices, Inc.",
            "nvidia": "NVIDIA Corporation",
            "bananapi": "SinoVoip Co., Ltd.",
            "sinovoip": "SinoVoip Co., Ltd.",
            "friendlyarm": "FriendlyElec",
            "friendlyelec": "FriendlyElec",
            "microchip": "Microchip Technology Inc.",
            "atmel": "Microchip Technology Inc.",
        }

        # Get the first (most specific) compatible string
        compat = compatible[0]

        # Extract vendor prefix (part before comma)
        if ',' in compat:
            prefix = compat.split(',')[0].lower()
            # Return mapped name or capitalized prefix
            return vendor_map.get(prefix, prefix.capitalize())

        return None


class Device:
    def __init__(self, ph, dtpath, syspath):
        self.ph, self.dtpath, self.syspath = ph, dtpath, syspath

    def available(self):
        return self.syspath is not None

    def __getitem__(self, attr):
        return self.attr(attr).decode("utf-8").strip("\0")

    def __setitem__(self, attr, value):
        return self.attr(attr, val=value.encode("utf-8"))

    def attrpath(self, attr):
        return os.path.join(self.syspath, attr)

    def hasattr(self, attr):
        return os.path.exists(self.attrpath(attr))

    def attr(self, attr, default=None, val=None):
        if not self.hasattr(attr):
            return default if val is None else False

        if val:
            with open(self.attrpath(attr), "wb") as f:
                f.write(val)
            return True

        with open(self.attrpath(attr), "rb") as f:
            data = f.read()
        return data

    def str(self, attr, default=None):
        val = self.attr(attr)
        return val.decode("utf-8").strip("\0") if val else default

    def str_array(self, attr, default=None):
        val = self.attr(attr)
        return val.decode("utf-8").strip("\0").split("\0") if val else default

    def dtattrpath(self, attr):
        return os.path.join(self.dtpath, attr)

    def hasdtattr(self, attr):
        return os.path.exists(self.dtattrpath(attr))

    def dtattr(self, attr, default=None):
        if not self.hasdtattr(attr):
            return default

        with open(self.dtattrpath(attr), "rb") as f:
            data = f.read()
        return data

    def dtstr(self, attr, default=None):
        val = self.dtattr(attr)
        return val.decode("utf-8").strip("\0") if val else default


def probe_dtsystem(out):
    """Probe DTS based system, expects a VPD in ONIE PROM format."""
    dtsys = DTSystem()
    vpds = dtsys.infix_vpds()

    model = dtsys.base.str("model")
    if model:
        out["product-name"] = model

    # Try devicetree-based USB discovery first, fallback to generic
    dtsys.infix_usb_devices(out)
    if "usb-ports" not in out or not out["usb-ports"]:
        generic_usb_ports(out)

    out["compatible"] = dtsys.base.str_array("compatible")

    # Extract vendor from compatible string if not already set
    if not out["vendor"]:
        vendor = dtsys.vendor_name()
        if vendor:
            out["vendor"] = vendor

    staticpw = dtsys.infix.str("factory-password-hash")
    if not out["factory-password-hash"]:
        out["factory-password-hash"] = staticpw

    vpd_inject(out, vpds)

    # Fallback to devicetree serial-number if VPD doesn't provide one
    if not out["serial-number"]:
        serial = dtsys.base.str("serial-number")
        if serial:
            out["serial-number"] = serial

    # Fallback to interface MAC if VPD doesn't provide one (e.g., SBCs)
    if not out["mac-address"]:
        out["mac-address"] = fallback_base_mac()

    return 0
