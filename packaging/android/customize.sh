# Run by Magisk's (KernelSU's, APatch's) installer when the module zip is installed (sourced:
# MODPATH, ARCH, API, ui_print, abort and set_perm come from it). The zip holds the agent for
# arm64, armv7 and amd64 and its SHA256SUMS; only the build for this phone's CPU is kept.
# shellcheck shell=sh disable=SC2034
SKIPUNZIP=0
DATA=/data/adb/cloudme-test

[ "${API:-0}" -ge 26 ] || abort "! Android 8.0 or newer is needed"
case "$ARCH" in
arm64) A=arm64 ;;
arm) A=armv7 ;;
x64) A=amd64 ;;
*) abort "! This phone's CPU ($ARCH) is not supported" ;;
esac
BIN=$MODPATH/bin/cloudme-test-agent-$A
[ -f "$BIN" ] || abort "! This package has no build for $A"
# The package's own checksums: a damaged download is not installed.
want=$(sed -n "s/^\([0-9a-f]\{64\}\)  cloudme-test-agent-$A\$/\1/p" "$MODPATH/bin/SHA256SUMS")
got=$(sha256sum "$BIN" | cut -d' ' -f1)
if [ -z "$want" ] || [ "$want" != "$got" ]; then abort "! The agent in this package is damaged; download it again"; fi
mv -f "$BIN" "$MODPATH/bin/cloudme-test-agent"
rm -f "$MODPATH"/bin/cloudme-test-agent-* "$MODPATH/bin/SHA256SUMS"

set_perm_recursive "$MODPATH" 0 0 0755 0644
set_perm "$MODPATH/bin/cloudme-test-agent" 0 0 0755
for f in cloudme-test.sh service.sh uninstall.sh action.sh; do set_perm "$MODPATH/$f" 0 0 0755; done

mkdir -p "$DATA" && chmod 0700 "$DATA"
[ -f "$DATA/module.conf" ] || { cp "$MODPATH/module.conf" "$DATA/module.conf" && chmod 0600 "$DATA/module.conf"; }

ui_print "- Cloud.me Test node $(sed -n 's/^version=//p' "$MODPATH/module.prop") for $A"
# A node has its node ID in identity.json; the agent writes the file, with its key only, before
# it has a token, so the file alone does not make the phone a node.
if grep -q '"node_id": *"[A-Za-z0-9]' "$DATA/identity.json" 2> /dev/null; then
	ui_print "- This phone is a node already; it keeps its identity"
else
	ui_print "- To add this phone to your account, either"
	ui_print "  * download the token file in the member center (Contribute a node > Android),"
	ui_print "    reboot, or press this module's Action button; or"
	ui_print "  * in a root shell: sh /data/adb/modules/cloudme-test/cloudme-test.sh bind <token>"
fi
ui_print "- The node runs on mobile data only and keeps the phone awake while it is charging;"
ui_print "  change that in $DATA/module.conf"
ui_print "- It starts after a reboot"
