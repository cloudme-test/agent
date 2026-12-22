#!/usr/bin/env bash
# Checks the OpenWrt test feeds written by `make openwrt-feeds` (the release
# tool's `cmt-release openwrt` plus a usign signature of every Packages file).
# Usage: check-feeds.sh <dist> <version>
set -euo pipefail
dist="$1"; ver="$2"; v="${ver#v}"; here="$(cd "$(dirname "$0")/.." && pwd)"
fail=0
bad() { echo "$*"; fail=1; }
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
unpack_ipk() { # ipk dir: an ipk is a tar.gz of debian-binary, data.tar.gz and control.tar.gz
  mkdir -p "$2/data" "$2/control"
  tar -xzf "$1" -C "$2"
  tar -xzf "$2/data.tar.gz" -C "$2/data"
  tar -xzf "$2/control.tar.gz" -C "$2/control"
}
pkgs=(cloudme-test-agent cloudme-test-agent-tmp luci-app-cloudme-test)
# What the LuCI package installs besides its post-install script (paths under /).
luci_files=(www/luci-static/resources/view/cloudme-test/settings.js usr/share/luci/menu.d/luci-app-cloudme-test.json
            usr/share/rpcd/acl.d/luci-app-cloudme-test.json usr/libexec/rpcd/luci.cloudme-test)
keys="$dist/dl/keys"
# apk trusts packages.adb only when the key that signed it is in the keys directory:
# one directory holds the published key, the other an unrelated one.
mkdir -p "$work/keys-good" "$work/keys-other"
cp "$keys/cloudme-test-apk.pem" "$work/keys-good/" 2>/dev/null || true
openssl ecparam -name prime256v1 -genkey -noout 2>/dev/null | openssl ec -pubout -out "$work/keys-other/other.pem" 2>/dev/null
apk_index_check() { # keys-dir feed-dir: what apk says when it opens the index of the feed
  local r; r="$(mktemp -d -p "$work")"
  apk --root "$r" --keys-dir "$1" --no-network --no-cache --no-scripts -X "$2/packages.adb" add --initdb 2>&1 || true
}
# The dependencies of the packages (ca-bundle, procd-ujail, luci-base) live in OpenWrt's
# own feeds: a stub repository signed with a key of its own stands in for them, so that
# apk can install our packages for real. Only the published key and the stub key are trusted.
stub="$work/stub"; mkdir -p "$stub/empty" "$stub/repo" "$work/keys-trust"
openssl ecparam -name prime256v1 -genkey -noout -out "$stub/stub.pem" 2>/dev/null
openssl ec -in "$stub/stub.pem" -pubout -out "$work/keys-trust/stub.pem" 2>/dev/null
cp "$keys/cloudme-test-apk.pem" "$work/keys-trust/" 2>/dev/null || true
for n in ca-bundle procd-ujail usign luci-base; do
  apk mkpkg --info "name:$n" --info version:1-r0 --info arch:noarch --info description:stub --info license:MIT \
    --files "$stub/empty" --output "$stub/repo/$n-1-r0.apk" >/dev/null 2>&1 || bad "cannot build the stub package $n"
done
apk mkndx --allow-untrusted --sign-key "$stub/stub.pem" --output "$stub/repo/packages.adb" "$stub"/repo/*.apk >/dev/null 2>&1 || bad "cannot index the stub repository"
apk_add() { # feed-dir root package...: apk add from that feed and the stub repository
  local feed=$1 r=$2; shift 2
  apk --root "$r" --initdb --no-scripts --no-network --no-cache --keys-dir "$work/keys-trust" \
    -X "$feed/packages.adb" -X "$stub/repo/packages.adb" add "$@" 2>&1
}
conflicts_of() { # Packages-file package: the Conflicts: line of that entry in the index
  awk -v p="$2" 'BEGIN { RS = ""; FS = "\n" } $1 == "Package: " p { for (i = 1; i <= NF; i++) if ($i ~ /^Conflicts: /) print substr($i, 12) }' "$1"
}
for k in cloudme-test-opkg.pub cloudme-test-apk.pem; do [ -s "$keys/$k" ] || bad "MISSING key $keys/$k"; done
ls "$keys"/opkg/* >/dev/null 2>&1 || bad "MISSING $keys/opkg/<fingerprint>"
# opkg looks a key up by its fingerprint: the file name must be the 8 key-number bytes in hex.
if [ -s "$keys/cloudme-test-opkg.pub" ]; then
  fp="$(sed -n 2p "$keys/cloudme-test-opkg.pub" | base64 -d | od -An -tx1 -j2 -N8 | tr -d ' \n')"
  cmp -s "$keys/cloudme-test-opkg.pub" "$keys/opkg/$fp" || bad "keys/opkg/$fp is not the opkg public key"
fi
while read -r arch _goarch _env _main _server; do
  case "$arch" in ""|\#*) continue ;; esac
  ipk="$dist/dl/openwrt/ipk/$arch"; apk="$dist/dl/openwrt/apk/$arch"
  bin="$dist/dl/agent/$ver/cloudme-test-agent-$ver-router-$arch"
  for f in Packages Packages.gz Packages.sig; do [ -s "$ipk/$f" ] || bad "MISSING $ipk/$f"; done
  if [ -s "$ipk/Packages.sig" ]; then
    signify-openbsd -V -q -p "$keys/cloudme-test-opkg.pub" -m "$ipk/Packages" -x "$ipk/Packages.sig" \
      || bad "BAD SIGNATURE $ipk/Packages.sig"
  fi
  [ -s "$apk/packages.adb" ] || bad "MISSING $apk/packages.adb"
  for p in "${pkgs[@]}"; do
    [ -f "$ipk/${p}_${v}-1_all.ipk" ] || bad "MISSING ipk $p ($arch)"
    [ -f "$apk/${p}-${v}-r1.apk" ] || bad "MISSING apk $p ($arch)"
    grep -q "^Package: $p\$" "$ipk/Packages" 2>/dev/null || bad "$p not in $ipk/Packages"
  done
  if [ -s "$apk/packages.adb" ]; then
    dump="$(apk adbdump "$apk/packages.adb" 2>&1)" || bad "apk adbdump $apk/packages.adb failed"
    for p in "${pkgs[@]}"; do printf '%s\n' "$dump" | grep -q "$p" || bad "$p not in $apk/packages.adb"; done
    apk_index_check "$work/keys-good" "$apk" | grep -q UNTRUSTED && bad "$apk/packages.adb is not signed with the published apk key"
    apk_index_check "$work/keys-other" "$apk" | grep -q UNTRUSTED || bad "$apk/packages.adb is accepted without its key"
  fi
  # The two variants exclude each other, as each index records it: opkg's Conflicts: line,
  # apk's "!name" dependency; and apk carries the scripts for install and upgrade.
  [ "$(conflicts_of "$ipk/Packages" cloudme-test-agent)" = cloudme-test-agent-tmp ] \
    || bad "$ipk/Packages: cloudme-test-agent must conflict with cloudme-test-agent-tmp, and with nothing else"
  [ "$(conflicts_of "$ipk/Packages" cloudme-test-agent-tmp)" = cloudme-test-agent ] \
    || bad "$ipk/Packages: cloudme-test-agent-tmp must conflict with cloudme-test-agent, and with nothing else"
  for pair in cloudme-test-agent:cloudme-test-agent-tmp cloudme-test-agent-tmp:cloudme-test-agent; do
    p="${pair%%:*}"; other="${pair#*:}"
    [ -f "$apk/${p}-${v}-r1.apk" ] || continue
    dump="$(apk adbdump "$apk/${p}-${v}-r1.apk" 2>&1)" || { bad "apk adbdump of $p ($arch) failed"; continue; }
    grep -qxF "    - '!$other'" <<< "$dump" || bad "the apk of $p ($arch) lacks the conflict !$other"
    grep -qxF "    - '!$p'" <<< "$dump" && bad "the apk of $p ($arch) conflicts with itself"
    for dep in ca-bundle procd-ujail; do grep -qxF "    - $dep" <<< "$dump" || bad "the apk of $p ($arch) lacks the dependency $dep"; done
    grep -qxF "  maintainer: Cloud.me Test <support@cloud.me>" <<< "$dump" || bad "wrong maintainer in the apk of $p ($arch)"
    for k in post-install post-upgrade pre-deinstall post-deinstall; do
      grep -q "^  $k: " <<< "$dump" || bad "the apk of $p ($arch) has no $k script"
    done
  done
  # The LuCI page belongs to neither variant: it depends on luci-base only, conflicts with
  # nothing (it works with both) and carries the post-install script for install and upgrade.
  if [ -f "$apk/luci-app-cloudme-test-${v}-r1.apk" ]; then
    dump="$(apk adbdump "$apk/luci-app-cloudme-test-${v}-r1.apk" 2>&1)" || { bad "apk adbdump of luci-app-cloudme-test ($arch) failed"; dump=""; }
    deps="$(awk '/^  depends:/ { f = 1; next } f && /^    - / { print $2; next } { f = 0 }' <<< "$dump")"
    [ "$deps" = luci-base ] || bad "the apk of luci-app-cloudme-test ($arch) must depend on luci-base only, it has: $deps"
    ! grep -q "^    - '!" <<< "$dump" || bad "the apk of luci-app-cloudme-test ($arch) must not conflict with anything"
    grep -qxF "  maintainer: Cloud.me Test <support@cloud.me>" <<< "$dump" || bad "wrong maintainer in the apk of luci-app-cloudme-test ($arch)"
    for k in post-install post-upgrade post-deinstall; do
      grep -q "^  $k: " <<< "$dump" || bad "the apk of luci-app-cloudme-test ($arch) has no $k script"
    done
  fi
  # What apk does with the feed: it trusts the index, installs either variant (the binary of
  # this architecture comes with the flash variant), and refuses both together.
  if [ -s "$apk/packages.adb" ]; then
    r="$work/root-flash-$arch"; mkdir -p "$r"
    if out="$(apk_add "$apk" "$r" cloudme-test-agent)"; then
      cmp -s "$r/usr/bin/cloudme-test-agent" "$bin" || bad "WRONG BINARY installed from the apk of cloudme-test-agent ($arch)"
      [ -x "$r/etc/init.d/cloudme-test" ] || bad "init script not executable after apk add cloudme-test-agent ($arch)"
      [ -e "$r/etc/config/cloudme-test" ] || bad "no /etc/config/cloudme-test after apk add cloudme-test-agent ($arch)"
      for f in LICENSE NOTICE THIRD_PARTY_NOTICES; do
        cmp -s "$r/usr/share/doc/cloudme-test/$f" "$here/../$f" || bad "/usr/share/doc/cloudme-test/$f after apk add cloudme-test-agent differs from agent/$f ($arch)"
      done
    else
      bad "apk cannot install cloudme-test-agent from $apk: $out"
    fi
    r="$work/root-tmp-$arch"; mkdir -p "$r"
    if out="$(apk_add "$apk" "$r" cloudme-test-agent-tmp)"; then
      [ -x "$r/usr/libexec/cloudme-test/fetch.sh" ] || bad "no fetch.sh after apk add cloudme-test-agent-tmp ($arch)"
      [ ! -e "$r/usr/bin/cloudme-test-agent" ] || bad "apk add cloudme-test-agent-tmp installed a binary ($arch)"
    else
      bad "apk cannot install cloudme-test-agent-tmp from $apk: $out"
    fi
    r="$work/root-both-$arch"; mkdir -p "$r"
    if out="$(apk_add "$apk" "$r" cloudme-test-agent cloudme-test-agent-tmp)"; then
      bad "apk installed both variants together ($arch)"
    else
      grep -q 'breaks' <<< "$out" || bad "apk refused both variants, but not because they conflict ($arch): $out"
    fi
    rm -rf "$work/root-flash-$arch" "$work/root-tmp-$arch" "$work/root-both-$arch"
    # The LuCI page installs on its own and next to either variant.
    r="$work/root-luci-$arch"; mkdir -p "$r"
    if out="$(apk_add "$apk" "$r" luci-app-cloudme-test)"; then
      for p in "${luci_files[@]}"; do [ -e "$r/$p" ] || bad "no /$p after apk add luci-app-cloudme-test ($arch)"; done
      [ -x "$r/usr/libexec/rpcd/luci.cloudme-test" ] || bad "the rpcd plugin is not executable after apk add luci-app-cloudme-test ($arch)"
    else
      bad "apk cannot install luci-app-cloudme-test from $apk: $out"
    fi
    for other in cloudme-test-agent cloudme-test-agent-tmp; do
      r="$work/root-luci-$other-$arch"; mkdir -p "$r"
      out="$(apk_add "$apk" "$r" luci-app-cloudme-test "$other")" || bad "apk cannot install luci-app-cloudme-test together with $other ($arch): $out"
      rm -rf "$r"
    done
    rm -rf "$work/root-luci-$arch"
  fi
  f="$ipk/cloudme-test-agent_${v}-1_all.ipk"
  if [ -f "$f" ]; then
    t="$work/flash-$arch"; unpack_ipk "$f" "$t"
    cmp -s "$t/data/usr/bin/cloudme-test-agent" "$bin" || bad "WRONG BINARY in $f"
    grep -q '^Depends:.*ca-bundle' "$t/control/control" || bad "missing ca-bundle dependency ($f)"
    grep -q '^Depends:.*procd-ujail' "$t/control/control" || bad "missing procd-ujail dependency ($f)"
    grep -q '^Conflicts:.*cloudme-test-agent-tmp' "$t/control/control" || bad "flash variant must conflict with cloudme-test-agent-tmp"
    grep -qx 'Maintainer: Cloud.me Test <support@cloud.me>' "$t/control/control" || bad "wrong maintainer in $f"
    for p in etc/init.d/cloudme-test etc/config/cloudme-test etc/capabilities/cloudme-test.json lib/upgrade/keep.d/cloudme-test; do
      [ -e "$t/data/$p" ] || bad "MISSING $p in $f"
    done
    [ -x "$t/data/etc/init.d/cloudme-test" ] || bad "init script not executable in $f"
    for s in postinst prerm postrm; do [ -x "$t/control/$s" ] || bad "MISSING $s in $f"; done
    grep -qx '/etc/config/cloudme-test' "$t/control/conffiles" 2>/dev/null || bad "conffiles lacks /etc/config/cloudme-test ($f)"
    rm -rf "$t"
  fi
  f="$ipk/cloudme-test-agent-tmp_${v}-1_all.ipk"
  if [ -f "$f" ]; then
    t="$work/tmp-$arch"; unpack_ipk "$f" "$t"
    [ ! -e "$t/data/usr/bin/cloudme-test-agent" ] || bad "the tmp variant must not carry the binary"
    [ -x "$t/data/usr/libexec/cloudme-test/fetch.sh" ] || bad "MISSING fetch.sh in $f"
    grep -qE '^Conflicts:.*cloudme-test-agent(,|$)' "$t/control/control" || bad "the tmp variant must conflict with cloudme-test-agent"
    grep -q '^Depends:.*ca-bundle' "$t/control/control" || bad "missing ca-bundle dependency ($f)"
    grep -q '^Depends:.*procd-ujail' "$t/control/control" || bad "missing procd-ujail dependency ($f)"
    grep -qx 'Maintainer: Cloud.me Test <support@cloud.me>' "$t/control/control" || bad "wrong maintainer in $f"
    for s in postinst prerm postrm; do [ -x "$t/control/$s" ] || bad "MISSING $s in $f"; done
    rm -rf "$t"
  fi
  f="$ipk/luci-app-cloudme-test_${v}-1_all.ipk"
  if [ -f "$f" ]; then
    t="$work/luci-$arch"; unpack_ipk "$f" "$t"
    for p in "${luci_files[@]}"; do [ -e "$t/data/$p" ] || bad "MISSING $p in $f"; done
    grep -qx 'Depends: luci-base' "$t/control/control" || bad "luci app must depend on luci-base only ($f)"
    ! grep -q '^Conflicts:' "$t/control/control" || bad "the luci app must not conflict with anything ($f)"
    grep -qx 'Maintainer: Cloud.me Test <support@cloud.me>' "$t/control/control" || bad "wrong maintainer in $f"
    [ -x "$t/control/postinst" ] || bad "MISSING postinst in $f"
    rm -rf "$t"
  fi
done < "$here/arches.txt"
[ "$fail" = 0 ] && echo "check-feeds: OK"
exit "$fail"
