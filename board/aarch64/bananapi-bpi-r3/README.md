# Banana Pi BPI-R3 / BPI-R3 Mini

<img src="bananapi-bpi-r3.webp" alt="The board" width=800 padding=10>

## Overview

The Banana Pi BPI-R3 and BPI-R3 Mini are high-performance networking
boards with full Infix support for all enabled features including
Ethernet, Wi-Fi, and SFP interfaces.

Both boards share the same SoC and most peripherals.  The key
differences are:

| Feature         | BPI-R3             | BPI-R3 Mini             |
|-----------------|--------------------|-------------------------|
| Ethernet switch | Yes (4x LAN + WAN) | No (WAN/LAN ports only) |
| SD card slot    | Yes                | No                      |

### Hardware Features

- MediaTek MT7986 ARM Cortex-A53 quad-core processor @ 2.0 GHz
- 2 GB DDR4 RAM
- 8 GB eMMC storage
- microSD card slot (BPI-R3 only)
- 5x Gigabit Ethernet ports with switch core (BPI-R3 only)
- 2x SFP cages for fiber connectivity (1G/2.5G) (BPI-R3 only)
- Dual-band Wi-Fi (2.4 GHz + 5 GHz)
- USB 3.0 port
- Mini PCIe slot

### Buttons

| Board       | Button | Function          |
|-------------|--------|-------------------|
| BPI-R3      | WPS    | Reboot the device |
| BPI-R3      | RST    | Not used          |
| BPI-R3 Mini | RST    | Reboot the device |

On the BPI-R3 the RST button shares its signal with the M.2 slot, so it
cannot be used while the slot is enabled.  Press the WPS button to
reboot the device.

### Default Network Configuration

Infix comes preconfigured with:

- **LAN ports** (lan1-lan4): Bridged for internal networking (BPI-R3 only)
- **WAN port**: DHCP client enabled for internet connectivity
- **SFP ports** (sfp1, sfp2): Available for configuration (BPI-R3 only)
- **Wi-Fi interfaces** (wifi0, wifi1): Available for configuration

## Getting Started

### BPI-R3: Quick Start with SD Card

The easiest way to get started with the BPI-R3 is using an SD card:

> [!NOTE]
> SD card boot works but we have observed stability issues. For production
> use or long-term reliability, we recommend installing to eMMC (see below).

1. **Download the SD card image:** [infix-bpi-r3-sdcard.img][2]
2. **Flash the image to an SD card:** see [this guide][0]
3. **Set boot switches:**
   - Set DIP switches to **0000** (SD card boot mode)
   - Switch positions are on the underside of the board near the SD slot
4. **Boot the board:**
   - Insert the SD card
   - Connect power
   - Connect to LAN port or console (115200 8N1)
   - Default login: `admin` / `admin`

### BPI-R3 Mini: Getting Started

The BPI-R3 Mini does not have an SD card slot, so you must install
directly to eMMC.  See [Installing to eMMC — BPI-R3
Mini](#bpi-r3-mini) below.

### Boot Switch Reference

The BPI-R3 has a 4-position DIP switch that controls boot media:

<img align="right" src="bootstrap-switch.webp" alt="DIP switches" width=200 padding=10>

| ABCD | Mode     | Description                           |
|------|----------|---------------------------------------|
| 0000 | SD card  | Boot from microSD card                |
| 0101 | SPI NAND | Boot from SPI NAND (advanced users)   |
| 1001 | eMMC     | Boot from internal eMMC (recommended) |

> [!NOTE]
> Switch position is read from left to right: "0" = OFF, "1" = ON.
> When the DIP switch is in the "UP" position it is OFF(0).

## Installing to eMMC

For production deployments or better performance, you can install Infix
to the internal eMMC storage.

> [!IMPORTANT]
> While Infix boots on both SD card and eMMC on the BPI-R3, we have
> observed stability issues with SD cards on this platform. **eMMC is
> recommended** for reliable operation.

### Prerequisites

- FTDI USB-to-serial cable (3.3V) for console access
- USB flash drive (FAT32 formatted)
- microSD card with Infix, for initial boot (BPI-R3 only)
- Downloaded files (see below)

### Required Files

Download and place these files on a FAT32-formatted USB drive:

1. **Infix eMMC image:**
   - [infix-bpi-r3-emmc.img][3] (Complete system image)
2. **eMMC bootloader** (extracted from):
   - [bananapi-bpi-r3-emmc-boot-2025.01-latest.tar.gz][4]
   - Extract `bl2.img` from the tarball to your USB drive
3. **Intermediate NAND bootloader** (BPI-R3 only, from Frank-W's U-Boot):
   - [bpi-r3_spim-nand_bl2.img][5] (BL2 loader)
   - [bpi-r3_spim-nand_fip.bin][6] (FIP image)

> [!WARNING]
> The following process involves multiple boot mode changes.  Take your
> time and verify each step carefully.

### BPI-R3

#### Step 1: Boot from SD card

1. Set boot switches to **0000** (SD card mode)
2. Insert SD card with Infix
3. Power on and break into U-Boot (press Ctrl-C during boot)

#### Step 2: Flash intermediate NAND bootloader

This step installs a temporary bootloader to NAND that will help us
flash the eMMC. From the U-Boot prompt:

```
usb start
mtd erase spi-nand0
fatload usb 0:1 0x50000000 bpi-r3_spim-nand_bl2.img
mtd write spi-nand0 0x50000000 0x0 0x100000
fatload usb 0:1 0x50000000 bpi-r3_spim-nand_fip.bin
mtd write spi-nand0 0x50000000 0x380000 0x200000
```

#### Step 3: Boot from NAND

1. Power off the board
2. Set boot switches to **1010** (NAND mode)
3. Power on - you should boot into U-Boot again

#### Step 4: Write Infix image to eMMC

From the U-Boot prompt:

```
usb start
fatload usb 0:1 0x50000000 infix-bpi-r3-emmc.img
setexpr blocks ${filesize} / 0x200
mmc dev 0
mmc write 0x50000000 0x0 ${blocks}
```

This writes the complete Infix system (partitions, rootfs, etc.) to eMMC.

#### Step 5: Configure eMMC boot

Now configure the eMMC boot partition and write the bootloader:

```
mmc partconf 0 1 1 1
mmc erase 0x0 0x400
fatload usb 0:1 0x50000000 bl2.img
mmc write 0x50000000 0x0 0x400
mmc partconf 0 1 1 0
```

#### Step 6: Boot from eMMC

1. Power off the board
2. Set boot switches to **0110** (eMMC mode)
3. Remove SD card (optional, but recommended to verify eMMC boot)
4. Power on

Your BPI-R3 should now boot Infix from internal eMMC storage!

### BPI-R3 Mini

The BPI-R3 Mini does not have an SD card slot, so you have to go
through the factory-installed Linux (OpenWRT) to flash the Infix
bootloader and OS to eMMC.

#### Step 1: Boot from NAND (factory default)

<img src="r3mini_nandboot2.png" alt="BPI-R3 Mini NAND boot switch position" width=400>

1. Ensure boot switches are set to NAND mode (factory default)
2. Place `infix-bpi-r3-emmc.img` and `bl2.img` on a USB drive
3. Power on and boot into Linux
4. Mount the USB drive to `/mnt`

#### Step 2: Flash Infix to eMMC

From the Linux shell:

```
echo 0 > /proc/sys/kernel/printk
dd if=/mnt/infix-bpi-r3-emmc.img of=/dev/mmcblk0
echo 0 > /sys/block/mmcblk0boot0/force_ro
dd if=/mnt/bl2.img of=/dev/mmcblk0boot0
sync
```

#### Step 3: Boot from eMMC

<img src="r3mini_emmcboot.png" alt="BPI-R3 Mini eMMC boot switch position" width=400>

1. Power off the board
2. Set boot switches to eMMC mode (see image above)
3. Power on

## Giving the Board a Permanent MAC Address

The BPI-R3 family has no EEPROM with a factory-programmed MAC address.
Out of the box every Ethernet port therefore gets a random address on
each boot, and the hostname, which is derived from the base address,
changes with it.  Worse, both Wi-Fi radios carry the same MediaTek
default address on every board, so two boards cannot even connect to
each other over Wi-Fi: a client refuses to authenticate to an access
point that has its own address.

Store a product record as `/mnt/aux/vpd.bin`, from the Infix shell,
and the board keeps that identity across reboots and upgrades:

```
echo '{"mac-address":"02:00:00:ba:01:00","serial-number":"banana1","vendor":"SinoVoip Co., Ltd.","product-name":"BPI-R3"}' \
  | onieprom -e > /mnt/aux/vpd.bin
```

Give each board its own base address and serial number, then reboot.
The base address becomes the hostname suffix, each wired port gets a
fixed offset from the base, and the Wi-Fi interfaces get addresses
derived from it.  With the record above the board is named
`bpi-ba-01-00`, `lan1` is `02:00:00:ba:01:02`, `wan` is
`02:00:00:ba:01:08` and `wifi0` is `06:00:00:ba:01:00`.  A port goes
back to this address when a custom MAC address is removed from it.

A locally administered address like `02:xx:xx:xx:xx:xx` is fine for a
lab.  For boards that will share a network with other equipment, use a
range you own.  Remove the file to return to random addresses.  See
[Vital Product Data](../../../doc/vpd.md#vpd-file-on-the-aux-partition)
for the record format and what else it can carry.

## Troubleshooting

### Board won't boot

- Verify boot switch positions (check twice!)
- Ensure power supply provides adequate current (12V/2A recommended)
- Try booting from SD card with switches at **0000** (BPI-R3 only)

### Can't break into U-Boot

- Ensure serial console is connected properly (115200 8N1, 3.3V)
- Press Ctrl-C immediately when you see boot messages
- Try power cycling and pressing Ctrl-C repeatedly

### No Wi-Fi with the serial console attached

Some USB-to-serial adapters keep the Wi-Fi from starting when they are
connected to the debug UART during power-on.  Both radios are then
missing and the kernel log shows:

```
mt798x-wmac 18000000.wifi: Message 00000002 (seq 9) timeout
mt798x-wmac 18000000.wifi: Failed to start WA firmware
mt798x-wmac: probe of 18000000.wifi failed with error -110
```

The TX pin of the debug UART is also a boot strapping pin and must
stay low during power-on, see *Wifi & Serial cable* in the [Banana Pi
getting started guide][10].

- Check that the adapter is set to 3.3V.  Many have a jumper for 5V
  or 3.3V, and an adapter left at 5V is known to cause this
- Avoid PL2303 based adapters, Banana Pi lists them as not working.
  CP2102, CH340 and FTDI adapters are listed as working
- Unplug the serial adapter from the board and power cycle to confirm
  that the adapter is the cause

See the [Banana Pi forum thread][9] for other reports.

### eMMC boot fails after installation

- Boot from NAND (**1010**) and verify eMMC image was written
- Check USB drive contents - ensure all files are present
- Re-run the eMMC boot configuration step

### Reverting to SD card (BPI-R3 only)

Simply set boot switches back to **0000** and boot from SD card. The
eMMC installation does not affect SD card functionality.

## Additional Resources

- [Infix Documentation][1]
- [Official BPI-R3 Wiki][7]
- [Release Downloads][8]

## Building Custom Images

See the main Infix documentation for building from source. To build both
SD card and eMMC images locally:

```bash
# Build bootloaders for both SD and eMMC
make bananapi-bpi-r3-sd-boot
make bananapi-bpi-r3-emmc-boot

# Build main system
make aarch64

# Create SD card image
./utils/mkimage.sh -od bananapi-bpi-r3

# Create eMMC image
./utils/mkimage.sh -odt emmc bananapi-bpi-r3
```

[0]: https://www.kernelkit.org/posts/flashing-sdcard/
[1]: https://www.kernelkit.org/infix/latest/
[2]: https://github.com/kernelkit/infix/releases/download/latest-boot/infix-bpi-r3-sdcard.img
[3]: https://github.com/kernelkit/infix/releases/download/latest-boot/infix-bpi-r3-emmc.img
[4]: https://github.com/kernelkit/infix/releases/download/latest-boot/bananapi-bpi-r3-emmc-boot-2025.01-latest.tar.gz
[5]: https://github.com/frank-w/u-boot/releases/download/CI-BUILD-2025-10-bpi-2025.10-2025-10-13_1032/bpi-r3_spim-nand_bl2.img
[6]: https://github.com/frank-w/u-boot/releases/download/CI-BUILD-2025-10-bpi-2025.10-2025-10-13_1032/bpi-r3_spim-nand_fip.bin
[7]: https://docs.banana-pi.org/en/BPI-R3/BananaPi_BPI-R3
[8]: https://github.com/kernelkit/infix/releases/tag/latest-boot
[9]: https://forum.banana-pi.org/t/bpi-r3-failed-to-start-wa-firmware/17025
[10]: https://docs.banana-pi.org/en/BPI-R3/GettingStarted_BPI-R3
