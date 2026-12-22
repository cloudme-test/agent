#!/usr/bin/env bash
# Runs the status method of the LuCI page's rpcd plugin in throwaway containers of official
# OpenWrt root file systems (openwrt/rootfs, x86_64): 21.02, 22.03 and 23.05, whose BusyBox
# has no setsid (the plugin reads through read_detached), and 24.10 and 25.12 (setsid).
# in-luci-owrt.sh does the work inside, with the release's own sh, BusyBox and jshn. Needs
# no build. Runs on the CI host with the variables run-pkg.sh sets.
set -euo pipefail
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
run="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
# the image and whether its BusyBox has setsid: the newest release of each series the installer
# supports. Pinned by digest (24.10.8 and 25.12.6 are the images of
# scripts/release/repo-clients.sh): the same image on every host and every run, whatever the tag
# points at later. With CMT_OWRT_OFFLINE=1 a missing image is an error, not a pull. Each one is a
# value of deploy/images.lock (ci-owrt-*: base-digests.sh checks the literals, cmt_image_resolve
# refuses any other at run time).
owrt_imgs=(
  openwrt/rootfs:x86_64-21.02.7@sha256:7fc2353153c65d64a35a5fb4dc21a15bb048d812c19df3d8d4ea97745349ef79
  openwrt/rootfs:x86_64-22.03.7@sha256:f6e5b98399ae4ff89fc1a2de2da5b94c520c8f82aa1e5c717fb190da8b3313ed
  openwrt/rootfs:x86_64-23.05.6@sha256:f53afb386d05651ada9a4a964e0779930f30962a2abc2fadf1b03bfcbcbabb14
  openwrt/rootfs:x86_64-24.10.8@sha256:9972a4b4747cd136abd597475d7b88c51a49fd849d0d53f069a2f4bf446061b9
  openwrt/rootfs:x86_64-25.12.6@sha256:14401c04218c2e0da0448f099710ada2460636a92395f353351cc616cf3f67af
)
has_setsid=(no no no yes yes)
# shellcheck source=/dev/null
. "$src/scripts/ci/image-lib.sh"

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
for i in "${!owrt_imgs[@]}"; do
  img=$(cmt_image_resolve "$src/deploy/images.lock" "${owrt_imgs[$i]}") || exit 2
  setsid="${has_setsid[$i]}"
  tag="${img#openwrt/rootfs:}"
  if ! docker image inspect "$img" >/dev/null 2>&1; then
    if [ "${CMT_OWRT_OFFLINE:-}" = 1 ]; then echo "host-luci-owrt: CMT_OWRT_OFFLINE=1 and $img is not on this host" >&2; exit 1; fi
    docker pull -q "$img" >/dev/null
  fi
  # for the record, as repo_pull_images (scripts/release/repo-clients.sh) prints them
  echo "$img $(docker image inspect --format '{{index .RepoDigests 0}}' "$img")"
  tag="${tag%%@*}"
  name="cmt-ci-pkg-luci-$run-${tag//./-}"
  # Capped like every packaging container: no swap, the OOM killer picks it first, no fork
  # bomb, low CPU priority. The plugin runs as root, as under rpcd, and reads as nobody.
  # --init: what start-stop-daemon -b leaves behind is reaped, as procd does on a router
  # (read_detached waits for that process to be gone). No network at all (--network none,
  # like the signer containers): the test needs none, so it does not join cmt-ci.
  timeout 300 docker run --rm --init --name "$name" --label cmt-ci=pkg --label "cmt-ci-pkg-run=$run" --network none \
    --cpus 1 --memory 256m --memory-swap 256m --oom-score-adj 500 --pids-limit 256 --cpu-shares "$shares" \
    -v "$src":/src:ro "$img" /bin/sh /src/agent/packaging/test/in-luci-owrt.sh "$setsid" &
  child=$!
  # Background + wait: a trapped signal ends the run at once, not after the container.
  wait "$child" || fail=1
  child=""
  name=""
done
[ "$fail" = 0 ] || exit 1
echo "host-luci-owrt: OK"
