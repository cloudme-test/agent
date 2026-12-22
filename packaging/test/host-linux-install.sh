#!/usr/bin/env bash
# Runs install.sh in a throwaway debian:13 container against cmt-fakecenter
# (in-linux-install.sh does the work inside). There is no systemd in the
# container: test/fake-systemctl starts the agent the way the unit does.
# Needs the test builds, the deb (one case installs it) and the tools:
# remote-pkg.sh linux-pkg && remote-pkg.sh tools.
# Runs on the CI host with the variables run-pkg.sh sets.
set -euo pipefail
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
run="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
# The image, pinned by deploy/images.lock, resolved from the synced tree.
# shellcheck source=/dev/null
. "$src/scripts/ci/image-lib.sh"
debian_img=$(cmt_image_resolve "$src/deploy/images.lock" debian:13) || exit 2
ver="${T1:-v0.1.0}"
[ -f "$src/dist/dl/agent/stable.txt" ] && [ -f "$src/dist/pkg/deb/cloudme-test-agent_${ver#v}_amd64.deb" ] \
  && [ -x "$src/dist/tools/cmt-fakecenter" ] \
  || { echo "run: remote-pkg.sh linux-pkg && remote-pkg.sh tools" >&2; exit 2; }

name="cmt-ci-pkg-inst-$run"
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
# fork bomb. NET_RAW is a default Docker capability, named so that it is there
# whatever the daemon's default set is; nothing else is added.
docker run --rm --name "$name" --label cmt-ci=pkg --label "cmt-ci-pkg-run=$run" --network cmt-ci \
  --cpus 2 --memory 1g --memory-swap 1g --oom-score-adj 500 --pids-limit 1024 --cpu-shares "$shares" \
  --cap-add NET_RAW -e DEBIAN_FRONTEND=noninteractive -e CMT_SCHEMA_DIR=/src/agent/proto/schema \
  -v "$src":/src:ro "$debian_img" bash /src/agent/packaging/test/in-linux-install.sh "$ver" &
child=$!
# Background + wait: a trapped signal ends the run at once, not after the container.
wait "$child"
child=""
echo "host-linux-install: OK"
