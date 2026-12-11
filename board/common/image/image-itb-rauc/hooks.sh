#!/bin/sh

set -e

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
	mount -t squashfs -o loop,ro "$bundle"/rootfs.img "$new" || {
	    logger -p user.warning -t config-check "startup-config not checked, cannot mount the bundle's root filesystem"
	    exit 0
	}

	rc=0
	"$bundle"/config-check.sh "$new" || rc=$?
	umount "$new"
	exit $rc
	;;
        slot-post-install)
                [ "$RAUC_SLOT_CLASS" = "rootfs" ] || break

		echo "Updating signature information for $RAUC_SLOT_BOOTNAME"

		itbh=$(dirname $RAUC_IMAGE_NAME)/rootfs.itbh
		cp $itbh /mnt/aux/$RAUC_SLOT_BOOTNAME.itbh
		sync
                ;;
        *)
                exit 1
                ;;
esac
