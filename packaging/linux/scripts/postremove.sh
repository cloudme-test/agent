#!/bin/sh
# Uninstalling deletes every file of the agent, its identity included. That
# happens in the removal itself: deb "remove", rpm 0 (the last instance is
# erased). Every other argument does nothing: deb upgrade, abort-*,
# failed-upgrade, disappear; rpm 1 for an upgrade, 2 or more with several
# instances installed.
# Deb "purge" does nothing either, on purpose. dpkg runs "remove" before "purge"
# of an installed package, so everything is deleted by then; and a purge of a
# package that was removed earlier (state "rc") finds nothing of the package
# left. Whatever is on the machine at that point is not the package's: the
# one-line installer (install.sh) installs the same service, user and
# directories over a removed deb, and a later purge must not take that
# installation's identity and settings away.
# The paths have no trailing slash: a link in place of a directory is removed, not
# followed, and so are links inside them (the agent can put them there).
set -e
case "$1" in 0|remove) ;; *) exit 0 ;; esac
rm -rf /etc/cloudme-test /var/lib/cloudme-test /run/cloudme-test /etc/.cloudme-test-agent.conf.new
if getent passwd cloudme-test >/dev/null; then userdel cloudme-test >/dev/null 2>&1 || true; fi
if getent group cloudme-test >/dev/null; then groupdel cloudme-test >/dev/null 2>&1 || true; fi
if [ -d /run/systemd/system ]; then systemctl daemon-reload || true; fi
exit 0
