# Banana Pi BPI-R4 / BPI-R4-2g5 / BPI-R4P

<img src="banana_pi_bpi-r4_poe.jpg" alt="The board" width=800 padding=10>

## Overview

The Banana Pi BPI-R4 is a high-performance networking board built around the
MediaTek MT7988A SoC (Filogic 880).  It is a successor to the BPI-R3 and
represents a significant step up: the CPU switches from in-order Cortex-A53
cores to out-of-order Cortex-A73 cores, and the MT7531 switch is now part of
the SOC. The base model comes with two SFP+ cages supporting 1.25/2.5/5/10
Gbps, and the R4P model comes with one SFP+ cage and one 2.5 Gbps RJ45 jack,
which with an optional PoE board means the board can act as PD.  Unlike the
BPi-R3, however, there is no on-board Wi-Fi support, that requires an external
tri-band Wi-Fi 7 (IEEE 802.11be) card.

### Variants

| **Feature**      | **BPI-R4**       | **BPI-R4-2g5**    | **BPI-R4P**               |
|------------------|------------------|-------------------|---------------------------|
| 1G switch ports  | wan, lan1–lan3   | lan0–lan3         | lan0–lan3                 |
| 2.5G RJ45 (WAN)  | —                | wan               | wan (PoE input)           |
| SFP+ port(s)     | sfp1, sfp2 (10G) | sfp1 (10G)        | sfp1 (10G)                |
| Linux DT         | bpi-r4           | bpi-r4-2g5        | bpi-r4-2g5 (same)         |

On the standard BPI-R4 the four 1G switch ports are labeled `wan`, `lan1`, `lan2`,
and `lan3`.  On the R4-2g5 and R4P, the port that would otherwise be `wan` on the
switch is relabeled `lan0` via a device tree overlay, since the actual WAN port on
those variants is the dedicated 2.5G internal PHY on the separate RJ45 jack.

The BPI-R4P is mechanically and electrically identical to the BPI-R4-2g5
with an additional PoE daughterboard header.  From a Linux kernel and
Infix perspective the two boards are treated identically.

### SoC: MediaTek MT7988A vs MT7986 (BPI-R3)

The MT7988A (Filogic 880) and MT7986 (Filogic 820) may look similar from
their part numbers, but they are built on entirely different silicon with
distinct system architectures:

| **Aspect**       | **MT7988A (BPI-R4)**     | **MT7986 (BPI-R3)**       |
|------------------|--------------------------|---------------------------|
| CPU cores        | 4x Cortex-A73 @ 1.8 GHz  | 4x Cortex-A53 @ 2.0 GHz   |
| CPU architecture | ARMv8-A, out-of-order    | ARMv8-A, in-order         |
| Internal switch  | 1 Gbps per port          | 1 Gbps per port           |
| Uplinks          | USXGMII (native 10 Gbps) | USXGMII (native 2.5 Gbps) |
| Wi-Fi            | MT7996E PCIe module      | MT7915E (built-in)        |
| Wi-Fi standard   | Wi-Fi 7 (802.11be)       | Wi-Fi 6 (802.11ax)        |
| Wi-Fi bands      | 2.4 / 5 / 6 GHz          | 2.4 / 5 GHz               |
| Hardware crypto  | EIP-197 NPU              | EIP-93                    |
| PCIe slots       | 4 (2x mPCIe, 2x M.2)     | 1 mPCIe                   |
| Boot ROM offset  | Sector 1024 (0x80000)    | Sector 1024 (0x80000)     |

### Hardware Features

- **SoC:** MediaTek MT7988A (Filogic 880)
- **CPU:** Quad-core ARM Cortex-A73, up to 1.8 GHz
- **RAM:** 4 GB DDR4
- **Storage:** 8 GB eMMC, microSD card slot, SPI NAND flash
- **Ethernet switch:** 4-port 1 GbE (10/100/1000) internal DSA switch
- **SFP+ ports:** 2x 10 Gbps USXGMII (standard R4) or 1x SFP+ (R4-2g5/R4P)
- **Wi-Fi:** optional MediaTek MT7996E PCIe module — tri-band Wi-Fi 7 (2.4/5/6 GHz)
- **USB:** 1x USB 3.0 (xHCI)
- **PCIe:** 2x mPCIe (SIM2/SIM3), 1x M.2 Key-B (SIM1), 1x M.2 Key-M (SSD)
- **RTC:** PCF8563 on I2C
- **Fan:** PWM-controlled cooling with thermal management
- **Console:** UART at 115200 8N1 (3.3 V, USB-to-serial adapter required)

### Default Network Configuration

Infix ships with the following factory defaults.

**Standard BPI-R4:**

- **LAN bridge** (`br0`, 192.168.0.1/24): `lan1`, `lan2`, `lan3` (1G switch ports)
- **WAN port** (`wan`): DHCP client, used for internet uplink (1G switch port)
- **SFP+ ports** (`sfp1`, `sfp2`): Present but unconfigured

**BPI-R4-2g5 and BPI-R4P:**

- **LAN bridge** (`br0`, 192.168.0.1/24): `lan0`, `lan1`, `lan2`, `lan3` (1G switch ports)
- **WAN port** (`wan`): DHCP client, used for internet uplink (2.5G internal PHY)
- **SFP+ port** (`sfp1`): Present but unconfigured

> [!NOTE]
> If an optional Wi-Fi 7 (MT7996E) PCIe card is installed, the radio interfaces
> are bridged into the LAN as access points.  Wi-Fi is not included with the board
> and is not part of the factory default configuration.

### Wi-Fi Cards Without an EEPROM

Some mPCIe Wi-Fi cards, e.g., the BPI-MT7615, ship with an unprogrammed
EEPROM.  The card then comes up with a random MAC address and, for an
MT7615D, with one radio instead of one per band:

```
mt7615e 0001:01:00.0: Invalid MAC address, using random address 06:0e:56:91:b5:19
```

Such a card can be given an EEPROM image as `/mnt/aux/wifi-eeprom.bin`,
which the boot loader hands to the Wi-Fi driver.  This requires:

- The card in mPCIe slot CN14, the slot next to SIM3
- A boot loader from v26.10.0 or later
- An image of at most 20 KiB

For an MT7615 card, start from the EEPROM the driver uses today:

```
admin@bpi:~$ sudo cat /sys/kernel/debug/ieee80211/radio0/mt76/eeprom > wifi-eeprom.bin
```

On a PC, set a MAC address and, for an MT7615D, both bands with the
`utils/mt7615-eeprom.sh` script from the source tree:

```
$ utils/mt7615-eeprom.sh -b dbdc -m 02:00:00:76:15:00 wifi-eeprom.bin
chip-id : 0x7615
mac     : 02:00:00:76:15:00
band    : dbdc
```

Copy the image back to the board as `/mnt/aux/wifi-eeprom.bin` and
reboot.  Removing the file returns the card to its own EEPROM at the
next boot.  The image holds no more calibration data than the card
has without it, so range and throughput can be lower than with a
factory programmed EEPROM.

On other boards, an MT7615D gets both radios with the `force_dbdc`
option of the `mt7615_common` kernel module.

## SIM Card Installation

The BPI-R4 has three SIM holders, one per PCIe slot:

| Slot     | PCIe socket | Typical use              |
|----------|-------------|--------------------------|
| **SIM1** | M.2 Key-B   | 4G/5G WWAN modem         |
| **SIM2** | mPCIe #1    | Cellular or other modem  |
| **SIM3** | mPCIe #2    | Cellular or other modem  |

All three take **nano-SIM (4FF)** cards.

> [!NOTE]
> The official Banana Pi pages show an older board revision with a sliding
> "sled" holder.  Newer boards ship with a fixed friction-fit holder instead:
> there is no lid to lift and no spring eject.  The [closest matching photo on
> bananapi.org][15] shows the current mechanism.

### Inserting a SIM

1. Orient the card with the gold contacts facing the PCB (printed
   side up) and the cut corner pointing toward the M.2/mPCIe socket,
   which on this board is also toward the outer edge.  The silkscreen
   next to each holder shows the same outline.
2. Push the SIM straight in until it is fully seated.  There is no
   click and the holder is not spring-loaded, so press firmly until
   the contacts engage and the rear edge of the card sits flush with
   the holder.
3. A SIM that still protrudes is not fully inserted; push again.

### Removing a SIM

The friction grip on these holders is tight.  Gently pry the card out
with a fingernail or a thin plastic spudger.  Avoid metal tweezers
near the contacts.  Removing the front panel of the metal case is
absolutely necessary to access the SIM holder.

For software configuration once the modem is recognised, see the
[Cellular Modem User's Guide][16].

## Getting Started

<img align="right" src="console-header.png" alt="Console header pins" width=200 padding=10>

### Quick Start with SD Card

1. **Download the SD card image:** [infix-bpi-r4-sdcard.img][2]
2. **Flash the image to an SD card:** see [this guide][0]
3. **Set boot switches to SD card mode** (see Boot Switch Reference below)
4. **Insert the SD card, connect power and a serial console (115200 8N1)**
5. Default login: `admin` / `admin`

### Boot Switch Reference

<img align="right" src="bootstrap-sw3.png" alt="DIP switches" width=140 padding=10>

The BPI-R4 has a 2-position DIP switch (SW3) that selects the boot media.
Switch positions are printed on the board near the SD card slot.

| A   | B   | Boot media (SW3) |
|-----|-----|------------------|
| OFF | ON  | SPI NAND         |
| ON  | OFF | eMMC             |
| ON  | ON  | SD card          |

> [!NOTE]
> "OFF" = switch in the UP position = logical 0.

## Installing to eMMC

For production use or better reliability, install Infix to the internal
eMMC storage.

> [!IMPORTANT]
> The MT7988A has a single MMC controller that can only operate in one mode
> (SD or eMMC) per boot session.  The SD card U-Boot cannot switch to eMMC
> mode mid-session, so an intermediate NAND bootloader step is required to
> write the eMMC — the same approach as BPi-R3.
>
> The MT7988A boot chain is: **BROM → BL2 → FIP (BL31 + U-Boot)**.  The FIP
> (Firmware Image Package) bundles ARM Trusted Firmware (BL31) and U-Boot
> together; it is not just a U-Boot binary.  When BL2 runs, it loads the FIP
> from a fixed offset and hands off to BL31, which then jumps into U-Boot.
>
> The factory SPI NAND contains a minimal recovery U-Boot that only supports
> TFTP — it has no USB command.  You cannot use it to load files from a USB
> drive.  Similarly, the factory eMMC ships with a basic OpenWRT image.
> You must first flash a full-featured U-Boot (from Frank-W) to SPI NAND via
> the SD card U-Boot before you can write the eMMC.
>
> This process involves three boot mode changes and multiple flash operations.
> Take your time and verify each step carefully.

### Prerequisites

- USB-to-serial adapter (3.3 V) for console access
- USB flash drive (FAT32 formatted)
- microSD card with Infix SD image, for initial boot
- Downloaded files (see below)

### Required Files

Place these files on a FAT32-formatted USB drive:

1. **Infix eMMC image:** [infix-bpi-r4-emmc.img][3]
2. **eMMC bootloader** (from): [bananapi-bpi-r4-emmc-boot-2026.01-latest.tar.gz][4]
   - Extract `bl2.img` from the tarball to your USB drive
3. **Intermediate NAND bootloader** from Frank-W's U-Boot (for BPI-R4, SPI NAND):
   - [bpi-r4_spim-nand_bl2.img][13] — BL2 first-stage loader
   - [bpi-r4_spim-nand_fip.bin][14] — FIP image (BL31 + U-Boot)

### Step 1: Boot from SD card

1. Set boot switches to **SD card mode** (SW3: A=ON, B=ON)
2. Insert the SD card with the Infix image
3. Power on and break into U-Boot (press Ctrl-C during countdown)

### Step 2: Flash intermediate NAND bootloader

This installs a full-featured U-Boot to SPI NAND so the board can load files
from USB in the next step.  From the SD card U-Boot prompt:

```
usb start
mtd erase spi-nand0
fatload usb 0:1 0x50000000 bpi-r4_spim-nand_bl2.img
mtd write spi-nand0 0x50000000 0x0 0x100000
fatload usb 0:1 0x50000000 bpi-r4_spim-nand_fip.bin
mtd write spi-nand0 0x50000000 0x580000 0x200000
```

### Step 3: Boot from NAND

1. Power off the board
2. Set boot switches to **SPI NAND mode** (SW3: A=OFF, B=ON)
3. Power on — you should boot into U-Boot again

### Step 4: Write Infix image to eMMC

From the U-Boot prompt:

```
usb start
fatload usb 0:1 0x50000000 infix-bpi-r4-emmc.img
setexpr blocks ${filesize} / 0x200
mmc write 0x50000000 0x0 ${blocks}
```

### Step 5: Configure eMMC boot partition

Write the BL2 bootloader to the eMMC boot partition:

```
mmc partconf 0 1 1 1
mmc erase 0x0 0x400
fatload usb 0:1 0x50000000 bl2.img
mmc write 0x50000000 0x0 0x400
mmc partconf 0 1 1 0
```

### Step 6: Boot from eMMC

1. Power off the board
2. Set boot switches to **eMMC mode** (SW3: A=ON, B=OFF)
3. Remove the SD card (optional, recommended to verify eMMC boot)
4. Power on

Your BPI-R4 should now boot Infix from internal eMMC storage.

## Giving the Board a Permanent MAC Address

The BPI-R4 has no EEPROM with a factory-programmed MAC address.  Out of
the box every Ethernet port therefore gets a random address on each
boot, and the hostname, which is derived from the base address, changes
with it.

Store a product record as `/mnt/aux/vpd.bin`, from the shell, and the
board keeps that identity across reboots and upgrades.  This requires a
boot loader from v26.10.0 or later:

```
echo '{"mac-address":"02:00:00:ba:04:00","serial-number":"banana4","vendor":"SinoVoip Co., Ltd.","product-name":"BPI-R4"}' \
  | onieprom -e > /mnt/aux/vpd.bin
```

Give each board its own base address and serial number, then reboot.
The base address becomes the hostname suffix, each wired port gets a
fixed offset from the base, and the Wi-Fi interfaces get addresses
derived from it.  With the record above the board is named
`bpi-ba-04-00`, `lan1` is `02:00:00:ba:04:03`, `sfp1` is
`02:00:00:ba:04:07` and `wifi0` is `06:00:00:ba:04:00`.

| Offset | BPI-R4           | BPI-R4-2g5 and BPI-R4P |
|--------|------------------|------------------------|
| +1     | CPU switch port  | CPU switch port        |
| +2     | `wan`            | `lan0`                 |
| +3..+5 | `lan1`..`lan3`   | `lan1`..`lan3`         |
| +6     | `sfp2`           | `wan`                  |
| +7     | `sfp1`           | `sfp1`                 |

A locally administered address like `02:xx:xx:xx:xx:xx` is fine for a
lab.  For boards that will share a network with other equipment, use a
range you own.  Remove the file to return to random addresses.  See
[Vital Product Data](../../../doc/vpd.md#vpd-file-on-the-aux-partition)
for the record format and what else it can carry.

## Troubleshooting

### Board won't boot

- Verify boot switch positions — double-check against the wiki
- Ensure the power supply provides adequate current (12 V / 3 A recommended)
- Check the serial console output at 115200 8N1

### Can't break into U-Boot

- Connect the serial console before powering on
- Press Ctrl-C immediately when boot messages appear
- Try power cycling and pressing Ctrl-C repeatedly during the countdown

### eMMC boot fails after installation

- Boot from NAND (SW3=ON) and verify the eMMC write completed without errors
- Re-run the `mmc partconf` sequence — a missed step is the most common
  cause of failure
- Use `mmc info` to confirm the eMMC is detected

### No network connectivity

The interface names on BPI-R4 differ from BPI-R3.  Confirm what Linux
has created with `ip link` and compare with the factory configuration:

- `wan`, `lan1`–`lan3`: 1G switch ports (standard R4)
- `wan`, `lan0`–`lan3`: on R4-2g5/R4P, `wan` is the 2.5G internal PHY; `lan0`–`lan3` are 1G switch ports
- `sfp1` (and `sfp2` on standard R4): 10G SFP+ cage(s)

If interface renames look wrong, check `dmesg | grep renamed` and if
you spot any errors, please report as an issue to the Infix tracker
on GitHub.

## Board Variants

### BPI-R4

The base model BPi-R4 ports look like this, the `wan` port is the same physical
switch port as `lan0` on the R4-2g5/R4P, but here it serves as the WAN port in
the factory default configuration.

```
.-.
| |                      .-----.-----.-----.-----.
| |   _______   _______  |     |     |     |     | .---.
| |  |       | |       | |     |     |     |     | |   | .-----.
'-'  '-------' '-------' '-----'-----'-----'-----' '---' '-----'
USB1    sfp1      sfp2     wan  lan1  lan2  lan3   DC12V  PD20V
```

### BPI-R4-2g5 and BPI-R4P

These variants substitute one SFP+ cage for an internal 2.5 Gbps PHY
connected to a standard RJ45 jack.  From a kernel perspective they use
the `mt7988a-bananapi-bpi-r4-2g5` device tree.

The BPI-R4P additionally supports an optional PoE input daughterboard on
the 2.5 Gbps RJ45 port.  The PoE circuitry is passive with respect to
Linux — no special kernel driver is required for basic operation.

For these board variants, the WAN role moves to the dedicated 2.5G internal PHY,
so all four switch ports become LAN ports (`lan0`–`lan3`) instead of three:

```
.-.
| |            .-----.   .-----.-----.-----.-----.
| |   _______  |     |   |     |     |     |     | .---.
| |  |       | |     |   |     |     |     |     | |   | .-----.
'-'  '-------' '-----'   '-----'-----'-----'-----' '---' '-----'
USB1    sfp1     wan      lan0  lan1  lan2  lan3   DC12V  PD20V
```

### Selecting the Board Variant

U-Boot cannot automatically distinguish the standard R4 from the R4-2g5/R4P at
boot time (the on-board EEPROM is not programmed from factory).  Instead, the
variant is read from the persistent U-Boot environment on the `aux` partition,
and you have to set it manually using `fw_setenv` from a UNIX shell:

```bash
# For BPI-R4-2g5 or BPI-R4P (1x SFP+ + 1x 2.5 Gbps RJ45):
sudo fw_setenv BOARD_VARIANT 2g5

# To revert to the standard BPI-R4 (2x SFP+) clear the setting:
sudo fw_setenv BOARD_VARIANT
```

> [!IMPORTANT]
> The change takes effect on the next reboot.  No re-flashing is required, but
> you may want to do a factory reset to activate the changes in your system
> `startup-config`: `sudo factory -y` from shell, or the CLI.

`fw_setenv` writes to the `uboot.env` file on the aux partition.  U-Boot
reads this at every boot (before loading the kernel) and selects the
matching device tree:

| `BOARD_VARIANT` | Device tree loaded                |
|-----------------|-----------------------------------|
| *(unset)*       | `mt7988a-bananapi-bpi-r4.dtb`     |
| `2g5`           | `mt7988a-bananapi-bpi-r4-2g5.dtb` |

## Additional Resources

- [Infix Documentation][1]
- [Official BPI-R4 Page][7]
- [BPI-R4 Forum][8]
- [Frank-W's site][9]
- [Release Downloads][10]
- [Bootloader Builds][11]

## Building Custom Images

```bash
# Build bootloaders for SD and eMMC
make O=x-bpi-r4-sd-boot bananapi-bpi-r4-sd-boot_defconfig && make O=x-bpi-r4-sd-boot
make O=x-bpi-r4-emmc-boot bananapi-bpi-r4-emmc-boot_defconfig && make O=x-bpi-r4-emmc-boot

# Build main system
make O=x-aarch64 aarch64_defconfig && make O=x-aarch64

# Create SD card image
./utils/mkimage.sh -b x-bpi-r4-sd-boot -r x-aarch64 bananapi-bpi-r4

# Create eMMC image
./utils/mkimage.sh -b x-bpi-r4-emmc-boot -r x-aarch64 -t emmc bananapi-bpi-r4
```

With `-d` instead of `-b`, `mkimage.sh` downloads the bootloader from
the latest release.

[0]: https://www.kernelkit.org/posts/flashing-sdcard/
[1]: https://www.kernelkit.org/infix/latest/
[2]: https://github.com/kernelkit/infix/releases/download/latest-boot/infix-bpi-r4-sdcard.img
[3]: https://github.com/kernelkit/infix/releases/download/latest-boot/infix-bpi-r4-emmc.img
[4]: https://github.com/kernelkit/infix/releases/download/latest-boot/bananapi-bpi-r4-emmc-boot-2026.01-latest.tar.gz
[7]: https://docs.banana-pi.org/en/BPI-R4/BananaPi_BPI-R4
[8]: https://forum.banana-pi.org/
[9]: https://wiki.fw-web.de/doku.php?id=en:bpi-r4:start
[10]: https://github.com/kernelkit/infix/releases/tag/latest
[11]: https://github.com/kernelkit/infix/releases/tag/latest-boot
[12]: https://github.com/frank-w/u-boot/releases
[13]: https://github.com/frank-w/u-boot/releases/download/CI-BUILD-2026-01-bpi-2026.01-2026-01-15_2013/bpi-r4_spim-nand_bl2.img
[14]: https://github.com/frank-w/u-boot/releases/download/CI-BUILD-2026-01-bpi-2026.01-2026-01-15_2013/bpi-r4_spim-nand_fip.bin
[15]: https://docs.banana-pi.org/bpi-r4/bpi-r4_4g5g_2.jpg
[16]: https://www.kernelkit.org/infix/latest/modem/
