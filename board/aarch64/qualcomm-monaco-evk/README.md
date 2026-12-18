# Qualcomm Monaco EVK

## Overview

The Monaco EVK, sold as the Dragonwing IQ-8275 EVK, is an evaluation
kit for the Qualcomm QCS8300 SoC.

### Hardware Features

- Qualcomm QCS8300, 4x Cortex-A78C and 4x Cortex-A55
- 12 GB LPDDR5 RAM
- 128 GB UFS storage
- microSD card slot
- 2.5 Gbps Ethernet, QCA8081 PHY
- 2x USB Type-C, 1x micro-USB
- PCIe and M.2 E-key slots

## Building

Infix boots on this board as an EFI payload, started by the UEFI
firmware that Qualcomm ships on it.  This needs DDI images, and since
the UFS uses 4096 byte sectors, they must be generated for that sector
size.  Both are selected with [configuration snippets][snippets] on top
of one of the aarch64 defconfigs:

```sh
make aarch64_defconfig apply-aarch64-ddi apply-ddi-4k
make
```

The disk image to write to the board is `output/images/infix-aarch64.disk`.

## Installing to UFS

The image is written over USB with [QDL][qdl], with the board in
Emergency Download (EDL) mode.  Use a version of QDL with support for
[raw writes][raw-io].

The UFS must already be provisioned and hold Qualcomm's boot firmware,
which is the state the board is delivered in.  Infix only replaces the
contents of LUN 0; the firmware on the other LUNs is left as it is.
See Qualcomm's [flashing guide][flash] if the board needs to be
provisioned, or restored to its factory state.

1. Get the Firehose programmer for the board, `prog_firehose_ddr.elf`.
   It is part of Qualcomm's software release for the IQ-8275 EVK

2. Allow your user to access the board in EDL mode:

   ```sh
   echo 'SUBSYSTEMS=="usb", ATTRS{idVendor}=="05c6", ATTRS{idProduct}=="9008", MODE="0664", GROUP="plugdev"' \
       | sudo tee /etc/udev/rules.d/51-qcom-usb.rules
   sudo systemctl restart udev
   ```

3. With the board powered off, turn on DIP switch SW2-3 and connect
   the USB0 Type-C port to your PC

4. Power on the board and check that it shows up in EDL mode:

   ```sh
   $ lsusb -d 05c6:9008
   Bus 002 Device 014: ID 05c6:9008 Qualcomm, Inc. Gobi Wireless Modem (QDL mode)
   ```

5. Write the image to LUN 0:

   ```sh
   qdl --storage ufs prog_firehose_ddr.elf write 0 output/images/infix-aarch64.disk
   ```

6. Power off the board, turn DIP switch SW2-3 off again, and power on
7. Log in as `admin`, password `admin`

On the first boot, Infix expands its storage to fill the UFS.

## Platform Notes

### Pointer Authentication

The Cortex-A78C cores support pointer authentication, the Cortex-A55
cores do not.  Linux refuses to start cores that lack a feature the
boot core has enabled, so Infix boots with `arm64.nopauth` on this
board to get all eight cores online.

### Ethernet Speed

The link between the SoC and the Ethernet PHY runs in SGMII mode,
which limits the port to 1 Gbps.

[snippets]: ../../../doc/developers-guide.md#configuration-snippets
[qdl]:      https://github.com/linux-msm/qdl
[raw-io]:   https://github.com/linux-msm/qdl/blob/master/docs/raw-io.md
[flash]:    https://dragonwingdocs.qualcomm.com/Linux/devices/iq8275-evk/update-software/flash-over-qli
