#!/bin/sh

set -e

note()
{
    echo "$*" >&2
}

die()
{
    echo "ERROR: $*" >&2
    exit 1
}

case "$1" in
    install-check)
	[ -z "$RAUC_IGNORE_COMPATIBLE" ] || exit 0

	[ "$RAUC_MF_COMPATIBLE" = "$RAUC_SYSTEM_COMPATIBLE" ] || {
	    echo "Compatible mismatch: Expected '$RAUC_SYSTEM_COMPATIBLE' but bundle manifest has '$RAUC_MF_COMPATIBLE'" >&2
	    exit 10
	}

	bundle=$(dirname "$0")
	new="$RAUC_MOUNT_PREFIX"/config-check
	mkdir -p "$new"
	offs=$(sfdisk -J "$bundle"/ddi.img \
		   | jq '.partitiontable | .sectorsize * (.partitions[] | select(.name == "root") | .start)') \
	    || offs=
	mount -o loop,ro,offset="$offs" "$bundle"/ddi.img "$new" || {
	    logger -p user.warning -t config-check "startup-config not checked, cannot mount the bundle's root filesystem"
	    exit 0
	}

	rc=0
	"$bundle"/config-check.sh "$new" || rc=$?
	umount "$new"
	exit $rc
	;;
    slot-install)
	case "$RAUC_SLOT_NAME" in
	    esp.0) dst=/boot/efi/EFI/BOOT ;;
	    esp.1) dst=/boot/efi-backup/EFI/BOOT ;;
	    *) break ;;
	esac

	dst="${dst}"/"$(basename $RAUC_IMAGE_NAME)"
	cp -f "$RAUC_IMAGE_NAME" "$dst".update && sync \
		|| die "Unable to install EFI payload"

	mv -f "$dst".update "$dst" \
	    || die "Unable to switch to new EFI payload"

	note "Updated EFI payload in $RAUC_SLOT_NAME"
	;;
    slot-pre-install)
        [ "$RAUC_SLOT_CLASS" = "rootfs" ] || break

	dst=/dev/mapper/"$RAUC_SLOT_BOOTNAME" \
	    || die "$RAUC_SLOT_BOOTNAME is not available"
	dstsize=$(lvs --reportformat=json --units b "$dst" \
		    | jq -r .report[0].lv[0].lv_size \
		    | tr -d B)

	src="$RAUC_BUNDLE_MOUNT_POINT"/ddi.img
	[ -f "$src" ] \
	    || die "No DDI in bundle"
	srcsize=$(stat -L -c %s "$src")

	kpartx -d "$dst" \
	    || die "Unable to tear down partitions"

	[ "$dstsize" -eq "$srcsize" ] || {
	    lvm lvresize --yes --size ${srcsize}B "$dst" \
		|| die "Unable to resize $RAUC_SLOT_BOOTNAME to ${srcsize}B"
	}

	note "$RAUC_SLOT_BOOTNAME is ready to accept update"
	;;
    *)
        exit 1
        ;;
esac
