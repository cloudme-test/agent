#!/bin/sh
# Only a real removal stops the service: deb "remove", rpm 0 (the last instance is
# erased). Anything else is a no-op: deb upgrade, deconfigure, failed-upgrade, rpm 1
# (upgrade) and rpm 2 or more (several instances installed: the number left).
set -e
case "$1" in 0|remove) ;; *) exit 0 ;; esac
if [ -d /run/systemd/system ]; then systemctl disable --now cloudme-test.service >/dev/null 2>&1 || true; fi
exit 0
