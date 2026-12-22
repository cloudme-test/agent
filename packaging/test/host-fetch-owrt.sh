#!/usr/bin/env bash
# Runs the release key chain walk of the RAM variant's downloader against the shared vectors of
# agent/keys (in-fetch-chain.sh) in throwaway containers of the official OpenWrt root file
# systems (openwrt/rootfs, x86_64) of 21.02 to 25.12: fetch.sh with each release's own sh,
# BusyBox (awk, printf, tr, sha256sum), usign and jsonfilter. A release whose root file system
# has no usign fails (the package depends on usign). This is a gate: it takes only the full
# check (fetch-chain-verdict.sh) and refuses CMT_FETCH_CHAIN_NO_USIGN, the PARTIAL check being
# for troubleshooting by hand. Needs no build. Runs on the CI host with the variables run-pkg.sh
# sets.
set -euo pipefail
for a in "$@"; do
  case "$a" in CMT_FETCH_CHAIN_NO_USIGN=*) CMT_FETCH_CHAIN_NO_USIGN=${a#*=} ;; esac
done
if [ -n "${CMT_FETCH_CHAIN_NO_USIGN:-}" ]; then
  echo "host-fetch-owrt: CMT_FETCH_CHAIN_NO_USIGN is for troubleshooting by hand, never for a gate: not running" >&2
  exit 2
fi
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
run="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
# The images of host-luci-owrt.sh, pinned by digest (make openwrt-sources checks that the two
# lists agree). With CMT_OWRT_OFFLINE=1 a missing image is an error, not a pull.
releases=(
  "x86_64-21.02.7@sha256:7fc2353153c65d64a35a5fb4dc21a15bb048d812c19df3d8d4ea97745349ef79"
  "x86_64-22.03.7@sha256:f6e5b98399ae4ff89fc1a2de2da5b94c520c8f82aa1e5c717fb190da8b3313ed"
  "x86_64-23.05.6@sha256:f53afb386d05651ada9a4a964e0779930f30962a2abc2fadf1b03bfcbcbabb14"
  "x86_64-24.10.8@sha256:9972a4b4747cd136abd597475d7b88c51a49fd849d0d53f069a2f4bf446061b9"
  "x86_64-25.12.6@sha256:14401c04218c2e0da0448f099710ada2460636a92395f353351cc616cf3f67af"
)

name=""
child=""
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then kill "$child" 2>/dev/null || true; fi
  if [ -n "$name" ]; then docker rm -f "$name" >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

fail=0
out="$(mktemp)"
trap 'cleanup; rm -f "$out"' EXIT
for tag in "${releases[@]}"; do
  img="openwrt/rootfs:$tag"
  if ! docker image inspect "$img" >/dev/null 2>&1; then
    if [ "${CMT_OWRT_OFFLINE:-}" = 1 ]; then echo "host-fetch-owrt: CMT_OWRT_OFFLINE=1 and $img is not on this host" >&2; exit 1; fi
    docker pull -q "$img" >/dev/null
  fi
  echo "$img $(docker image inspect --format '{{index .RepoDigests 0}}' "$img")"
  tag="${tag%%@*}"
  name="cmt-ci-pkg-fetch-$run-${tag//./-}"
  # Capped like every packaging container; no network at all (the runner serves the files itself).
  timeout 900 docker run --rm --init --name "$name" --label cmt-ci=pkg --label "cmt-ci-pkg-run=$run" --network none \
    --cpus 1 --memory 256m --memory-swap 256m --oom-score-adj 500 --pids-limit 256 --cpu-shares "$shares" \
    -v "$src":/src:ro "$img" /bin/sh /src/agent/packaging/test/in-fetch-chain.sh \
    /src/agent/packaging/openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh /src/agent/keys/testdata/chain-vectors.json \
    > "$out" 2>&1 &
  child=$!
  # Background + wait: a trapped signal ends the run at once, not after the container.
  wait "$child" || fail=1
  child=""
  name=""
  cat "$out"
  sh "$(dirname "$0")/fetch-chain-verdict.sh" "$out" || fail=1
done
[ "$fail" = 0 ] || exit 1
echo "host-fetch-owrt: OK"
