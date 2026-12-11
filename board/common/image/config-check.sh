#!/bin/sh
# Check that startup-config loads on the root filesystem mounted at $1.
# Exit 0 to go ahead, 10 to reject the bundle with the last stderr line.

new=$1
cfg=/cfg/startup-config.cfg
check=/usr/libexec/confd/check-config

skip()
{
    logger -p user.warning -t config-check "startup-config not checked against $RAUC_MF_VERSION: $*"
    exit 0
}

[ -f "$cfg" ]       || exit 0
[ -x "$new$check" ] || skip "no check-config in the bundle"

mount -t tmpfs tmpfs "$new/tmp" || skip "cannot mount a tmpfs in the bundle's root filesystem"
mount -o bind /dev "$new/dev"
cp "$cfg" "$new/tmp/startup-config.cfg"

err=$(chroot "$new" "$check" /tmp/startup-config.cfg 2>&1 >/dev/null)
rc=$?

umount "$new/dev"
umount "$new/tmp"

[ $rc -eq 0 ] && exit 0
[ $rc -eq 1 ] || skip "check-config exited with $rc"

echo "$err" | sed 's|^/tmp/||' | logger -p user.err -t config-check
echo "startup-config does not load on $RAUC_MF_VERSION: $(echo "$err" | tail -n1 | sed 's|^/tmp/startup-config.cfg: ||')" >&2
exit 10
