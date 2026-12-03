Board Support
=============

The board support for an architecture always starts with Qemu support,
this is what each `linux_defconfig` at the very least sets up.  Then
each `$BR2_ARCH` has additional BSPs, e.g., Banana Pi BPI-R3.

The `board/` directory is matched with the `configs/*_defconfigs` and
the only execption is `board/common/`, which holds all shared files for
Infix builds.

Each `board/$BR2_ARCH/` can then have vendor/product sub-directories
for the BSPs which may contain "fixups" to the base kernel config and
any additional device tree files that should be included as well.

A board that needs its own bootloader keeps the Buildroot defconfig for
it in a `boot/` sub-directory: `boot/defconfig` when there is only one,
or `boot/<variant>_defconfig` when there are several, e.g. one for SD
card and one for eMMC.  They are named `<board>-boot` and
`<board>-<variant>-boot`, respectively, and are built separately from
the Infix image:

    make list-bootloaders
    make bananapi-bpi-r3-sd-boot
    make bootloaders

The first lists all bootloaders, the second builds one of them in
`x-boot/bananapi-bpi-r3-sd-boot/`, and the last builds all of them.  To
configure one in an output directory of your own choosing instead:

    make O=x-boot bananapi-bpi-r3-sd-boot_defconfig

To rebuild a board-specific package, e.g. NanoPi R2S:

    make friendlyarm-nanopi-r2s-rebuild all
