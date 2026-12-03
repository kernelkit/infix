#!/bin/sh
# Verify all config/*_defconfig files, skipping any subdirectories,
# e.g., developer snippets not used in official builds.

SCRIPT_PATH="$(dirname "$(readlink -f "$0")")"
CONFIGS="$SCRIPT_PATH/../../../configs"

# Check for disabled root login
disabled_root_login()
{
    grep -q "# BR2_TARGET_ENABLE_ROOT_LOGIN is not set" "$1"
}

# For all defconfigs
check()
{
    total=$#
    num=1
    base=

    echo "1..$total"
    for defconfig in "$@"; do
	base=$(basename "$defconfig")
	if disabled_root_login "$defconfig"; then
	    echo "ok $num - $base disables root logins"
	else
	    echo "not ok $num - $base has not disabled root login"
	fi
	num=$((num + 1))
    done
}

# shellcheck disable=SC2046
check $(find "$CONFIGS" -maxdepth 1 -type f \
	     ! -name '*~' ! -name '*.bak' \
	     ! -name '#*#' ! -name '.#*' \
	     | LC_ALL=C sort) || exit 1

exit 0
