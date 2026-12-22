#!/bin/sh
# The verdict of a gate on what in-fetch-chain.sh printed. The PARTIAL check
# (CMT_FETCH_CHAIN_NO_USIGN=1, no usign) is for troubleshooting by hand only; CI and the release
# gates need the full check. The output passes only when it has the line
# "in-fetch-chain: OK (...)" and no FAIL, SKIP or PARTIAL line of the runner. Used by
# check-fetch.sh (make openwrt-sources), host-fetch-owrt.sh and openwrt-fetch-all.sh (make
# test-openwrt-fetch-chain).
# Usage: fetch-chain-verdict.sh OUTPUT_FILE
[ $# = 1 ] || { echo "usage: fetch-chain-verdict.sh OUTPUT_FILE" >&2; exit 2; }
[ -f "$1" ] || { echo "fetch-chain-verdict: FAIL: no output $1"; exit 1; }
if grep -q -e 'PARTIAL' -e 'NO USIGN' "$1" || grep -q -E '(FAIL|SKIP) (OpenWrt |this host)' "$1"; then
	echo "fetch-chain-verdict: FAIL: $1 has a FAIL, SKIP or PARTIAL line of in-fetch-chain.sh (PARTIAL is for troubleshooting by hand, never for a gate)"
	exit 1
fi
if ! grep -q 'in-fetch-chain: OK (' "$1"; then
	echo "fetch-chain-verdict: FAIL: no line 'in-fetch-chain: OK' in $1"
	exit 1
fi
