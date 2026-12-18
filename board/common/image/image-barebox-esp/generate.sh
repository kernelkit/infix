#!/bin/sh

set -e

case "$BR2_ARCH" in
    aarch64)
	BOOT_EFI=BOOTAA64.EFI
	;;
    x86_64)
	BOOT_EFI=BOOTX64.EFI
	;;
    *)
	echo "Unknown EFI boot path for $BR2_ARCH" >&2
	exit 1
	;;
esac

case "${SECT_4K}" in
    y)
	blksz=4096
	;;
    *)
	blksz=512
	;;
esac

mkdir -p "${WORKDIR}"/root
rm -rf   "${WORKDIR}"/tmp
mkdir -p "${WORKDIR}"/tmp

sbsign \
    --key    "${KEY}" \
    --cert   "${CERT}" \
    --output "${BINARIES_DIR}"/barebox.efi.signed \
    "${BINARIES_DIR}"/barebox.efi

cat <<EOF >"${WORKDIR}"/genimage.cfg
image barebox-esp.vfat {
	size = "16M"
	vfat {
		extraargs = "-S ${blksz}"
		file EFI/BOOT/$BOOT_EFI {
			image = $BINARIES_DIR/barebox.efi.signed
		}
	}
}

# Silence genimage warnings
config {}
EOF

genimage \
    --tmppath    "${WORKDIR}"/tmp  \
    --rootpath   "${WORKDIR}"/root \
    --inputpath  "${WORKDIR}"      \
    --outputpath "${BINARIES_DIR}" \
    --config "${WORKDIR}"/genimage.cfg
