#!/usr/bin/env bash
# The agent's container image under Podman (rootful and rootless, through Quadlet), against cmt-fakecenter, the way the install guide
# (agent/docs/nodes/install.md, "Podman") runs it. The image is built and saved as a release does it
# (scripts/release/docker-images.sh save) and loaded with podman load. The guide's two Quadlet units are taken from the
# guide itself, with this run's image, names, volume and token file, the test's labels and caps, and no [Install] section.
#   rootful:  in /etc/containers/systemd, run by the system's systemd: --version, register, connect, self-upgrade into the
#             /data volume, systemd starts the container again after the agent exits and it comes back as the new version,
#             a restart of the unit (a new container from the old image) stays on it; hello says container_engine podman,
#             container_rootless false, and has raw_socket.
#   rootless: the same in ~/.config/containers/systemd of the test user cmt-ci-podman, run by that user's systemd
#             (systemctl --user -M cmt-ci-podman@); hello says container_rootless true and has no raw_socket, and a PING task
#             works (unprivileged ping sockets, net.ipv4.ping_group_range).
#
# Only on the CI host set up for it (remote-pkg.sh refuses it elsewhere), which has Podman 5.4.2, the test user
# cmt-ci-podman (uid 1000, subuid/subgid 100000:65536, linger on) and net.ipv4.ping_group_range 0 2147483647. The
# guide's Network=host puts the agent in the host's network namespace, so the fake center listens on this host's
# loopback, as a process in a capped systemd scope: a packaging container joins the cmt-ci network (run-pkg.sh), which
# never reaches the host's loopback. The test builds honour CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1 for that address, as in
# host-docker.sh.
#
# Needs the test builds and the tools (remote-pkg.sh build && remote-pkg.sh tools) and docker buildx (docker-images.sh
# builds the image). Runs as root on the CI host with the variables run-pkg.sh sets. Everything it creates is named
# cmt-ci-pkg-podman-*; the containers carry the labels cmt-ci=pkg and cmt-ci-pkg-run=<run id> and the caps of the other
# packaging containers; the trap below removes all of it (units, unit files, containers, volumes, images, the fake center).
set -euo pipefail
for a in "$@"; do export "${a?}"; done
src="${CMT_PKG_SRC:?run this through scripts/ci/remote-pkg.sh}"
id="${CMT_PKG_RUN_ID:?run this through scripts/ci/remote-pkg.sh}"
shares="${CMT_CPU_SHARES:?run this through scripts/ci/remote-pkg.sh}"
t1="${T1:-v0.1.0}"; t2="${T2:-v0.2.0}"
ruser=cmt-ci-podman
quadlet=/usr/libexec/podman/quadlet
img="localhost/cmt-ci-pkg-podman-agent:$id"
# The image name inside the saved tarballs (docker-images.sh, CMT_IMAGE_SAVE_NAME).
savename="cmt-ci-pkg-podman-img-$id"
fcunit="cmt-ci-pkg-podman-fc-$id"
guide="$src/agent/docs/nodes/install.md"
# Capped like every packaging container: no swap, the OOM killer picks it first, no fork bomb, low CPU priority.
caps=(--cpus=1 --memory=256m --memory-swap=256m --oom-score-adj=500 --pids-limit=256 "--cpu-shares=$shares")
lbl=(--label cmt-ci=pkg --label "cmt-ci-pkg-run=$id")

[ "$(id -u)" = 0 ] || { echo "host-podman: runs as root (rootful Podman, the system's Quadlet directory)" >&2; exit 2; }
command -v podman >/dev/null 2>&1 && [ -x "$quadlet" ] || { echo "host-podman: no podman or no Quadlet generator on this host" >&2; exit 2; }
ruid="$(id -u "$ruser" 2>/dev/null)" || { echo "host-podman: no test user $ruser on this host" >&2; exit 2; }
rgid="$(id -g "$ruser")"
rhome="$(getent passwd "$ruser" | cut -d: -f6)"
rq="$rhome/.config/containers/systemd"
[ -e "/var/lib/systemd/linger/$ruser" ] || { echo "host-podman: linger is off for $ruser (loginctl enable-linger $ruser)" >&2; exit 2; }
docker buildx version >/dev/null 2>&1 || { echo "host-podman: docker buildx is not available on this host" >&2; exit 2; }
[ -x "$src/dist/tools/cmt-fakecenter" ] && [ -d "$src/dist/dl/agent/$t2" ] && [ -f "$src/dist/test-keys/release.key" ] \
  || { echo "run: remote-pkg.sh build && remote-pkg.sh tools" >&2; exit 2; }
fcbin="$src/dist/tools/cmt-fakecenter"
out="$src/dist/build/podman-$id"
mkdir -p "$out"

# name <rootful|rootless>: a phase's unit file (<name>.container), unit (<name>.service), container and volume (<name>-vol).
name() { echo "cmt-ci-pkg-podman-$1-$id"; }
# puser <command...>: a command as the rootless test user, in its home, with its runtime directory and session bus (what a
# login session of that user has; runuser gives none of them).
puser() {
  (cd / && runuser -u "$ruser" -- env HOME="$rhome" XDG_RUNTIME_DIR="/run/user/$ruid" \
    DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$ruid/bus" "$@")
}
# usys <systemctl arguments...>: the test user's own systemd.
usys() { systemctl --user -M "$ruser@" "$@"; }

child=""; fcpid=""; reply=""; center=""; ctlurl=""
# The directories of the test user's Quadlet path that this run created (removed again at the end, when empty).
rqmade=()
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  local b i
  if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then kill "$child" 2>/dev/null || true; fi
  b="$(name rootful)"
  systemctl stop "$b.service" >/dev/null 2>&1 || true
  rm -f "/etc/containers/systemd/$b.container"
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl reset-failed "$b.service" >/dev/null 2>&1 || true
  podman ps -aq --filter "label=cmt-ci-pkg-run=$id" | xargs -r podman rm -f >/dev/null 2>&1 || true
  podman volume rm -f "$b-vol" >/dev/null 2>&1 || true
  podman rmi -f "$img" >/dev/null 2>&1 || true
  # The name podman load gave the image (localhost/ or docker.io/library/), when the run ended before it was dropped.
  podman images --format '{{.Repository}}:{{.Tag}}' 2>/dev/null | grep -F "/$savename:" | xargs -r podman rmi -f >/dev/null 2>&1 || true
  b="$(name rootless)"
  usys stop "$b.service" >/dev/null 2>&1 || true
  rm -f "$rq/$b.container" "$rq/$b.env" "$rq/$b.ca.pem"
  usys daemon-reload >/dev/null 2>&1 || true
  usys reset-failed "$b.service" >/dev/null 2>&1 || true
  # shellcheck disable=SC2016  # $1 expands in the test user's shell
  puser sh -c 'podman ps -aq --filter "label=cmt-ci-pkg-run=$1" | xargs -r podman rm -f' sh "$id" >/dev/null 2>&1 || true
  puser podman volume rm -f "$b-vol" >/dev/null 2>&1 || true
  puser podman rmi -f "$img" >/dev/null 2>&1 || true
  # shellcheck disable=SC2016  # $1 expands in the test user's shell
  puser sh -c 'podman images --format "{{.Repository}}:{{.Tag}}" | grep -F "/$1:" | xargs -r podman rmi -f' sh "$savename" \
    >/dev/null 2>&1 || true
  for ((i = ${#rqmade[@]} - 1; i >= 0; i--)); do rmdir "${rqmade[i]}" 2>/dev/null || true; done
  if [ -n "$fcpid" ] && kill -0 "$fcpid" 2>/dev/null; then kill "$fcpid" 2>/dev/null || true; fi
  systemctl stop "$fcunit.scope" >/dev/null 2>&1 || true
  rm -rf "$out"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

fail() {
  echo "FAIL $*"
  echo "--- fake center log"; tail -n 20 "$out/fc.log" 2>/dev/null || true
  echo "--- units"
  journalctl -u "$(name rootful).service" -n 30 --no-pager 2>/dev/null || true
  journalctl _UID="$ruid" _SYSTEMD_USER_UNIT="$(name rootless).service" -n 30 --no-pager 2>/dev/null || true
  echo "--- agent containers"
  journalctl CONTAINER_NAME="$(name rootful)" -n 30 --no-pager -o cat 2>/dev/null || true
  journalctl CONTAINER_NAME="$(name rootless)" -n 30 --no-pager -o cat 2>/dev/null || true
  podman ps -a --filter "label=cmt-ci-pkg-run=$id" --format '{{.Names}} {{.Status}}' 2>/dev/null || true
  podman logs --tail 30 "$(name rootful)" 2>&1 || true
  puser podman ps -a --filter "label=cmt-ci-pkg-run=$id" --format '{{.Names}} {{.Status}}' 2>/dev/null || true
  puser podman logs --tail 30 "$(name rootless)" 2>&1 || true
  exit 1
}
# bgwait <command...>: runs it in the background and waits, so that a trapped signal ends the run at once.
bgwait() {
  local rc=0
  "$@" &
  child=$!
  wait "$child" || rc=$?
  child=""
  return "$rc"
}
# ctl <path> [json]: the fake center's control API (its own binary is the HTTP client); the answer is left in $reply.
ctl() {
  local rc=0
  bgwait "$fcbin" ctl "$ctlurl$1" "${@:2}" >"$out/reply" 2>&1 || rc=$?
  reply="$(cat "$out/reply")"
  return "$rc"
}
# seen_of: when the session in $reply (a /wait answer) started, in ms of the center's clock.
seen_of() { sed -n 's/.*"seen_unix_ms":\([0-9][0-9]*\).*/\1/p' <<<"$reply"; }
# facts <mode> <rootless>: the session in $reply says Podman, rootless or not, and has raw_socket exactly when rootful.
facts() {
  grep -q '"container_engine":"podman"' <<<"$reply" || fail "$1: hello does not say container_engine podman: $reply"
  grep -q "\"container_rootless\":$2" <<<"$reply" || fail "$1: hello does not say container_rootless $2: $reply"
  if [ "$2" = true ]; then
    ! grep -q '"raw_socket"' <<<"$reply" || fail "$1: a rootless container reports raw_socket: $reply"
  else
    grep -q '"raw_socket"' <<<"$reply" || fail "$1: no raw_socket with NET_RAW: $reply"
  fi
}
# invol <mode> <command...>: a command on the volume's files with the IDs the container sees: root reads the rootful
# volume directly; the rootless volume's files have other IDs on the host, so the test user reads them in its own user
# namespace (podman unshare).
invol() {
  local m="$1"
  shift
  if [ "$m" = rootful ]; then "$@"; else puser podman unshare "$@"; fi
}
# launcher_logged <container> <mode>: the container's log has the launcher's line about the binary from the volume
# (podman logs, or the journal, which root reads for every user, when the store logs there).
launcher_logged() {
  local logs
  if [ "$2" = rootful ]; then logs="$(podman logs "$1" 2>&1 || true)"; else logs="$(puser podman logs "$1" 2>&1 || true)"; fi
  logs="$logs$(journalctl CONTAINER_NAME="$1" --no-pager -o cat 2>/dev/null || true)"
  case "$logs" in *"starting upgraded binary"*) return 0 ;; esac
  return 1
}
# doc_quadlet <n>: the n-th ini block of the guide's Podman section as the guide shows it (1: with root, 2: without).
doc_quadlet() {
  awk -v want="$1" '
    /^## Podman / { sec = 1; next }
    sec && (/^## / || /^<!-- open-source: end -->$/) { sec = 0 }
    sec && !grab && /^```ini$/ { if (++n == want) grab = 1; next }
    grab && /^```$/ { exit }
    grab { print }
  ' "$guide"
}
# check_unit <guide's unit>: every line test_unit changes is in the guide's unit, so a change of the guide that this test
# would not follow fails here. Its own step, before test_unit: test_unit's output goes into the unit file, and a fail
# there would write the FAIL line and the logs into that file (which the cleanup removes) instead of the run's output.
check_unit() {
  local unit="$1" line
  for line in 'Image=ghcr.io/cloudme-test/agent:latest' 'ContainerName=cloudme-test-agent' 'Network=host' 'DropCapability=all' \
    'AddCapability=NET_RAW' 'NoNewPrivileges=true' 'Volume=cmt-data:/data' 'Restart=always' '[Install]'; do
    grep -qxF -- "$line" <<<"$unit" || fail "the guide's Quadlet unit has no line $line"
  done
  [ "$(grep -c '^EnvironmentFile=' <<<"$unit")" = 1 ] || fail "the guide's Quadlet unit has not exactly one EnvironmentFile="
}
# test_unit <guide's unit> <name> <EnvironmentFile value> <CA file>: the guide's unit for this run (checked by check_unit
# first): its image, container name and volume replaced, the fake center's CA mounted, the test's labels and caps added,
# its token file pointed at this run's, and its [Install] section left out (a test unit must never start at boot).
test_unit() {
  local unit="$1" n="$2" env="$3" ca="$4"
  sed -e '/^\[Install\]$/,$d' \
    -e "s#^Image=ghcr.io/cloudme-test/agent:latest\$#Image=$img\nPull=never#" \
    -e "s#^ContainerName=cloudme-test-agent\$#ContainerName=$n\nLabel=cmt-ci=pkg\nLabel=cmt-ci-pkg-run=$id\nPodmanArgs=${caps[*]}#" \
    -e "s#^Volume=cmt-data:/data\$#Volume=$n-vol:/data\nVolume=$ca:/ca.pem:ro#" \
    -e "s#^EnvironmentFile=.*#EnvironmentFile=$env#" <<<"$unit"
}
# agent_env <token>: the token file of a phase: the token and where the fake center is (the guide's holds the token alone).
agent_env() {
  printf 'TOKEN=%s\nCMT_CENTER=%s\nCMT_FALLBACK_URL=wss://%s/v1/ws\nCMT_EXTRA_CA=/ca.pem\nCMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1\n' \
    "$1" "$center" "${center#https://}"
}

# phase <rootful|rootless>: the guide's Quadlet unit from loading the image to re-creating the container.
phase() {
  local mode="$1" n node token want_caps rootless loaded got restarts mp top listing owners state before seen d unit
  local -a sys pod
  n="$(name "$mode")"
  if [ "$mode" = rootful ]; then
    node=nPodman1 token=tok1 want_caps=cap=raw_socket rootless=false sys=(systemctl) pod=(podman)
  else
    node=nPodman2 token=tok2 want_caps=cap=icmp4 rootless=true sys=(usys) pod=(puser podman)
  fi

  # --- the release's tarball in this phase's image store ---
  loaded="$("${pod[@]}" load -q < "$tar" | sed -n 's/^Loaded image[^:]*: *//p' | head -n 1)" || fail "$mode: podman load failed"
  [ -n "$loaded" ] || fail "$mode: podman load named no image"
  "${pod[@]}" tag "$loaded" "$img" || fail "$mode: podman tag failed"
  [ "$loaded" = "$img" ] || "${pod[@]}" rmi "$loaded" >/dev/null || fail "$mode: cannot drop the name $loaded"
  got="$("${pod[@]}" image inspect --format '{{.Config.User}} {{.Os}}/{{.Architecture}}' "$img")" || fail "$mode: cannot inspect $img"
  [ "$got" = "377:377 linux/amd64" ] || fail "$mode: $img is '$got', want '377:377 linux/amd64'"
  got="$("${pod[@]}" run --rm --pull=never --name "$n-ver" "${lbl[@]}" --network none --cap-drop=all "${caps[@]}" "$img" --version)" \
    || fail "$mode: --version exited non-zero"
  [ "$got" = "$t1" ] || fail "$mode: --version printed '$got', want $t1"
  echo "ok   $mode: podman load of $(basename "$tar"), runs as 377:377, --version $got"

  # --- the guide's unit, for this run ---
  if [ "$mode" = rootful ]; then
    agent_env "$token" >"$out/agent.env"
    chmod 0600 "$out/agent.env"
    unit="$(doc_quadlet 1)"
    check_unit "$unit"
    test_unit "$unit" "$n" "$out/agent.env" "$out/ca.pem" >"/etc/containers/systemd/$n.container"
    QUADLET_UNIT_DIRS=/etc/containers/systemd "$quadlet" -dryrun >"$out/quadlet-$mode.txt" 2>&1 \
      || fail "$mode: quadlet -dryrun: $(tail -n 20 "$out/quadlet-$mode.txt")"
  else
    for d in "$rhome/.config" "$rhome/.config/containers" "$rq"; do
      [ -d "$d" ] && continue
      install -d -o "$ruser" -g "$rgid" -m 0700 "$d" || fail "$mode: cannot create $d"
      rqmade+=("$d")
    done
    agent_env "$token" >"$out/user.env"
    install -o "$ruser" -g "$rgid" -m 0600 "$out/user.env" "$rq/$n.env"
    install -o "$ruser" -g "$rgid" -m 0644 "$out/ca.pem" "$rq/$n.ca.pem"
    # The guide's relative EnvironmentFile: the token file next to the unit.
    unit="$(doc_quadlet 2)"
    check_unit "$unit"
    test_unit "$unit" "$n" "$n.env" "$rq/$n.ca.pem" >"$out/$n.container"
    install -o "$ruser" -g "$rgid" -m 0644 "$out/$n.container" "$rq/$n.container"
    puser env QUADLET_UNIT_DIRS="$rq" "$quadlet" -user -dryrun >"$out/quadlet-$mode.txt" 2>&1 \
      || fail "$mode: quadlet -user -dryrun: $(tail -n 20 "$out/quadlet-$mode.txt")"
    grep -qF -- "$rq/$n.env" "$out/quadlet-$mode.txt" || fail "$mode: Quadlet did not take the token file next to the unit"
  fi
  "${sys[@]}" daemon-reload || fail "$mode: daemon-reload failed"
  "${sys[@]}" start "$n.service" || fail "$mode: $n.service did not start"

  # --- first start: the image's binary, as the old version ---
  ctl "/wait?node=$node&version=$t1&platform=docker&arch=amd64&$want_caps&timeout=90" || fail "$mode: no session as $t1: $reply"
  facts "$mode" "$rootless"
  echo "ok   $mode: registered and connected as $t1 (container_engine podman, container_rootless $rootless)"

  # --- self-upgrade into the volume; systemd starts the container again ---
  ctl /offer "{\"node_id\":\"$node\",\"file\":\"agent/$t2/cloudme-test-agent-$t2-server-amd64\",\"platform\":\"docker\",\"arch\":\"amd64\"}" \
    || fail "$mode: offer failed: $reply"
  ctl "/wait?node=$node&version=$t2&platform=docker&$want_caps&timeout=120" || fail "$mode: did not come back as $t2: $reply"
  facts "$mode" "$rootless"
  restarts="$("${sys[@]}" show -p NRestarts --value "$n.service")"
  [ "${restarts:-0}" -ge 1 ] || fail "$mode: systemd did not start $n.service again after the upgrade (NRestarts ${restarts:-none})"
  mp="$("${pod[@]}" volume inspect --format '{{.Mountpoint}}' "$n-vol")" || fail "$mode: cannot inspect $n-vol"
  top="$(invol "$mode" stat -c '%u:%g %a' "$mp")" || fail "$mode: cannot stat /data"
  [ "$top" = "377:377 755" ] || fail "$mode: /data of a new volume is $top, want 377:377 755"
  listing="$(invol "$mode" ls "$mp/bin")" || fail "$mode: cannot list /data/bin"
  grep -qx "cloudme-test-agent-$t2" <<<"$listing" || fail "$mode: upgrade not on the volume: $listing"
  owners="$(invol "$mode" find "$mp" -exec stat -c %u:%g {} + | sort -u)" || fail "$mode: cannot list the owners in /data"
  [ "$owners" = 377:377 ] || fail "$mode: files in /data are not all 377:377: $owners"
  state=""
  for _ in $(seq 60); do
    state="$(invol "$mode" cat "$mp/bin/state.json")" || fail "$mode: cannot read /data/bin/state.json"
    if ! grep -q '"pending"' <<<"$state"; then break; fi
    sleep 0.5
  done
  ! grep -q '"pending"' <<<"$state" || fail "$mode: upgrade still pending in state.json: $state"
  grep -q "\"version\": \"$t2\"" <<<"$state" || fail "$mode: state.json does not name $t2: $state"
  echo "ok   $mode: upgraded to $t2 on the volume as uid 377 (NRestarts $restarts, upgrade confirmed in state.json)"

  # --- a restart of the unit is a new container from the old image: the volume keeps the new version ---
  ctl "/wait?node=$node&version=$t2&timeout=5" || fail "$mode: lost the $t2 session: $reply"
  before="$(seen_of)"
  "${sys[@]}" restart "$n.service" || fail "$mode: restart of $n.service failed"
  seen=0
  for _ in $(seq 100); do
    # Only a session that started after the restart counts: the center may not have noticed yet that the old one is gone.
    if ctl "/wait?node=$node&version=$t2&timeout=1"; then
      seen="$(seen_of)"
      if [ "${seen:-0}" -gt "${before:-0}" ]; then break; fi
    fi
    sleep 0.5
  done
  [ "${seen:-0}" -gt "${before:-0}" ] || fail "$mode: the re-created container is not on $t2: $reply"
  facts "$mode" "$rootless"
  launcher_logged "$n" "$mode" || fail "$mode: the launcher did not start the binary from the volume"
  got="$("${pod[@]}" run --rm --pull=never --name "$n-ver2" "${lbl[@]}" --network none --cap-drop=all "${caps[@]}" "$img" --version)"
  [ "$got" = "$t1" ] || fail "$mode: the image itself changed: --version printed '$got', want $t1"
  echo "ok   $mode: the re-created container from the $t1 image runs $t2 from the volume"

  if [ "$mode" = rootless ]; then
    ctl /task "{\"node_id\":\"$node\",\"task_id\":\"kPodmanPing$id\",\"kind\":\"ping\",\"params\":{\"host\":\"1.1.1.1\",\"count\":2}}" \
      || fail "rootless: cannot send the PING task: $reply"
    ctl "/result?task=kPodmanPing$id&timeout=60" || fail "rootless: no PING result: $reply"
    grep -q '"status":"ok"' <<<"$reply" || fail "rootless: PING does not work without root (net.ipv4.ping_group_range?): $reply"
    echo "ok   rootless: PING works without root (unprivileged ping sockets)"
  fi
  "${sys[@]}" stop "$n.service" || fail "$mode: stop of $n.service failed"
}

# --- the image, built and saved the way a release does it ---
# CMT_BUILD_NETWORK=host: the certificate stage's RUN resolves through the host's resolver (docker-images.sh says why).
export CMT_IMAGE_SAVE_NAME="$savename"
bgwait env CMT_BUILD_NETWORK=host bash "$src/scripts/release/docker-images.sh" save "$src" "$src/dist/dl/agent/$t1" "$t1" \
  "$out/images" || fail "docker-images.sh save failed"
tar="$out/images/cloudme-test-agent-image-${t1#v}-amd64.tar"
[ -s "$tar" ] || fail "docker-images.sh save wrote no $tar"
echo "ok   docker-images.sh save: $(basename "$tar")"

# --- the fake center on this host's loopback, in a capped scope ---
systemd-run --quiet --scope --unit "$fcunit" -p MemoryMax=256M -p MemorySwapMax=0 -p CPUQuota=100% -p TasksMax=256 -- \
  env CMT_SCHEMA_DIR="$src/agent/proto/schema" "$fcbin" serve -listen 127.0.0.1:0 -public-host 127.0.0.1 -control 127.0.0.1:0 \
  -ca-out "$out/ca.pem" -dl "$src/dist/dl" -release-key "$src/dist/test-keys/release.key" -token tok1=nPodman1 -token tok2=nPodman2 \
  -heartbeat 1 >"$out/fc.log" 2>&1 &
fcpid=$!
for _ in $(seq 150); do
  line="$(sed -n 's/^cmt-fakecenter: center \(https:[^,]*\), control \(http:.*\)$/\1 \2/p' "$out/fc.log")"
  if [ -n "$line" ]; then center="${line% *}"; ctlurl="${line#* }"; break; fi
  kill -0 "$fcpid" 2>/dev/null || fail "cmt-fakecenter exited at start"
  sleep 0.2
done
[ -n "$center" ] && [ -s "$out/ca.pem" ] || fail "cmt-fakecenter did not become ready"
echo "ok   fake center $center (control $ctlurl)"

phase rootful
phase rootless

ctl /violations || fail "cannot read the violations: $reply"
[ "$reply" = "[]" ] || fail "contract violations: $reply"
echo "host-podman: OK"
