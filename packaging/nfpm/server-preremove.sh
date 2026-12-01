#!/bin/sh
# Stop the server before its binary goes for good. An upgrade keeps it running: dpkg passes upgrade, rpm passes 1.
# The data directory and the configuration stay.
case "$1" in
upgrade | failed-upgrade | 1) exit 0 ;;
esac
systemctl disable --now pkgyard-server >/dev/null 2>&1 || true
