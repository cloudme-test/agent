#!/usr/bin/env bash
# The agent under procd's ujail on every OpenWrt release series the installer supports,
# x86-64 and 64-bit ARM, and for the series with the old ujail (21.02, 22.03) also 32-bit
# big-endian MIPS and 32-bit ARM: cmt-owrt-harness -jail-check boots the newest release of each
# series in QEMU, installs both variants with the installer (procd-ujail and ca-bundle come
# from the release's official feeds), and checks that the jail runs the agent as its user
# with CAP_NET_RAW only and that it answers a task. Up to JOBS guests run at once; each
# one's output goes to <dist>/build/owrt-jail-<series>-<target>.out (and its serial console
# to .log next to it). Exit status 1 when any combination failed.
# Runs in the packaging container: make test-openwrt-jail-all.
# Usage: openwrt-jail-all.sh <dist> <t1> <jobs> <series>...
set -euo pipefail
dist="${1:?usage: openwrt-jail-all.sh <dist> <t1> <jobs> <series>...}"; t1="$2"; jobs="$3"; shift 3
[ $# -gt 0 ] || { echo "openwrt-jail-all: no series" >&2; exit 2; }
mkdir -p "$dist/build" /cache/openwrt-images
combos=()
for s in "$@"; do
  # The ARM QEMU targets are armvirt/64 and armvirt/32 up to 22.03, armsr from 23.05 on. The
  # ujail of 21.02 and 22.03 reads ELF files on its own (no dynamic section: no start), so it
  # also gets the 32-bit and big-endian layouts (malta-be; those releases have no malta-le).
  case "$s" in
  21.*|22.*) combos+=("$s x86-64" "$s armvirt-64" "$s malta-be" "$s armvirt-32") ;;
  *) combos+=("$s x86-64" "$s armsr-armv8") ;;
  esac
done
pids=()
names=()
reap() { # wait for the oldest running guest
  local p=${pids[0]}
  wait "$p" || true
  pids=("${pids[@]:1}")
}
for c in "${combos[@]}"; do
  read -r s tg <<<"$c"
  while [ "${#pids[@]}" -ge "$jobs" ]; do reap; done
  out="$dist/build/owrt-jail-$s-$tg"
  rm -f "$out.out" "$out.ok"
  (
    if "$dist/tools/cmt-owrt-harness" -jail-check -series "$s" -target "$tg" -dist "$dist" -cache /cache/openwrt-images \
         -t1 "$t1" -log "$out.log" > "$out.out" 2>&1; then
      : > "$out.ok"
    fi
  ) &
  pids+=("$!")
  names+=("$s $tg")
  echo "openwrt-jail: started $s $tg"
done
while [ "${#pids[@]}" -gt 0 ]; do reap; done
fail=0
for c in "${names[@]}"; do
  read -r s tg <<<"$c"
  out="$dist/build/owrt-jail-$s-$tg"
  jail=$(grep -m 1 -o 'jail: OpenWrt .*' "$out.out" || true)
  if [ -f "$out.ok" ]; then
    echo "PASS $s $tg ${jail#jail: }"
  else
    fail=1
    echo "FAIL $s $tg ${jail#jail: }"
    sed -n '/owrt-harness: FAIL/,$p' "$out.out" | head -n 40 | sed 's/^/    /'
  fi
done
exit "$fail"
