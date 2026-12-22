#!/usr/bin/env bash
# Checks the feeds of the upgrade version that `make openwrt-feeds` writes into
# <dist>/build/feeds-up (the QEMU test serves them for the package upgrade): for every
# architecture of arches.txt the ipk and the apk feed carry the three packages in the
# upgrade version and nothing else, the Packages file is signed with the published
# opkg key, and the apk index lists the same version.
# Usage: check-feeds-up.sh <dist> <version>
set -euo pipefail
dist="$1"; ver="$2"; v="${ver#v}"; here="$(cd "$(dirname "$0")/.." && pwd)"
up="$dist/build/feeds-up"; keys="$dist/dl/keys"
fail=0
bad() { echo "$*"; fail=1; }
pkgs=(cloudme-test-agent cloudme-test-agent-tmp luci-app-cloudme-test)
n=0
while read -r arch _rest; do
  case "$arch" in ""|\#*) continue ;; esac
  n=$((n + 1))
  ipk="$up/ipk/$arch"; apk="$up/apk/$arch"
  for f in Packages Packages.gz Packages.sig; do [ -s "$ipk/$f" ] || bad "MISSING $ipk/$f"; done
  if [ -s "$ipk/Packages" ] && [ -s "$ipk/Packages.sig" ]; then
    signify-openbsd -V -q -p "$keys/cloudme-test-opkg.pub" -m "$ipk/Packages" -x "$ipk/Packages.sig" \
      || bad "BAD SIGNATURE $ipk/Packages.sig"
  fi
  for p in "${pkgs[@]}"; do
    [ -f "$ipk/${p}_${v}-1_all.ipk" ] || bad "MISSING ipk $p $v ($arch)"
    [ -f "$apk/${p}-${v}-r1.apk" ] || bad "MISSING apk $p $v ($arch)"
    # The index entry of the package says the upgrade version.
    awk -v p="$p" -v want="Version: $v-1" 'BEGIN { RS = ""; FS = "\n" }
      $1 == "Package: " p { found = 1; for (i = 1; i <= NF; i++) if ($i == want) ok = 1 }
      END { exit !(found && ok) }' "$ipk/Packages" 2>/dev/null || bad "$ipk/Packages: $p is not in version $v-1"
  done
  # Nothing of another version in the feed (a stale package would be served as well).
  for f in "$ipk"/*.ipk; do
    [ -e "$f" ] || continue
    case "$f" in *_"${v}"-1_all.ipk) ;; *) bad "$f is not of version $v-1" ;; esac
  done
  for f in "$apk"/*.apk; do
    [ -e "$f" ] || continue
    case "$f" in *-"${v}"-r1.apk) ;; *) bad "$f is not of version $v-r1" ;; esac
  done
  [ -s "$apk/packages.adb" ] || { bad "MISSING $apk/packages.adb"; continue; }
  dump="$(apk adbdump "$apk/packages.adb" 2>&1)" || { bad "apk adbdump $apk/packages.adb failed"; continue; }
  for p in "${pkgs[@]}"; do printf '%s\n' "$dump" | grep -q "$p" || bad "$p not in $apk/packages.adb"; done
  vers="$(printf '%s\n' "$dump" | sed -n 's/^[ -]*version: //p' | sort -u | tr '\n' ' ')"
  [ "$vers" = "$v-r1 " ] || bad "$apk/packages.adb lists the versions '$vers', want only $v-r1"
done < "$here/arches.txt"
[ "$n" -gt 0 ] || bad "no architecture in $here/arches.txt"
[ "$fail" = 0 ] && echo "check-feeds-up: OK ($n architectures)"
exit "$fail"
