"""System probe, see 00-probe.  Each step is a module of its own."""

import grp
import json
import os
import sys

from .modem import probe_modems
from .ptp import probe_ptp_capabilities
from .wifi import probe_wifi_radios

SYSTEM_JSON = "/run/system.json"


def probe_system(out):
    if os.path.exists("/sys/firmware/qemu_fw_cfg/rev"):
        from .qemu import probe_qemusystem
        return probe_qemusystem(out)

    if os.path.exists("/sys/class/dmi/id"):
        from .dmi import probe_dmisystem
        return probe_dmisystem(out)

    if os.path.exists("/sys/firmware/devicetree/base"):
        from .dt import probe_dtsystem
        return probe_dtsystem(out)

    return 1


def main():
    out = {
        "vendor": None,
        "product-name": None,
        "product-version": None,
        "part-number": None,
        "serial-number": None,
        "mac-address": None,
        "factory-password-hash": None,
        "vpd": {}
    }

    err = probe_system(out)
    if err:
        return err

    probe_wifi_radios(out)
    probe_ptp_capabilities(out)
    probe_modems(out)

    if not out["factory-password-hash"]:
        sys.stdout.write("\n\n\033[31mCRITICAL BOOTSTRAP ERROR\n" +
                         "NO FACTORY PASSWORD FOUND\033[0m\n\n")
        err = 1

    os.umask(0o337)
    # pylint: disable=invalid-name
    with open(SYSTEM_JSON, "w", encoding="ascii") as f:
        f.write(json.dumps(out))
    os.chown(SYSTEM_JSON, 0, grp.getgrnam("wheel").gr_gid)
    return err
