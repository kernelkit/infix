#!/bin/sh

set -e

ddi="${BINARIES_DIR}"/"${ARTIFACT}.raw"
pkg="${BINARIES_DIR}"/"${ARTIFACT}.pkg"
esp="${BINARIES_DIR}"/barebox-esp.vfat

cp -f "${PKGDIR}"/hooks.sh "${WORKDIR}"/hooks.sh
cp -f "${PKGDIR}"/../config-check.sh "${WORKDIR}"/config-check.sh

# RAUC <= 1.15 uses the file extension to find a suitable install
# handler, which must be .img in order to select the "raw" type.
cp -f "${ddi}" "${WORKDIR}"/
ln -sf "${ARTIFACT}.raw" "${WORKDIR}"/ddi.img

cat >"${WORKDIR}"/manifest.raucm <<EOF
[update]
compatible=${COMPATIBLE}
version=${VERSION}

[bundle]
format=verity

[hooks]
filename=hooks.sh
hooks=install-check

[image.rootfs]
filename=ddi.img
hooks=pre-install
EOF

if [ -f "${esp}" ]; then
    BOOTEFI=
    case "${BR2_ARCH}" in
	aarch64) BOOTEFI=BOOTAA64.EFI ;;
	x86_64)  BOOTEFI=BOOTX64.EFI ;;
	*)
	    echo "ERROR: missing mapping from ${BR2_ARCH} to EFI boot path" >&2
	    exit 1
	    ;;
    esac

    mcopy -n -i "${esp}" ::/EFI/BOOT/"${BOOTEFI}" "${WORKDIR}"/"${BOOTEFI}"
    cat >>"${WORKDIR}"/manifest.raucm <<EOF

[image.esp]
filename=${BOOTEFI}
hooks=install
EOF
fi

rauc --cert="${CERT}" --key="${KEY}" \
     bundle "${WORKDIR}" "${pkg}.next"

mv "${pkg}.next" "${pkg}"
