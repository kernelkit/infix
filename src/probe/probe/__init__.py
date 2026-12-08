"""System probe, see 00-probe.  Each step is a module of its own."""

import json
import os
import shutil
import sys

from .dmi import DMISystem, probe_dmisystem
from .dt import DTSystem, probe_dtsystem
from .modem import probe_modems
from .ptp import probe_ptp_capabilities
from .qemu import QEMUSystem, probe_qemusystem
from .wifi import probe_wifi_radios

SYSTEM_JSON = "/run/system.json"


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

    if os.path.exists(QEMUSystem.REV):
        err = probe_qemusystem(out)
    elif os.path.exists(DMISystem.BASE):
        err = probe_dmisystem(out)
    elif os.path.exists(DTSystem.BASE):
        err = probe_dtsystem(out)
    else:
        return 1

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
        json.dump(out, f)
    shutil.chown(SYSTEM_JSON, user="root", group="wheel")
    return err
