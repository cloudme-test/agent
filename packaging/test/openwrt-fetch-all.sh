#!/usr/bin/env bash
# The release key chain walk of the RAM variant's downloader against the shared vectors of
# agent/keys (in-fetch-chain.sh) in QEMU guests of every OpenWrt series and target images.lock
# pins (the combinations of make openwrt-lock): fetch.sh with each release's own BusyBox, usign
# and jsonfilter, on a real kernel of every byte order and word size.
# cmt-owrt-harness -exec-dir serves fetch.sh, the runner and the vectors at @FILES@/exec/; the
# guest copies them into /tmp and runs the runner (no packages, no dist besides the harness).
# Up to JOBS guests run at once; each one's output goes to
# <dist>/build/owrt-fetch-<series>-<target>.out (its serial console to .log next to it). Exit
# status 1 when any combination failed.
# A guest without usign fails. This is a gate: a combination passes only with the full check
# (fetch-chain-verdict.sh), and CMT_FETCH_CHAIN_NO_USIGN, the PARTIAL check for troubleshooting
# by hand, is refused.
# Runs in the packaging container: make test-openwrt-fetch-chain.
# Usage: openwrt-fetch-all.sh <dist> <jobs> <series>...
set -euo pipefail
if [ -n "${CMT_FETCH_CHAIN_NO_USIGN:-}" ]; then
  echo "openwrt-fetch: CMT_FETCH_CHAIN_NO_USIGN is for troubleshooting by hand, never for a gate: not running" >&2
  exit 2
fi
dist="${1:?usage: openwrt-fetch-all.sh <dist> <jobs> <series>...}"; jobs="$2"; shift 2
[ $# -gt 0 ] || { echo "openwrt-fetch: no series" >&2; exit 2; }
root="$(cd "$(dirname "$0")/../.." && pwd)" # agent/
mkdir -p "$dist/build" /cache/openwrt-images
dir="$dist/build/owrt-fetch-chain"
rm -rf "$dir"; mkdir -p "$dir"
cp "$root/packaging/openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh" "$root/packaging/test/in-fetch-chain.sh" \
  "$root/keys/testdata/chain-vectors.json" "$dir/"
# One command per line: the console's shell is BusyBox ash (exit would end the console).
{
  echo "rm -rf /tmp/fc && mkdir /tmp/fc"
  for f in fetch.sh in-fetch-chain.sh chain-vectors.json; do echo "uclient-fetch -q -O /tmp/fc/$f @FILES@/exec/$f"; done
  echo "sh /tmp/fc/in-fetch-chain.sh /tmp/fc/fetch.sh /tmp/fc/chain-vectors.json"
  echo "rm -rf /tmp/fc"
} > "$dir/commands"
combos=()
for s in "$@"; do
  case "$s" in
  21.*|22.*) combos+=("$s x86-64" "$s armvirt-64" "$s malta-be" "$s armvirt-32") ;;
  23.*) combos+=("$s x86-64" "$s armsr-armv8") ;;
  *) combos+=("$s x86-64" "$s armsr-armv8" "$s armsr-armv7" "$s malta-le" "$s malta-be") ;;
  esac
done
pids=()
reap() { # wait for the oldest running guest
  local p=${pids[0]}
  wait "$p" || true
  pids=("${pids[@]:1}")
}
for c in "${combos[@]}"; do
  read -r s tg <<<"$c"
  while [ "${#pids[@]}" -ge "$jobs" ]; do reap; done
  out="$dist/build/owrt-fetch-$s-$tg"
  rm -f "$out.out" "$out.ok"
  (
    if "$dist/tools/cmt-owrt-harness" -series "$s" -target "$tg" -cache /cache/openwrt-images \
         -exec-dir "$dir" -probe "$dir/commands" -log "$out.log" > "$out.out" 2>&1; then
      : > "$out.ok"
    fi
  ) &
  pids+=("$!")
  echo "openwrt-fetch: started $s $tg"
done
while [ "${#pids[@]}" -gt 0 ]; do reap; done
fail=0
for c in "${combos[@]}"; do
  read -r s tg <<<"$c"
  out="$dist/build/owrt-fetch-$s-$tg"
  if [ -f "$out.ok" ] && sh "$root/packaging/test/fetch-chain-verdict.sh" "$out.out" > /dev/null; then
    echo "PASS $s $tg"
  else
    fail=1
    echo "FAIL $s $tg"
    sh "$root/packaging/test/fetch-chain-verdict.sh" "$out.out" | sed 's/^/    /' || true
  fi
  grep -E '(in-fetch-chain: |FAIL |SKIP )' "$out.out" | head -n 40 | sed 's/^/    /' || true
  [ -f "$out.ok" ] || sed -n '/owrt-harness: FAIL/,$p' "$out.out" | head -n 20 | sed 's/^/    /'
done
exit "$fail"
