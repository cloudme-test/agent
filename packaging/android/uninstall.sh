#!/system/bin/sh
# Magisk (KernelSU, APatch) runs this when the module is removed: the node stops, the
# wake lock is given back and everything in /data/adb/cloudme-test is deleted (the node's
# identity too; delete the node in the member center as well). The supervisor already
# stopped the node when the module was marked for removal.
MODDIR=${0%/*}
sh "$MODDIR/cloudme-test.sh" purge
