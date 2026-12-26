#!/usr/bin/env bash
# QEMU user-mode smoke test of the main architectures. For each
# router test build: --version and version print the version, then the agent
# registers with an install token, opens a WSS session, reports its canonical
# arch and platform in hello and answers one DNS task against cmt-fakecenter,
# which acknowledges the result (result_ack). The center must not record any
# contract violation, and the agent must stop cleanly on SIGTERM.
# amd64 runs natively, the others under the matching qemu-user emulator (no
# binfmt registration, the emulator is started explicitly).
# A big-endian guest on a little-endian host (mips_softfloat on x86) is the one
# exception for the DNS task: qemu-user hands it the host kernel's /proc/net/route,
# whose hex columns the host prints in its own (little-endian) byte order. The agent
# reads the table in its native byte order, as a real big-endian kernel prints it
# (checked on the big-endian OpenWrt image of the QEMU system tests), so here it
# finds a mask that is not contiguous and fails closed: it refuses the task with
# "local networks unavailable". There either that refusal or a DNS answer passes (a
# host whose on-link routes read the same either way, or a qemu-user that swaps the
# table, gives the answer); the rest (registration, session, hello, result_ack, stop)
# is checked as for the other architectures.
# Needs CMT_SCHEMA_DIR (exported by the Makefile) and jq.
# Usage: smoke-user.sh <dist> <version>
set -euo pipefail
[ $# = 2 ] || { echo "usage: smoke-user.sh <dist> <version>" >&2; exit 2; }
dist="$1"; ver="$2"
: "${CMT_SCHEMA_DIR:?set CMT_SCHEMA_DIR to agent/proto/schema}"
fc="$dist/tools/cmt-fakecenter"
[ -x "$fc" ] || { echo "FAIL no $fc (make tools)" >&2; exit 1; }
work="$(mktemp -d)"
pids=()
cleanup() {
  for p in ${pids[@]+"${pids[@]}"}; do kill "$p" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT
arches=(amd64 arm64 armv7 mips_softfloat mipsle_softfloat)
qemus=("" qemu-aarch64 qemu-arm qemu-mips qemu-mipsel)
center_pid=""
agent_log=""
# big_endian_on_le_host ARCH: the guest is big-endian and this host little-endian.
host_le=0
[ "$(printf '\001\000' | od -An -tu2 | tr -d ' ')" = 1 ] && host_le=1
big_endian_on_le_host() { [ "$host_le" = 1 ] && [ "$1" = mips_softfloat ]; }
fail() {
  echo "FAIL $*"
  if [ -n "$agent_log" ] && [ -f "$agent_log" ]; then echo "--- tail of $(basename "$agent_log")"; tail -n 40 "$agent_log"; fi
  if [ -f "$work/center.log" ]; then echo "--- tail of center.log"; tail -n 20 "$work/center.log"; fi
  exit 1
}

tokens=()
for i in "${!arches[@]}"; do tokens+=(-token "tok$i=nSmoke$i"); done
# Ephemeral ports: the center prints where it listens when it is ready.
: >"$work/center.log" # there before serve is: it is read at once below
"$fc" serve -listen 127.0.0.1:0 -public-host 127.0.0.1 -control 127.0.0.1:0 \
  -ca-out "$work/ca.pem" -dl "$dist/dl" -heartbeat 1 "${tokens[@]}" 2>"$work/center.log" &
center_pid=$!
pids+=("$center_pid")
center="" control=""
for _ in $(seq 100); do
  line="$(sed -n 's|^cmt-fakecenter: center \(https://[^,]*\), control \(http://.*\)$|\1 \2|p' "$work/center.log")"
  if [ -n "$line" ]; then read -r center control <<<"$line"; break; fi
  kill -0 "$center_pid" 2>/dev/null || fail "cmt-fakecenter exited at start"
  sleep 0.1
done
[ -n "$center" ] && [ -s "$work/ca.pem" ] || fail "cmt-fakecenter did not report that it is ready"
ctl() { "$fc" ctl "$control$1" "${@:2}"; }

for i in "${!arches[@]}"; do
  a="${arches[$i]}"; q="${qemus[$i]}"; node="nSmoke$i"; task="kSmoke$i"
  bin="$dist/dl/agent/$ver/cloudme-test-agent-$ver-router-$a"
  emu=()
  if [ -n "$q" ]; then
    command -v "$q" >/dev/null || fail "$a: $q is not installed"
    emu=("$q")
  fi
  [ -x "$bin" ] || fail "$a: no $bin (make build)"
  start="$(date +%s%3N)"
  for flag in --version version; do
    got="$("${emu[@]+"${emu[@]}"}" "$bin" "$flag")" || fail "$a: '$flag' exited non-zero"
    [ "$got" = "$ver" ] || fail "$a: '$flag' printed '$got', want '$ver'"
  done
  d="$work/$a"; mkdir -p "$d"
  agent_log="$d/agent.log"
  # The bin dir is under $work (exec-able, unlike a noexec /tmp), and the agent's
  # stderr stays open on the log file for the whole run.
  CMT_TOKEN="tok$i" CMT_CENTER="$center" CMT_FALLBACK_URL="wss://${center#https://}/v1/ws" \
  CMT_EXTRA_CA="$work/ca.pem" CMT_LOG_LEVEL=debug \
    "${emu[@]+"${emu[@]}"}" "$bin" run --platform linux --config-dir "$d/etc" --state-dir "$d/var" \
      --run-dir "$d/run" --bin-dir "$d/bin" >"$agent_log" 2>&1 &
  agent=$!; pids+=("$agent")
  out="$(ctl "/wait?node=$node&version=$ver&arch=$a&platform=linux&timeout=180")" || fail "$a: no session: $out"
  t_session=$(($(date +%s%3N) - start))
  out="$(ctl /task "{\"node_id\":\"$node\",\"task_id\":\"$task\",\"kind\":\"dns\",\"params\":{\"name\":\"example.com\"}}")" \
    || fail "$a: task not sent: $out"
  res="$(ctl "/result?task=$task&timeout=120")" || fail "$a: no result: $res"
  printf '%s' "$res" | jq -e '.count == 1 and .acks == 1' >/dev/null \
    || fail "$a: want exactly one result and one result_ack: $res"
  if big_endian_on_le_host "$a" && printf '%s' "$res" | jq -e --arg t "$task" '.result.task_id == $t and .result.kind == "dns"
      and .result.status == "rejected" and (.result.message | startswith("local networks unavailable: netguard: parse /proc/net/route:"))
      and (.result.message | endswith("is not contiguous"))' >/dev/null; then
    # See the top: the host's little-endian routing table, refused (fail closed).
    dns="refused as expected under qemu-user: the host's little-endian /proc/net/route"
  else
    printf '%s' "$res" | jq -e --arg t "$task" '.result.task_id == $t and .result.kind == "dns" and .result.status == "ok"' >/dev/null \
      || fail "$a: the DNS task did not succeed: $res"
    dns="$(printf '%s' "$res" | jq -r '.result.data | "\(.rcode), \(.answers | length) answers"')"
  fi
  t_result=$(($(date +%s%3N) - start))
  # SIGTERM is the documented clean stop (exit code 0).
  kill -TERM "$agent"
  for _ in $(seq 200); do kill -0 "$agent" 2>/dev/null || break; sleep 0.1; done
  kill -0 "$agent" 2>/dev/null && { kill -KILL "$agent" 2>/dev/null || true; fail "$a: the agent did not stop within 20 s of SIGTERM"; }
  rc=0; wait "$agent" || rc=$?
  [ "$rc" = 0 ] || fail "$a: the agent exited with $rc after SIGTERM, want 0"
  # No second result may arrive for the same task.
  printf '%s' "$(ctl "/result?task=$task&timeout=1")" | jq -e '.count == 1' >/dev/null \
    || fail "$a: the task has more than one result"
  agent_log=""
  echo "ok   $a (session after ${t_session} ms, result after ${t_result} ms; dns $dns)"
done

v="$(ctl /violations)"
[ "$v" = "[]" ] || fail "contract violations: $v"
# serve exits with 1 when it recorded a violation, which also covers the end of the sessions.
kill -TERM "$center_pid"
rc=0; wait "$center_pid" || rc=$?
[ "$rc" = 0 ] || fail "cmt-fakecenter exited with $rc (contract violation?)"
echo "smoke-user: OK"
