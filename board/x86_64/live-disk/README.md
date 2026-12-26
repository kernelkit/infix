# Live Disk

Run the x86_64 image from a USB stick on a regular PC or laptop.  The
internal disk of the computer is not used.

For now this is only intended for booting from USB, not for installing on
the internal disk.

## Building

    make x86_64_defconfig
    make

The *Live disk* board is enabled in `x86_64_defconfig`, but not in
`x86_64_minimal_defconfig`.

## Writing the USB Stick

This erases the stick.  Use its name in `/dev/disk/by-id/`, the one
without a `-part` suffix, `/dev/sdX` may change when it is reconnected:

    ls /dev/disk/by-id/ | grep usb
    sudo dd if=output/images/infix-x86_64.disk of=/dev/disk/by-id/usb-NAME \
        bs=4M conv=fsync,nocreat status=progress

## Booting

The computer must boot using UEFI, with Secure Boot disabled.  Select
the USB stick in the boot menu of the firmware.

If the computer also has Windows with BitLocker, have the recovery key at
hand before disabling Secure Boot.  Windows may ask for it at next start.

The first boot expands the image to fill the stick.  The configuration
is stored on the stick and survives a reboot.

Log in as `admin` with password `admin`, and change the password before
connecting the computer to a network you do not trust.

## Network

Most Intel, Qualcomm Atheros, Realtek and MediaTek Wi-Fi cards, common
wired adapters, and USB network adapters are supported.  Intel Wi-Fi 7
cards and Broadcom Wi-Fi are not.  A Wi-Fi radio found on the first boot is
named `radio0`, see the Wi-Fi section of the manual for how to use it.

## Limitations

- USB devices other than the stick are locked until the configuration
  has been loaded.  A USB network adapter is therefore not part of the
  default configuration, add it as an Ethernet interface, e.g., `eth0`
- If a configured network adapter is missing at boot, the system waits
  40 seconds for it and then starts in *Fail Secure Mode*
- Only upgrade with bundles built with *Live disk* enabled, others can
  not boot from USB
