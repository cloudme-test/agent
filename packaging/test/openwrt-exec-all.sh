#!/usr/bin/env bash
# Test programs built for each OpenWrt QEMU target, run inside the guest: a real kernel
# of every byte order and word size the routers have (qemu-user translates control
# messages and /proc its own way, so it proves nothing about them). For each target the
# test binaries of the packages listed in PKGS are cross-compiled, served to the guest by
# cmt-owrt-harness -exec-dir with the protocol schemas, and run as root with ping sockets
# allowed; RUN selects the tests and COUNT how often each runs. A 32-bit agent on a
# 64-bit kernel (whose control messages the kernel converts) cannot be run here: the
# 64-bit OpenWrt kernels have no 32-bit support, and busybox ash runs a binary the kernel
# refuses as a shell script; the 386 test binaries run on the CI host's x86-64 kernel
# instead. A package in PKGS is a directory under agent/probe, or a path under agent/
# when it has a slash (runtime/perf). Up to JOBS guests run at once; each one's output goes to
# <dist>/build/owrt-exec-<series>-<target>.out (its serial console to .log). Exit status
# 1 when any target failed.
# Runs in the packaging container: make test-openwrt-exec.
# Usage: openwrt-exec-all.sh <dist> <jobs> <series> <target>...
set -euo pipefail
dist="${1:?usage: openwrt-exec-all.sh <dist> <jobs> <series> <target>...}"; jobs="$2"; series="$3"; shift 3
[ $# -gt 0 ] || { echo "openwrt-exec: no target" >&2; exit 2; }
: "${PKGS:=rxstamp icmpx pingprobe dnsprobe traceprobe httpprobe runtime/perf}"
: "${COUNT:=1}"
: "${AFTER:=}" # commands run in the guest after the tests (diagnostics), separated by ;
: "${RUN:=TestParse\$|TestAdjust|TestClock|TestKernelStamps|TestUseRejects|TestHold|TestEcho|TestFirstReply|TestKernelStampTailUnderSaturation|TestPingRxClock|TestRTTOf|TestPingLoopback|TestQueryRxClock|TestQueryStampIsTheAnswers|TestStampConnFallbacks|TestConnectSample|TestReleaseAtLeast|TestConnectRTT|TestStampDuringRead|TestTraceRxClock|TestTraceLoopback|TestTCPingKernelRTT|TestHTTPConnectKernelRTT|TestMeasureTail|TestWakeTail|TestSync|TestTCPStalledReader|TestTCPSettle}"
root="$(cd "$(dirname "$0")/../.." && pwd)" # agent/
mkdir -p "$dist/build" /cache/openwrt-images
goenv() { # target -> GOARCH and its variables
  case "$1" in
  x86-64) echo "GOARCH=amd64" ;;
  armsr-armv8|armvirt-64) echo "GOARCH=arm64" ;;
  armsr-armv7|armvirt-32) echo "GOARCH=arm GOARM=7" ;;
  malta-le) echo "GOARCH=mipsle GOMIPS=softfloat" ;;
  malta-be) echo "GOARCH=mips GOMIPS=softfloat" ;;
  *) echo "openwrt-exec: no GOARCH for $1" >&2; return 1 ;;
  esac
}
pids=()
names=()
reap() { local p=${pids[0]}; wait "$p" || true; pids=("${pids[@]:1}"); }
for tg in "$@"; do
  dir="$dist/build/owrt-exec-$tg"
  rm -rf "$dir"; mkdir -p "$dir"
  ge=$(goenv "$tg") || exit 1 # a failure inside env's arguments would not stop the script
  for p in $PKGS; do
    case "$p" in */*) pkg="./$p" ;; *) pkg="./probe/$p" ;; esac
    # shellcheck disable=SC2086  # $ge is VAR=value words for env
    (cd "$root" && env CGO_ENABLED=0 GOOS=linux $ge go test -c -o "$dir/${p##*/}.test" "$pkg") || exit 1
  done
  tar -C "$root/proto/schema" -cf "$dir/schema.tar" .
  # The test selection goes to the guest as a file: OpenWrt's busybox ash cuts a typed
  # line at 512 characters, and RUN is longer.
  printf '%s\n' "$RUN" > "$dir/run"
  {
    echo "sysctl -w net.ipv4.ping_group_range='0 2147483647'"
    echo "uname -a; cat /proc/cpuinfo | head -n 12"
    echo "mkdir -p /tmp/schema && uclient-fetch -q -O /tmp/schema.tar @FILES@/exec/schema.tar && tar -C /tmp/schema -xf /tmp/schema.tar"
    echo "uclient-fetch -q -O /tmp/cmt-exec-run @FILES@/exec/run"
    for p in $PKGS; do
      p=${p##*/} # the test binary's name: the last part of the path
      echo "uclient-fetch -q -O /tmp/$p.test @FILES@/exec/$p.test && chmod +x /tmp/$p.test"
      # The console's shell is busybox ash (no PIPESTATUS, and exit would end the console).
      echo "cd /tmp && CMT_SCHEMA_DIR=/tmp/schema /tmp/$p.test -test.v -test.count=$COUNT -test.run \"\$(cat /tmp/cmt-exec-run)\" > /tmp/$p.out 2>&1; rc=\$?; tail -n 60 /tmp/$p.out; [ \$rc = 0 ]"
      echo "rm -f /tmp/$p.test" # the guest's /tmp is its memory
    done
    [ -z "$AFTER" ] || echo "$AFTER; true"
  } > "$dir/commands"
  while [ "${#pids[@]}" -ge "$jobs" ]; do reap; done
  out="$dist/build/owrt-exec-$series-$tg"
  rm -f "$out.out" "$out.ok"
  (
    if "$dist/tools/cmt-owrt-harness" -series "$series" -target "$tg" -cache /cache/openwrt-images \
         -exec-dir "$dir" -probe "$dir/commands" -log "$out.log" > "$out.out" 2>&1; then
      : > "$out.ok"
    fi
  ) &
  pids+=("$!")
  names+=("$tg")
  echo "openwrt-exec: started $series $tg"
done
while [ "${#pids[@]}" -gt 0 ]; do reap; done
fail=0
for tg in "${names[@]}"; do
  out="$dist/build/owrt-exec-$series-$tg"
  if [ -f "$out.ok" ]; then echo "PASS $series $tg"; else fail=1; echo "FAIL $series $tg"; fi
  grep -E '^(--- (PASS|FAIL|SKIP)|ok |FAIL|PASS$)|RTT|control message|busy processes|^Linux ' "$out.out" | sed 's/^/    /' || true
  [ -f "$out.ok" ] || sed -n '/owrt-harness: FAIL/,$p' "$out.out" | head -n 20 | sed 's/^/    /'
done
exit "$fail"
