#!/usr/bin/env bash
# Runs the Magisk module's scripts (agent/packaging/android) in a throwaway alpine container
# (BusyBox userland, as Magisk runs module scripts) with a stand-in agent, fake sysfs power
# files and a fake Download folder; in-android.sh does the work inside. Needs nothing built.
# Runs on the CI host with the variables run-pkg.sh sets (scripts/ci/remote-pkg.sh host-android).
set -euo pipefail
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
run="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
# The image, pinned by deploy/images.lock, resolved from the synced tree.
# shellcheck source=/dev/null
. "$src/scripts/ci/image-lib.sh"
alpine_img=$(cmt_image_resolve "$src/deploy/images.lock" alpine:3.22) || exit 2
name="cmt-ci-pkg-android-$run"
child=""
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then kill "$child" 2>/dev/null || true; fi
  docker rm -f "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
# Capped like every packaging container; no network at all (the scripts need none).
docker run --rm --name "$name" --label cmt-ci=pkg --label "cmt-ci-pkg-run=$run" --network none \
  --cpus 1 --memory 256m --memory-swap 256m --oom-score-adj 500 --pids-limit 256 --cpu-shares "$shares" \
  -v "$src":/src:ro "$alpine_img" sh /src/agent/packaging/test/in-android.sh &
child=$!
wait "$child"
