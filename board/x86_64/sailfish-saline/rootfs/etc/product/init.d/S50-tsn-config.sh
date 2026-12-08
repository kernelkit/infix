#!/bin/sh

[ -f /cfg/tsn-config.cfg ] && exit 0
[ -f /etc/tsn-config.cfg ] || exit 0

cp /etc/tsn-config.cfg /cfg/tsn-config.cfg
