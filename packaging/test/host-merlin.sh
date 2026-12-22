#!/usr/bin/env bash
# Runs the Merlin installer in a throwaway alpine container (busybox userland, like
# the router) with a fake nvram and a /jffs directory, against cmt-fakecenter
# (in-merlin.sh does the work inside). Needs the test builds, the manifest and the
# tools: remote-pkg.sh build && remote-pkg.sh tools. Runs on the CI host with the
# variables run-pkg.sh sets.
set -euo pipefail
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
run="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
# The image, pinned by deploy/images.lock, resolved from the synced tree.
# shellcheck source=/dev/null
. "$src/scripts/ci/image-lib.sh"
alpine_img=$(cmt_image_resolve "$src/deploy/images.lock" alpine:3.22) || exit 2
t1="${T1:-v0.1.0}"; t2="${T2:-v0.2.0}"
[ -f "$src/dist/dl/agent/stable.txt" ] && [ -x "$src/dist/tools/cmt-fakecenter" ] \
  || { echo "run: remote-pkg.sh build && remote-pkg.sh tools first" >&2; exit 2; }

name="cmt-ci-pkg-merlin-$run"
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

# Capped like every packaging container: no swap, the OOM killer picks it first, no
# fork bomb. The agent runs as root in it, as on a router. The two variables the agent
# gets are for this test only (the shipped scripts never set them): the upgrade comes
# from the fake center on loopback, which the production download guard refuses, and
# the agent does not wait the router's default ten minutes for a clock the container
# does not control.
docker run --rm --name "$name" --label cmt-ci=pkg --label "cmt-ci-pkg-run=$run" --network cmt-ci \
  --cpus 2 --memory 1g --memory-swap 1g --oom-score-adj 500 --pids-limit 1024 --cpu-shares "$shares" \
  --cap-add NET_RAW -e CMT_SCHEMA_DIR=/src/agent/proto/schema \
  -e CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1 -e CMT_CLOCK_WAIT_SEC=5 \
  -v "$src":/src:ro "$alpine_img" sh /src/agent/packaging/test/in-merlin.sh "$t1" "$t2" &
child=$!
# Background + wait: a trapped signal ends the run at once, not after the container.
wait "$child"
child=""
echo "host-merlin: OK"
