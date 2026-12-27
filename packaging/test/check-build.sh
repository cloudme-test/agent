#!/usr/bin/env bash
# Checks the outputs of build.sh: all 18 binaries exist, the 16 for Linux are static
# executables of the right machine (word size and byte order too) without an
# interpreter, the router builds with the empty dynamic segment of tools/elfdyn
# (cmt-elfdyn -check) and the server builds without any, carry exactly
# the expected build tags (router builds never link quic-go) and GOEXPERIMENT
# (nojsonv2 on router builds only), stay inside the MIPS
# flash budget of the release builds (10 MiB uncompressed, for routers with 16 MB of
# flash), print the version for both `--version` and `version`, and SHA256SUMS
# matches. The two for macOS are Mach-O programs of the right machine that need macOS 13,
# with the linker's signature on arm64, which does not start without one. A router mips or mipsle build over 9.5 MiB (the target) is a warning.
# Usage: check-build.sh <dist> <version>
set -euo pipefail
dist="$1"; ver="$2"; here="$(cd "$(dirname "$0")/.." && pwd)"
dir="$dist/dl/agent/$ver"
fail=0
bad() { echo "$*"; fail=1; }
# machine ARCH: extended regex for the start of `file -b` of a binary of that
# canonical arch: word size, byte order and machine (so that, for example, an
# arm64 binary does not pass for armv7, nor mips for mipsle).
machine() {
  case "$1" in
    amd64) echo '64-bit LSB executable, x86-64' ;;
    arm64) echo '64-bit LSB executable, ARM aarch64' ;;
    armv7|armv6) echo '32-bit LSB executable, ARM, EABI' ;;
    mips_softfloat) echo '32-bit MSB executable, MIPS' ;;
    mipsle_softfloat) echo '32-bit LSB executable, MIPS' ;;
    mips64) echo '64-bit MSB executable, MIPS' ;;
    mips64le) echo '64-bit LSB executable, MIPS' ;;
    riscv64) echo '64-bit LSB executable, UCB RISC-V' ;;
    386) echo '32-bit LSB executable, Intel (i386|80386)' ;;  # file 5.46 says "Intel i386"
  esac
}
n=0
while read -r arch _goarch _env _main server macos; do
  case "$arch" in ""|\#*) continue ;; esac
  flavors=(router)
  if [ "$server" = 1 ]; then flavors=(server router); fi
  if [ "$macos" = 1 ]; then flavors+=(macos); fi
  for fl in "${flavors[@]}"; do
    name="cloudme-test-agent-$ver-$fl-$arch"; f="$dir/$name"
    if [ ! -x "$f" ]; then bad "MISSING $f"; continue; fi
    n=$((n + 1))
    desc="$(file -b "$f")"
    case "$desc" in *interpreter*) bad "INTERPRETER $name: $desc" ;; esac
    if [ "$fl" = macos ]; then
      case "$arch" in amd64) mach='Mach-O 64-bit (x86_64 executable|executable x86_64)' ;; *) mach='Mach-O 64-bit (arm64 executable|executable arm64)' ;; esac
      printf '%s\n' "$desc" | grep -Eq "^$mach" || bad "WRONG MACHINE $name: $desc"
      # macos/install.sh --real-line looks for this text to tell a program that knows the option.
      LC_ALL=C grep -qaF CMT_REAL_LINE "$f" || bad "NO TEXT CMT_REAL_LINE in $name"
      # LC_CODE_SIGNATURE is load command 0x1d; its blob starts with the magic FADE0CC0.
      if [ "$arch" = arm64 ] && ! LC_ALL=C grep -qaP '\xfa\xde\x0c\xc0' "$f"; then bad "NO SIGNATURE $name"; fi
    elif [ "$fl" = router ]; then
      # file calls the empty dynamic segment "dynamically linked"; it names no library.
      "$dist/tools/cmt-elfdyn" -check "$f" || bad "NO EMPTY DYNAMIC SEGMENT $name"
    else
      case "$desc" in *"statically linked"*) ;; *) bad "NOT STATIC $name: $desc" ;; esac
    fi
    if [ "$fl" != macos ]; then printf '%s\n' "$desc" | grep -Eq "^ELF $(machine "$arch")" || bad "WRONG MACHINE $name: $desc"; fi
    info="$(go version -m "$f")"
    tags="$(printf '%s\n' "$info" | awk '$1 == "build" && $2 ~ /^-tags=/ { sub(/^-tags=/, "", $2); print $2 }')"
    want=cmt_testkey
    if [ "$fl" = server ]; then want=http3,cmt_android,cmt_testkey; fi
    if [ "$fl" = macos ]; then want=http3,cmt_testkey; fi
    [ "$tags" = "$want" ] || bad "TAGS $name: '$tags', want '$want'"
    if [ "$fl" = router ] && printf '%s\n' "$info" | grep -q 'github.com/quic-go/quic-go'; then
      bad "QUIC-GO linked into router build $name"
    fi
    # Router builds use encoding/json's v1 implementation
    # (release.RouterGoExperiment); server builds no experiment at all.
    exp="$(printf '%s\n' "$info" | awk '$1 == "build" && $2 ~ /^GOEXPERIMENT=/ { sub(/^GOEXPERIMENT=/, "", $2); print $2 }')"
    wantexp=""
    if [ "$fl" = router ]; then wantexp=nojsonv2; fi
    [ "$exp" = "$wantexp" ] || bad "GOEXPERIMENT $name: '$exp', want '$wantexp'"
    grep -q "  $name\$" "$dir/SHA256SUMS" 2>/dev/null || bad "SHA256SUMS lacks $name"
  done
done < "$here/arches.txt"
[ "$n" = 18 ] || bad "found $n binaries, want 18"
if [ -f "$dir/SHA256SUMS" ]; then
  (cd "$dir" && sha256sum -c --quiet SHA256SUMS) || bad "SHA256SUMS does not match the files"
fi
# The budget is a failure, the 9.5 MiB target (release.RouterSizeTarget) only a
# warning; these test builds carry cmt_testkey and are ~11 KB larger than the
# release builds.
for a in mips_softfloat mipsle_softfloat; do
  f="$dir/cloudme-test-agent-$ver-router-$a"
  [ -f "$f" ] || continue
  size=$(stat -c %s "$f")
  echo "size router/$a: $size bytes, xz: $(xz -9c "$f" | wc -c) bytes, headroom $((10485760 - size)) bytes, to the 9.5 MiB target $((9961472 - size)) bytes"
  [ "$size" -le 10485760 ] || bad "TOO BIG $f (budget 10 MiB)"
  [ "$size" -le 9961472 ] || echo "WARN: router/$a is over the 9.5 MiB target"
done
for fl in server router; do
  f="$dir/cloudme-test-agent-$ver-$fl-amd64"
  [ -x "$f" ] || continue
  for flag in --version version; do
    got="$("$f" "$flag" 2>/dev/null || true)"
    case "$got" in *"$ver"*) ;; *) bad "$fl amd64 '$flag' printed '$got', want $ver" ;; esac
  done
done
[ "$fail" = 0 ] && echo "check-build: OK ($ver)"
exit "$fail"
