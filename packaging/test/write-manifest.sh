#!/usr/bin/env bash
# Writes the TEST manifest <dist>/dl/agent/<channel>.txt of one test build in the
# plain-text format of the release manifests (what install scripts and routers read):
#   version vX.Y.Z
#   <platform> <arch> <sha256> <size> <url>
# Slots as in the release manifests: linux = every server build, docker = server
# amd64/arm64/armv7, openwrt = every router build, merlin = router armv7/arm64, macos =
# the two macOS builds. For the channel stable it also writes stable-macos.txt, the pointer
# of the macOS installer: the version and the macos lines.
# Test-only extra slot: "merlin amd64" (the Merlin test runs in an amd64
# container). URLs use the production prefix https://www.cloud.me/dl/; the fake
# center serves the file with that prefix replaced by its own address
# (fakectl.PublishManifests). Unsigned: the signed <channel>.json comes from the
# release tool only.
# Usage: write-manifest.sh <dist> <version> <channel>
set -euo pipefail
dist="$1"; ver="$2"; ch="$3"
dir="$dist/dl/agent/$ver"
[ -f "$dir/SHA256SUMS" ] || { echo "write-manifest: no $dir/SHA256SUMS" >&2; exit 1; }
out="$dist/dl/agent/$ch.txt"
line() { # platform flavor arch
  local name="cloudme-test-agent-$ver-$2-$3" sum
  sum="$(awk -v n="$name" '$2 == n { print $1 }' "$dir/SHA256SUMS")"
  [ -n "$sum" ] || { echo "write-manifest: $name was not built" >&2; exit 1; }
  echo "$1 $3 $sum $(stat -c %s "$dir/$name") https://www.cloud.me/dl/agent/$ver/$name"
}
{
  echo "version $ver"
  for a in amd64 arm64 armv7 armv6 riscv64 386; do line linux server "$a"; done
  for a in amd64 arm64 armv7; do line docker server "$a"; done
  for a in amd64 arm64 armv7 mips_softfloat mipsle_softfloat armv6 mips64 mips64le riscv64 386; do
    line openwrt router "$a"
  done
  for a in armv7 arm64 amd64; do line merlin router "$a"; done
  for a in amd64 arm64; do line macos macos "$a"; done
} > "$out.tmp"
mv "$out.tmp" "$out"
if [ "$ch" = stable ]; then grep -E '^(version|macos) ' "$out" > "$dist/dl/agent/stable-macos.txt"; fi
echo "write-manifest: $out ($ver)"
