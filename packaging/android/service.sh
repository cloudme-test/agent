#!/system/bin/sh
# Magisk (KernelSU, APatch) runs this at every boot, in the background (late_start
# service). The node starts once Android has finished booting, when the network stack and
# the connectivity service are up.
MODDIR=${0%/*}
i=0
while [ "$(getprop sys.boot_completed)" != 1 ] && [ "$i" -lt 120 ]; do
	sleep 5
	i=$((i + 1))
done
sh "$MODDIR/cloudme-test.sh" start
