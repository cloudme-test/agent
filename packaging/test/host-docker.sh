#!/usr/bin/env bash
# Builds the Docker image once per architecture the way the release pipeline does
# (build context = the docker directory plus ./cloudme-test-agent): amd64, arm64
# and arm/v7 are all loaded into the local daemon, no emulation needed because the
# final stage has no RUN. Then the amd64 image runs against cmt-fakecenter:
# --version, register, connect, self-upgrade into the /data volume, come back as
# the new version after docker restarts the container, and stay on it after the
# container is re-created from the old image. The agent runs as uid 377 with the
# documented flags (--cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges)
# and has CAP_NET_RAW (raw_socket in hello) before and after the upgrade: the image's
# binary from its file capability, the upgraded one as an ambient capability.
#
# The agent container shares the network namespace of the fake center, so it talks
# to it on 127.0.0.1: the production download guard refuses loopback and private
# addresses, and the test builds honour CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1 for
# exactly this.
#
# Needs the test builds and the tools (remote-pkg.sh build && remote-pkg.sh tools)
# and docker buildx on the host. Runs on the CI host with the variables run-pkg.sh
# sets. Everything it starts is named cmt-ci-pkg-*, labelled, capped and removed
# again by the trap below.
set -euo pipefail
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
id="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
# The image, pinned by deploy/images.lock, resolved from the synced tree.
# shellcheck source=/dev/null
. "$src/scripts/ci/image-lib.sh"
alpine_img=$(cmt_image_resolve "$src/deploy/images.lock" alpine:3.22) || exit 2
t1="${T1:-v0.1.0}"; t2="${T2:-v0.2.0}"
img="cmt-ci-pkg-agent:$id"; vol="cmt-ci-pkg-vol-$id"; fc="cmt-ci-pkg-fc-$id"; ag="cmt-ci-pkg-agent-$id"
node=nDocker1
port=8443; ctlport=8480
lbl=(--label cmt-ci=pkg --label "cmt-ci-pkg-run=$id")
# Capped like every packaging container: no swap, the OOM killer picks it first, no
# fork bomb, low CPU priority.
caps=(--cpus 1 --memory 256m --memory-swap 256m --oom-score-adj 500 --pids-limit 256 --cpu-shares "$shares")

docker buildx version >/dev/null 2>&1 || { echo "docker buildx is not available on this host" >&2; exit 2; }
[ -x "$src/dist/tools/cmt-fakecenter" ] && [ -d "$src/dist/dl/agent/$t2" ] && [ -f "$src/dist/test-keys/release.key" ] \
  || { echo "run: remote-pkg.sh build && remote-pkg.sh tools" >&2; exit 2; }
out="$src/dist/build/docker-$id"
mkdir -p "$out"

child=""
reply=""
naux=0
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then kill "$child" 2>/dev/null || true; fi
  docker ps -aq --filter "label=cmt-ci-pkg-run=$id" | xargs -r docker rm -f >/dev/null 2>&1 || true
  docker volume ls -q --filter "label=cmt-ci-pkg-run=$id" | xargs -r docker volume rm -f >/dev/null 2>&1 || true
  docker rmi -f "$img" "$img-arm64" "$img-armv7" >/dev/null 2>&1 || true
  rm -rf "$out"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

fail() {
  echo "FAIL $*"
  if docker inspect "$ag" >/dev/null 2>&1; then echo "--- agent container log"; docker logs --tail 40 "$ag" 2>&1 || true; fi
  if docker inspect "$fc" >/dev/null 2>&1; then echo "--- fake center log"; docker logs --tail 20 "$fc" 2>&1 || true; fi
  exit 1
}
# bgwait <command...>: runs it in the background and waits, so that a trapped
# signal ends the run at once instead of after the command.
bgwait() {
  local rc=0
  "$@" &
  child=$!
  wait "$child" || rc=$?
  child=""
  return "$rc"
}
# ctl <path> [json]: the control API of the fake center, through docker exec (the
# center's own binary is the HTTP client: the containers have neither curl nor jq).
# The answer is left in $reply, also when the call fails.
ctl() {
  local rc=0
  bgwait docker exec "$fc" /dist/tools/cmt-fakecenter ctl "http://127.0.0.1:$ctlport$1" "${@:2}" >"$out/reply" 2>&1 || rc=$?
  reply="$(cat "$out/reply")"
  return "$rc"
}
# aux <command...>: a throwaway alpine container that looks into the data volume.
aux() {
  naux=$((naux + 1))
  docker run --rm --name "cmt-ci-pkg-aux-$id-$naux" "${lbl[@]}" --network cmt-ci "${caps[@]}" \
    -v "$vol:/data:ro" "$alpine_img" "$@"
}
# seen_ms: sets $seen to when the latest session of the (only) node started, in ms
# of the center's clock.
seen=0
seen_ms() {
  ctl /sessions || return 1
  seen="$(sed -n 's/.*"seen_unix_ms":\([0-9][0-9]*\).*/\1/p' <<<"$reply")"
  [ -n "$seen" ]
}

# --- the Dockerfile's own promise: nothing in the final stage runs for the target ---
df="$src/agent/packaging/docker/Dockerfile"
[ -f "$df" ] || fail "no $df"
last="$(grep -n '^FROM ' "$df" | tail -n 1 | cut -d: -f1)"
final="$(tail -n +"$last" "$df")"
! grep -qE '^[[:space:]]*RUN[[:space:]]' <<<"$final" || fail "the final stage of the Dockerfile has a RUN (build hosts have no emulation)"

# --- build per architecture, the way the release pipeline assembles the context ---
context() { # <arch>: prints the directory of a build context
  local d="$out/ctx-$1"
  rm -rf "$d" && mkdir -p "$d"
  cp -a "$src/agent/packaging/docker/." "$d/"
  cp "$src/agent/LICENSE" "$src/agent/NOTICE" "$src/agent/THIRD_PARTY_NOTICES" "$d/"
  install -m 0755 "$src/dist/dl/agent/$t1/cloudme-test-agent-$t1-server-$1" "$d/cloudme-test-agent"
  echo "$d"
}
# --network host, as docker-images.sh with CMT_BUILD_NETWORK=host: on a shared CI host whose firewall leaves containers'
# direct DNS queries un-NATed, the build's RUN cannot reach the Alpine index; host networking for this one build step avoids it.
build_image() { # <arch> <docker platform> <tag>
  local ctx; ctx="$(context "$1")"
  bgwait docker buildx build --progress plain --platform "$2" --network host "${lbl[@]}" --load -t "$3" "$ctx" \
    || fail "building the $1 image failed"
}
build_image amd64 linux/amd64 "$img"
build_image arm64 linux/arm64 "$img-arm64"
build_image armv7 linux/arm/v7 "$img-armv7"
want_entry='["/usr/bin/cloudme-test-agent"] ["run","--platform","docker"]'
for t in "$img|amd64|" "$img-arm64|arm64|" "$img-armv7|arm|v7"; do
  tag0="${t%%|*}"
  [ "$(docker image inspect -f '{{.Config.User}}' "$tag0")" = 377:377 ] || fail "$tag0 does not run as 377:377: $(docker image inspect -f '{{.Config.User}}' "$tag0")"
  tag="${t%%|*}"; rest="${t#*|}"; arch="${rest%%|*}"; variant="${rest#*|}"
  got="$(docker image inspect -f '{{.Architecture}}:{{.Variant}}' "$tag")" || fail "cannot inspect $tag"
  [ "$got" = "$arch:$variant" ] || fail "$tag is $got, want $arch:$variant"
  got="$(docker image inspect -f '{{json .Config.Entrypoint}} {{json .Config.Cmd}}' "$tag")"
  [ "$got" = "$want_entry" ] || fail "$tag has entrypoint/cmd $got, want $want_entry"
  echo "ok   image $tag: $arch${variant:+/$variant}"
done

got="$(docker run --rm --name "cmt-ci-pkg-ver-$id" "${lbl[@]}" --network cmt-ci "${caps[@]}" "$img" --version)" || fail "--version exited non-zero"
[ "$got" = "$t1" ] || fail "--version printed '$got', want $t1"
echo "ok   docker run IMAGE --version: $got"
# The file capability is permitted only: without NET_RAW in the container's bounding set the
# binary still starts (a capability-dumb +ep binary would fail with "operation not permitted").
got="$(docker run --rm --name "cmt-ci-pkg-ver0-$id" "${lbl[@]}" --network cmt-ci "${caps[@]}" --cap-drop=ALL "$img" --version)" \
  || fail "--version without NET_RAW exited non-zero"
[ "$got" = "$t1" ] || fail "--version without NET_RAW printed '$got', want $t1"
echo "ok   docker run --cap-drop=ALL IMAGE --version: $got"

# the license files ship in the image, unchanged
cid="$(docker create --name "cmt-ci-pkg-doc-$id" "${lbl[@]}" "$img")" || fail "docker create for the license files failed"
for f in LICENSE NOTICE THIRD_PARTY_NOTICES; do
  docker cp "$cid:/usr/share/doc/cloudme-test-agent/$f" "$out/doc-$f" >/dev/null || fail "the image has no /usr/share/doc/cloudme-test-agent/$f"
  cmp -s "$out/doc-$f" "$src/agent/$f" || fail "/usr/share/doc/cloudme-test-agent/$f in the image differs from agent/$f"
done
docker rm -f "$cid" >/dev/null 2>&1 || true
echo "ok   image carries LICENSE, NOTICE and THIRD_PARTY_NOTICES"

# --- the fake center: on loopback of its own container, which the agent shares ---
docker volume create "${lbl[@]}" "$vol" >/dev/null
docker run -d --name "$fc" "${lbl[@]}" --network cmt-ci "${caps[@]}" \
  -v "$src/dist:/dist:ro" -v "$src/agent/proto/schema:/schema:ro" -e CMT_SCHEMA_DIR=/schema -v "$out:/out" "$alpine_img" \
  /dist/tools/cmt-fakecenter serve -listen "127.0.0.1:$port" -public-host 127.0.0.1 -control "127.0.0.1:$ctlport" \
  -ca-out /out/ca.pem -dl /dist/dl -release-key /dist/test-keys/release.key -token "tok=$node" -heartbeat 1 >/dev/null
for _ in $(seq 150); do
  log="$(docker logs "$fc" 2>&1)"
  case "$log" in *"cmt-fakecenter: center "*) break ;; esac
  [ "$(docker inspect -f '{{.State.Running}}' "$fc")" = true ] || fail "cmt-fakecenter exited at start"
  sleep 0.2
done
[ -s "$out/ca.pem" ] || fail "cmt-fakecenter did not become ready"

run_agent() { # same image, same volume, same network namespace as the center; the documented flags
  docker run -d --name "$ag" "${lbl[@]}" --network "container:$fc" --restart=always \
    --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges "${caps[@]}" \
    -e TOKEN=tok -e "CMT_CENTER=https://127.0.0.1:$port" -e "CMT_FALLBACK_URL=wss://127.0.0.1:$port/v1/ws" \
    -e CMT_EXTRA_CA=/ca.pem -e CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1 \
    -v "$out/ca.pem:/ca.pem:ro" -v "$vol:/data" "$img" >/dev/null
}

# --- first start: the binary of the image, as the old version ---
run_agent
ctl "/wait?node=$node&version=$t1&platform=docker&arch=amd64&cap=raw_socket&timeout=60" || fail "no session as $t1: $reply"
# The /.dockerenv Docker puts into every container makes the hello say Docker, with root.
if ! grep -q '"container_engine":"docker"' <<<"$reply" || ! grep -q '"container_rootless":false' <<<"$reply"; then
  fail "hello does not say container_engine docker, container_rootless false: $reply"
fi
echo "ok   registered and connected as $t1 (platform docker, arch amd64, raw_socket, container_engine docker)"

# --- self-upgrade: downloaded into the volume, docker restarts the container ---
ctl /offer "{\"node_id\":\"$node\",\"file\":\"agent/$t2/cloudme-test-agent-$t2-server-amd64\",\"platform\":\"docker\",\"arch\":\"amd64\"}" \
  || fail "offer failed: $reply"
ctl "/wait?node=$node&version=$t2&platform=docker&cap=raw_socket&timeout=120" || fail "did not come back as $t2 with raw_socket (CAP_NET_RAW): $reply"
restarts="$(docker inspect -f '{{.RestartCount}}' "$ag")"
[ "$restarts" -ge 1 ] || fail "docker did not restart the container (RestartCount $restarts)"
listing="$(aux ls /data/bin)" || fail "cannot list /data/bin"
grep -qx "cloudme-test-agent-$t2" <<<"$listing" || fail "upgrade not on the volume: $listing"
# A new named volume takes the owner and mode of the image's /data: the agent's uid, 0755 (the
# agent refuses an upgrade directory that others can write).
top="$(aux stat -c '%u:%g %a' /data)" || fail "cannot stat /data"
[ "$top" = "377:377 755" ] || fail "/data of a new volume is $top, want 377:377 755"
owners="$(aux sh -c 'find /data -exec stat -c %u:%g {} + | sort -u')" || fail "cannot list the owners in /data"
[ "$owners" = 377:377 ] || fail "files in /data are not all 377:377 (the agent runs as root?): $owners"
# The upgrade is confirmed once the new version has been welcomed: the state names it as current.
for _ in $(seq 60); do
  state="$(aux cat /data/bin/state.json)" || fail "cannot read /data/bin/state.json"
  ! grep -q '"pending"' <<<"$state" && break
  sleep 0.5
done
! grep -q '"pending"' <<<"$state" || fail "upgrade still pending in state.json: $state"
grep -q "\"version\": \"$t2\"" <<<"$state" || fail "state.json does not name $t2: $state"
echo "ok   upgraded to $t2 on the volume as uid 377, still with raw_socket (RestartCount $restarts, upgrade confirmed in state.json)"

# --- re-created from the old image: the volume keeps the new version ---
seen_ms || fail "cannot read the session start: $reply"
before="$seen"
docker rm -f "$ag" >/dev/null
run_agent
seen=0
for _ in $(seq 100); do
  # Only a session that started after the container was removed counts: the center
  # may not have noticed yet that the old one is gone.
  if ctl "/wait?node=$node&version=$t2&timeout=1" && seen_ms && [ "$seen" -gt "$before" ]; then break; fi
  sleep 0.5
done
[ "$seen" -gt "$before" ] || fail "re-created container is not on $t2: $reply"
log="$(docker logs "$ag" 2>&1)"
case "$log" in *"starting upgraded binary"*) ;; *) fail "the launcher did not start the binary from the volume" ;; esac
got="$(docker run --rm --name "cmt-ci-pkg-ver2-$id" "${lbl[@]}" --network cmt-ci "${caps[@]}" "$img" --version)"
[ "$got" = "$t1" ] || fail "the image itself changed: --version printed '$got', want $t1"
echo "ok   re-created container from the $t1 image runs $t2 from the volume"

ctl /violations || fail "cannot read the violations: $reply"
[ "$reply" = "[]" ] || fail "contract violations: $reply"
echo "host-docker: OK"
