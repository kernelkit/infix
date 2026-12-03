Netboot HowTo
=============

This document describes how to set up network booting of devices on a
LAN, e.g., when working with an evaluation board or other embedded
system.  The most secure way to do this is with a local LAN between a PC
and the device.

Both bootloaders used by Infix can netboot, see [Boot Procedure][boot]:

- [Barebox](#barebox), on _x86_64_, downloads and boots a [Discoverable
  Disk Image][ddi] (DDI)
- [U-Boot](#u-boot), on _aarch64_, downloads either a script with
  instructions to run, or a `rootfs.itb`

The [network interface](#network-interface-setup) and [DHCP/TFTP
server](#dhcptftp-server-setup) setup is the same for both.

> [!NOTE]
> Instructions in this HowTo assume a Debian based development system,
> e.g., Ubuntu or Linux Mint.


## Network Interface Setup

For two dedicated network interfaces, here `eth2` and `eth3` (ymmv), we
create an old-style interfaces config[^1] with the following content:

```
# /etc/network/interfaces.d/gimli
auto eth2
iface eth2 inet static
        address 192.168.0.1
        netmask 255.255.255.0

auto eth3
iface eth3 inet manual
```

> [!TIP]
> Use configuration file names in `.d/` directories that make sense and
> can easily be remembered.  Here we use the hostname of the PC.


## DHCP/TFTP Server Setup

The examples given here use `dnsmasq`, which provides both DHCP and TFTP
server support.  The same can be achieved with other implementations.

Similar to `interfaces.d`, dnsmasq has an `/etc/dnsmasq.d` directory so
we can use "snippets" instead of modifying `/etc/dnsmasq.conf` directly.
Add a file called `/etc/dnsmasq.d/gimli`.

Initial content:

```
# Remember IP address handed out to BOOTP clients
bootp-dynamic
# Disable check-if-ip-address-is-already-used
no-ping

# Enable TFTP server, use /srv/ftp, same as any FTP server, useful
# when using the same images for system upgrade as for netbooting.
enable-tftp
tftp-root=/srv/ftp
```

> [!CAUTION]
> First of all, make sure you DO NOT accidentally set up dnsmasq so that
> it starts acting as a DHCP server also on your office LAN!  Follow the
> instructions below for more details.

If you have many interfaces used for lab equipment and only one office
LAN interface, then use something like this:

```
# Disable DHCP server on loopback and office LAN (eth0)
except-interface=lo
except-interface=eth0
```

To further lock this down, we only run the DHCP server on each of the
interfaces used for lab equipment, with a dedicated IP range as well:

```
# Currently I have an imx8mp-evk on eth2, so on my system I have a
# symlink bootfile-eth2 -> netboot.scr
interface=eth2
dhcp-range=192.168.0.100,192.168.0.199,1h
dhcp-boot=tag:eth2,bootfile-eth2
```

## Barebox

### Bootfile

Barebox downloads whatever the DHCP server hands out as the boot file,
and boots it as a DDI from RAM.  Point it straight at the DDI of the
build, `${ARTIFACT}.raw`, e.g.:

```
cd /srv/ftp
ln -sf ix/x86_64/infix-x86_64.raw /srv/ftp/bootfile-eth2
```

The image is validated the same way as when booting from disk: with
UEFI _Secure Boot_ enabled, Barebox only boots a DDI whose signature
can be validated by a certificate in the firmware's signature database.
The running system uses the RAUC slot `net.0`, so it knows it came off
the network rather than from a slot.

### Starting a Netboot

The netboot target is disabled by default.  To netboot once, interrupt
the Barebox autoboot from the console and run:

```
barebox@host:/# boot net
```

To make the system netboot on every boot, mark the netboot target
active from a running Infix:

```
root@example:~# rauc status mark-active net.0
```

Should the netboot fail three times in a row, the bootchooser falls
back to the images on disk.  See [Bootloader
Configuration][boot-cfg] for how to change back.

### QEMU

The same scenario can be tried in QEMU, using the scripts in the build's
`images/qemu` directory.  In `make run-menuconfig`, select user mode
networking and *Enable netbooting* to have QEMU's built-in DHCP and
TFTP server hand out the DDI.  Combined with an empty system disk, this
simulates an initial deployment.


## U-Boot

### Bootfile netboot.scr

The bootfile U-Boot retrieves from the TFTP server is a script that
looks like this, `netboot.sh`:

```sh
setenv ramdisk_addr_r 0x58000000
setenv fdt_addr_r     0x50400000

setenv autoboot off
tftp ${fdt_addr_r}     imx8mp-evk/imx8mp-evk.dtb
tftp ${kernel_addr_r}  imx8mp-evk/Image
tftp ${ramdisk_addr_r} imx8mp-evk/rootfs.squashfs

setenv bootargs console=ttymxc1,115200 root=/dev/ram0 brd.rd_size=500000 rauc.slot=net
booti ${kernel_addr_r} ${ramdisk_addr_r}:${filesize} ${fdt_addr_r}
```

U-Boot cannot read script files directly, so we need to wrap it with a
FIT format header, this is done by first converting it on the PC:

```
$ mkimage -T script -d netboot.sh netboot.scr
```

The output is `netboot.scr` which we symlink to above in the dnsmasq
setup step.


### Bootfile rootfs.itb

By default, the U-Boot downloads whatever the DHCP server hands out as
the boot file, so point that straight at a `rootfs.itb`:

```
cd /srv/ftp
ln -sf ix/ev23x71a/rootfs.itb /srv/ftp/bootfile-enp17s0
```

U-Boot validates the image signature, finds the SquashFS inside it, and
boots it as a RAM disk with `rauc.slot=net`, so the running system knows
it came off the network rather than from a slot.

This is also how a device with empty storage comes up on its own.  With
no `aux` partition there is no primary or secondary slot to try, so
`ixpreboot` reports

```
NO BOOTABLE MEDIA FOUND, falling back to netboot
```

and goes straight to DHCP.  A factory fresh board therefore reaches a
running system with nobody at the console.


### Installing to Onboard Storage

A netbooted device is a complete system, so it can install itself.
Build the bootloader and the Infix image separately, then combine them:

```
make <board>-boot_defconfig O=x-boot && make O=x-boot
make <arch>_defconfig && make
utils/mkimage.sh -b x-boot -r output -t emmc <board>
```

A board with more than one bootloader names them by boot media, e.g.
`<board>-emmc-boot`, use `make list-bootloaders` to see them all.

The netbooted system starts from the factory configuration, which does
not necessarily bring up a management interface, so give it an address
first:

```
admin@board:~$ sudo udhcpc -i e29
```

Then stream the image from the PC.  Most of it is empty filesystem, so
compressing it on the way saves a lot of wire time:

```
gzip -c x-boot/images/*-emmc.img \
    | ssh admin@board.local 'gunzip | sudo dd of=/dev/mmcblk0 bs=1M conv=fsync'
```

Nothing on the target is mounted from the medium while netbooted, so the
write is safe.  When it completes the kernel re-reads the partition
table and complains:

```
GPT:Primary header thinks Alt. header is not at the end of the disk.
GPT:Alternate GPT header not at the end of the disk.
GPT: Use GNU Parted to correct GPT errors.
```

That is expected.  The table describes the image, not the medium it
landed on.  The first boot of the installed system moves the backup
header with `sgdisk -e`, grows the last partition to fill the medium, and
resizes the filesystem, in two stages with a reboot in between.


### Netboot with a Vendor U-Boot

The [Novarq Tactical 1000][tactical] ships with a vendor U-Boot that
netboots but has neither `blkmap`, SquashFS support, nor `sysboot`, so it
cannot boot a `rootfs.itb`.  Until the Infix bootloader is installed,
`IX_IMAGE_ITB_BOOT` builds `boot.itb` for it: kernel, rootfs, and every
device tree in the build, one configuration each.  `#boot` is the board
the build was configured for.

```
setenv autoload no
dhcp
setenv serverip <your-tftp-server>

setenv fdt_high 0xffffffffffffffff
setenv initrd_high 0xffffffffffffffff

tftp 0x70000000 boot.itb
fdt addr 0x70000000
fdt get value rdsz /images/rootfs data-size
setexpr rdkb ${rdsz} / 0x400
setenv bootargs "console=ttyAT0,115200 root=/dev/ram0 ro brd.rd_size=0x${rdkb} rauc.slot=net loglevel=4 usbcore.authorized_default=2"

bootm 0x70000000#boot
```

`brd.rd_size` is the SquashFS size in KiB.  `fdt_high` and `initrd_high`
need all 64 bits set, the shipped environment has a 32-bit `fdt_high`.

#### Unattended

The `boot.scr` script runs the same steps.  With the TFTP server on another
host than the DHCP server, name it in `bootcmd`:

```
setenv boot_net 'setenv autoload no; dhcp; setenv serverip <your-tftp-server>; setenv bootfile boot.scr; tftp ${loadaddr} ${bootfile}; source ${loadaddr}'
setenv bootcmd 'run boot_net'
saveenv
```

With the DHCP server also serving TFTP, `serverip` and `bootfile` come with
the lease and `dhcp` fetches the script by itself:

```
setenv bootcmd 'dhcp; source ${loadaddr}'
saveenv
```

Here with dnsmasq:

```
enable-tftp
tftp-root=/srv/ftp
dhcp-boot=boot.scr
```

The image name is `${bootfile}` with `.scr` replaced by `.itb`.  If the fetch
fails the board resets after five seconds.

#### Separate Artifacts

For trying a kernel or device tree without rebuilding the image:

```
setenv autoload no
dhcp
setenv serverip <your-tftp-server>

tftp 0x60000000 Image
tftp 0x6f000000 lan9696-tactical-1000.dtb
tftp 0x78000000 rootfs.itb

setenv fdt_high 0xffffffffffffffff
setenv initrd_high 0xffffffffffffffff
setexpr rdkb ${filesize} / 0x400
setenv bootargs "console=ttyAT0,115200 root=/dev/ram0 ro brd.rd_size=0x${rdkb} rauc.slot=net loglevel=4 usbcore.authorized_default=2"
booti 0x60000000 0x78000000#verity 0x6f000000
```

- fetch `rootfs.itb` last, `${filesize}` is the last transfer
- name the `verity` configuration, `MULTI_DTB_FIT` ignores `default`
- pass `rootfs.itb`, not the bare SquashFS, there is no `SUPPORT_RAW_INITRD`

DRAM starts at `0x60000000`.

[tactical]: https://github.com/kernelkit/infix/blob/main/board/aarch64/novarq-tactical-1000/README.md

### U-Boot Commands

U-Boot is a maze of environment variables, some with values, some wrap
commands, and most are undocumented.  We will use a prefix for our
variables to ensure we do not overwrite anything you may want to use
later.

```sh
==> setenv ixboot 'dhcp && source \${fileaddr}'
==> saveenv
```


[boot]:     boot.md
[boot-cfg]: boot.md#configuration
[ddi]:      boot.md#discoverable-disk-image-ddi
[ddi-disk]: boot.md#ddi-disk-image
[upgrade]:  boot.md#system-upgrade

[^1]: To prevent NetworkManager from automatically managing the interfaces.
