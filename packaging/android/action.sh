#!/system/bin/sh
# The module's "Action" button (Magisk 28+, KernelSU): take an install token file from the
# Download folder if there is one, then show the node's state.
MODDIR=${0%/*}
if ls /data/media/0/Download/cloudme-test-token*.txt > /dev/null 2>&1; then
	sh "$MODDIR/cloudme-test.sh" import-token
fi
sh "$MODDIR/cloudme-test.sh" status
