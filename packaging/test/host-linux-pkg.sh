#!/usr/bin/env bash
# Installs, runs, upgrades in place and removes the deb and the rpm in throwaway
# debian:13 and almalinux:9 containers (in-linux-pkg.sh does the work inside).
# There is no systemd inside, so the agent is started the way the unit starts it:
# as user cloudme-test with CAP_NET_RAW as its only (ambient) capability. The
# fake center (cmt-fakecenter) runs in the same container, on loopback.
# Needs the packages and the tools: make linux-pkg tools (remote-pkg.sh linux-pkg
# && remote-pkg.sh tools). Runs on the CI host with the variables run-pkg.sh sets.
set -euo pipefail
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
run="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
# shellcheck source=/dev/null
. "$src/scripts/ci/image-lib.sh"
ver="${T1:-v0.1.0}"
ls "$src"/dist/pkg/deb/*.deb "$src"/dist/pkg/rpm/*.rpm "$src"/dist/tools/cmt-fakecenter >/dev/null \
  || { echo "run: remote-pkg.sh linux-pkg && remote-pkg.sh tools" >&2; exit 2; }

started=()
child=""
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then kill "$child" 2>/dev/null || true; fi
  for n in ${started[@]+"${started[@]}"}; do docker rm -f "$n" >/dev/null 2>&1 || true; done
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

# <image> <distro name the in-container script knows>
for t in debian:13:debian almalinux:9:almalinux; do
  # the image pinned by deploy/images.lock, resolved from the synced tree
  img=$(cmt_image_resolve "$src/deploy/images.lock" "${t%:*}") || exit 2; distro="${t##*:}"
  name="cmt-ci-pkg-lin-$run-$distro"
  started+=("$name")
  # Capped like every packaging container: no swap, the OOM killer picks it first,
  # no fork bomb. NET_RAW is a default Docker capability, named so that it is
  # there whatever the daemon's default set is; nothing else is added.
  docker run --rm --name "$name" --label cmt-ci=pkg --label "cmt-ci-pkg-run=$run" --network cmt-ci \
    --cpus 2 --memory 1g --memory-swap 1g --oom-score-adj 500 --pids-limit 1024 --cpu-shares "$shares" \
    --cap-add NET_RAW -e DEBIAN_FRONTEND=noninteractive -e CMT_SCHEMA_DIR=/src/agent/proto/schema \
    -v "$src":/src:ro "$img" bash /src/agent/packaging/test/in-linux-pkg.sh "$distro" "$ver" &
  child=$!
  # Background + wait: a trapped signal ends the run at once, not after the container.
  wait "$child"
  child=""
done
echo "host-linux-pkg: OK"
