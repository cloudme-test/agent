#!/usr/bin/env bash
# TEST builds of the agent for the packaging tests. Same matrix, file names and
# pinned architecture variables as the release builds
# (cmt-release build), plus the cmt_testkey build tag and keys.TestKey, so the
# binaries trust the throwaway release key of cmt-fakecenter. These binaries must
# never be published: release builds come from cmt-release only, never with
# cmt_testkey.
#   server flavor : arches with server=1 in arches.txt, -tags http3,cmt_android,cmt_testkey
#   router flavor : every arch, -tags cmt_testkey (no HTTP/3, no quic-go), then the
#                   empty dynamic segment of tools/elfdyn (cmt-elfdyn), as in the release
#                   builds: the ujail of OpenWrt 21.02 and 22.03 starts nothing without one
#   macos flavor  : arches with macos=1, GOOS=darwin, -tags http3,cmt_testkey; the linker's
#                   output stays as it is (its ad-hoc signature covers every byte)
#
# The build environment is the one of release.Build.Env (server/internal/release/
# build.go): the codegen variables of the caller are dropped, then GOOS,
# GOARCH, CGO_ENABLED=0, GOWORK=off, an empty GOFLAGS, GOFIPS140=off, GOENV=off and
# the pinned variable of the architecture are set; router builds also get
# GOEXPERIMENT=nojsonv2 and mips/mipsle -ldflags -R 0x4000. The one deliberate
# difference: release builds pin GOTOOLCHAIN to scripts/release/go-toolchain,
# which would make every CI host download that toolchain; test builds use the Go
# of the image (GOTOOLCHAIN=local).
#
# Usage: build.sh <version> <dist-dir> <test-release-public-key-base64>
# Output: <dist>/dl/agent/<version>/cloudme-test-agent-<version>-<server|router|macos>-<arch>
#         and <dist>/dl/agent/<version>/SHA256SUMS ("<sha256>  <file>")
set -euo pipefail
ver="${1:?usage: build.sh <version> <dist-dir> <test-release-public-key-base64>}"
dist="$(mkdir -p "${2:?dist dir required}" && cd "$2" && pwd)"
key="${3:?test release public key (base64) required}"
# The version names a directory that is removed below: accept what release.BuildAll
# accepts (vX.Y.Z, no leading zeros; or v0.0.0-ci.<label>) and nothing else.
if ! printf '%s' "$ver" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-ci\.[A-Za-z][0-9A-Za-z-]*)?$'; then
  echo "build.sh: bad version '$ver'" >&2
  exit 2
fi
here="$(cd "$(dirname "$0")" && pwd)"
out="$dist/dl/agent/$ver"
rm -rf "$out" && mkdir -p "$out"
cd "$here/.."   # agent/
now="$(date +%s)"
pkg=go.cloud.me/test-agent
# cmt-elfdyn for this machine (the caller's GOOS and GOARCH, if any, are for the agent).
elfdyn="$dist/tools/cmt-elfdyn"
mkdir -p "$dist/tools"
env -u GOOS -u GOARCH GOTOOLCHAIN=local CGO_ENABLED=0 GOWORK=off GOFLAGS= go build -trimpath -o "$elfdyn" ./tools/cmt-elfdyn
build() { # flavor arch goarch pinned-env tags
  local flavor="$1" arch="$2" goarch="$3" pin="$4" tags="$5" pins=() align="" goos=linux
  if [ "$flavor" = macos ]; then goos=darwin; fi
  if [ "$pin" != "-" ]; then pins+=("$pin"); fi
  # MIPS32 segments aligned at 16 KiB, not 64 KiB, as in release.Build.GoArgs
  # (release.MIPS32LinkAlign); mips64 keeps the default.
  case "$goarch" in mips | mipsle) align="-R 0x4000 " ;; esac
  # Router builds use encoding/json's v1 implementation, as release.Build.Env
  # (release.RouterGoExperiment); server builds the default.
  if [ "$flavor" = router ]; then pins+=(GOEXPERIMENT=nojsonv2); fi
  # env -u: the variables release.Build.Env drops from the caller's environment
  # and does not set again for every target.
  env -u GOARM -u GOARM64 -u GOAMD64 -u GO386 -u GOMIPS -u GOMIPS64 -u GORISCV64 -u GOPPC64 -u GOWASM -u GOEXPERIMENT \
    GOTOOLCHAIN=local "GOOS=$goos" "GOARCH=$goarch" CGO_ENABLED=0 GOWORK=off GOFLAGS= GOFIPS140=off GOENV=off \
    ${pins[@]+"${pins[@]}"} \
    go build -trimpath -buildvcs=false -tags "$tags" \
      -ldflags "${align}-s -w -X $pkg/version.Version=$ver -X $pkg/version.Arch=$arch -X $pkg/version.BuildUnix=$now -X $pkg/keys.TestKey=$key" \
      -o "$out/cloudme-test-agent-$ver-$flavor-$arch" ./cmd/cloudme-test-agent
  if [ "$flavor" = router ]; then "$elfdyn" "$out/cloudme-test-agent-$ver-$flavor-$arch"; fi
}
while read -r arch goarch extra _main server macos; do
  case "$arch" in ""|\#*) continue ;; esac
  if [ "$server" = 1 ]; then build server "$arch" "$goarch" "$extra" http3,cmt_android,cmt_testkey; fi
  build router "$arch" "$goarch" "$extra" cmt_testkey
  if [ "$macos" = 1 ]; then build macos "$arch" "$goarch" "$extra" http3,cmt_testkey; fi
done < "$here/arches.txt"
(cd "$out" && sha256sum cloudme-test-agent-* > SHA256SUMS)
echo "build.sh: built $ver into $out"
