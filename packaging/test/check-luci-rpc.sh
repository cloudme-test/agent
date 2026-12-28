#!/usr/bin/env bash
# Runs the LuCI page's rpcd plugin (luci-app-cloudme-test: /usr/libexec/rpcd/luci.cloudme-test)
# against stub jshn, jsonfilter (jq), uci, ubus and start-stop-daemon (setpriv): status reads
# the agent's status file only as the agent's user (here nobody), at most 64 KiB, for at most
# 3 seconds, and never through a link or from a FIFO; without a status file it asks procd
# (ubus call service list) whether the service has a running instance: starting when it has,
# not_running when it has none; set writes the options of the page and nothing else, and only
# values the page and the agent accept. The paths in the plugin are redirected into a temporary
# directory (sed on a copy); the logic under test is the shipped file.
# Usage: check-luci-rpc.sh   (cwd = agent/packaging)
set -euo pipefail
src="$(cd "$(dirname "$0")/../.." && pwd)/luci/luci-app-cloudme-test/root/usr/libexec/rpcd/luci.cloudme-test"
[ -f "$src" ] || { echo "FAIL no $src"; exit 1; }
t="$(mktemp -d)"
trap 'rm -rf "$t"' EXIT
chmod 0755 "$t"   # the agent's user (nobody here) reads the status file below it
fail=0
bad() { echo "FAIL $*"; fail=1; }
RUN="$t/tmp/cloudme-test"
ST="$RUN/status.json"
mkdir -p "$t/bin" "$RUN"
sed -e "s#^STATUS=.*#STATUS=$ST#" -e "s#^AGENT_USER=.*#AGENT_USER=nobody#" -e "s#^JSHN=.*#JSHN=$t/jshn.sh#" \
  -e "s#^INIT=.*#INIT=$t/init-stub#" -e "s#/sbin/ujail#$t/ujail#g" -e "s#/proc/uptime#$t/uptime#" "$src" > "$t/plugin"
for want in "^STATUS=$ST\$" "^AGENT_USER=nobody\$" "^JSHN=$t/jshn.sh\$" "^INIT=$t/init-stub\$" " $t/uptime "; do
  grep -q "$want" "$t/plugin" || { echo "FAIL the plugin no longer has a line that matches $want"; exit 1; }
done

# jshn: the four functions the plugin uses, on a JSON object kept in J
cat > "$t/jshn.sh" <<'EOF'
json_init() { J='{}'; }
json_add_string() { J=$(printf '%s' "$J" | jq -c --arg k "$1" --arg v "$2" '.[$k] = $v'); }
json_add_boolean() { J=$(printf '%s' "$J" | jq -c --arg k "$1" --argjson v "$2" '.[$k] = ($v == 1)'); }
json_dump() { printf '%s\n' "$J"; }
EOF
cat > "$t/bin/jsonfilter" <<'EOF'
#!/bin/sh
# jsonfilter -s JSON -t|-e EXPR for @.values.NAME, @.values.NAME[*] and @["NAME"].instances[*].running;
# jq stands in for the real one ([*] is jq's [], on a list and on an object alike)
[ "$1" = -s ] || exit 2
j=$2 op=$3 e=$4
case "$e" in
@.*) p=${e#@} ;;
@\[*) p=".${e#@}" ;;
*) exit 2 ;;
esac
p=$(printf '%s' "$p" | sed 's/\[\*\]/[]/g')
printf '%s' "$j" | jq -e . >/dev/null 2>&1 || exit 126
case "$op" in
-t) printf '%s' "$j" | jq -r "$p | if . == null then empty elif type == \"number\" then \"int\" else type end" 2>/dev/null | grep . || exit 1 ;;
-e) out=$(printf '%s' "$j" | jq -r "$p | if type == \"string\" then . else tojson end" 2>/dev/null) || exit 1
    [ -n "$out" ] && [ "$out" != null ] || exit 1
    printf '%s\n' "$out" ;;
*) exit 2 ;;
esac
EOF
cat > "$t/bin/uci" <<'EOF'
#!/bin/sh
# uci -q batch: what it is given is noted in $CMT_T/uci.batch; the test types that are set are in $CMT_T/kinds
if [ "$*" = "-q get cloudme-test.main.allowed_kinds" ]; then cat "$CMT_T/kinds" 2>/dev/null; exit; fi
[ "$*" = "-q batch" ] || { echo "uci stub: unsupported call: $*" >&2; exit 2; }
cat >> "$CMT_T/uci.batch"
EOF
cat > "$t/bin/ubus" <<'EOF'
#!/bin/sh
# ubus: every call is noted in $CMT_T/ubus.log. call service list answers what $CMT_T/services
# holds (procd's answer), nothing when it is not there, and fails as ubus does when procd does
# not answer in time (exit 7) when $CMT_T/ubus-fail is there.
echo "$*" >> "$CMT_T/ubus.log"
case "$*" in
*"call service list"*)
	[ ! -e "$CMT_T/ubus-fail" ] || exit 7
	[ ! -f "$CMT_T/services" ] || cat "$CMT_T/services" ;;
esac
exit 0
EOF
cat > "$t/bin/start-stop-daemon" <<'EOF'
#!/bin/sh
# start-stop-daemon -S -c USER -p PIDFILE -x PROGRAM -- ARGS: runs PROGRAM as USER; $CMT_T/ssd-swap.sh,
# when there, runs first (the agent swapping the status file between the check and the read)
# start-stop-daemon -S -b -m -c USER -p PIDFILE -x PROGRAM -- ARGS (the reader without setsid):
# PROGRAM as USER in the background (stdio /dev/null), its pid written to PIDFILE; noted with the
# mode and owner of the directory of PIDFILE and the owner of the of= file
if [ "$1 $2 $3" = "-S -b -m" ]; then
	[ "$4 $6 $8 ${10}" = "-c -p -x --" ] || { echo "start-stop-daemon stub: unsupported call: $*" >&2; exit 2; }
	u=$5 pidf=$7 prog=$9; shift 10
	[ ! -e "$pidf" ] || { echo "start-stop-daemon stub: the pid file $pidf exists" >&2; exit 1; }
	out=""
	for a; do case "$a" in of=*) out=${a#of=} ;; esac; done
	echo "detached $u $prog $* dir=$(stat -c %a "${pidf%/*}") owner=$(stat -c %u "${pidf%/*}") out=$(stat -c %U "$out")" >> "$CMT_T/ssd.log"
	[ -f "$CMT_T/ssd-swap.sh" ] && sh "$CMT_T/ssd-swap.sh"
	setpriv --reuid="$u" --regid="$(id -g "$u")" --clear-groups "$prog" "$@" </dev/null >/dev/null 2>&1 &
	echo "$!" > "$pidf"
	exit 0
fi
[ "$1 $2 $4 $6 $8" = "-S -c -p -x --" ] || { echo "start-stop-daemon stub: unsupported call: $*" >&2; exit 2; }
u=$3 pidf=$5 prog=$7; shift 8
[ ! -e "$pidf" ] || exit 1
echo "$u $prog $*" >> "$CMT_T/ssd.log"
[ -f "$CMT_T/ssd-swap.sh" ] && sh "$CMT_T/ssd-swap.sh"
exec setpriv --reuid="$u" --regid="$(id -g "$u")" --clear-groups "$prog" "$@"
EOF
printf '#!/bin/sh\necho "$*" >> "$CMT_T/init.log"\n' > "$t/init-stub"
chmod +x "$t"/bin/* "$t/init-stub"

call() { # method [stdin]: the plugin's answer
  printf '%s' "${2:-}" | PATH="$t/bin:$PATH" CMT_T="$t" timeout 20 sh "${PLUGIN:-$t/plugin}" call "$1" 2>"$t/err"
}
is() { [ "$2" = "$3" ] || { bad "$1: got '$2', want '$3'"; sed 's/^/     stderr: /' "$t/err"; }; }
reset() { rm -rf "${t:?}/tmp" "$t/uci.batch" "$t/ubus.log" "$t/ssd.log" "$t/ssd-swap.sh" "$t/init.log" "$t/services" "$t/ubus-fail" "$t/kinds"; mkdir -p "$RUN"; }
# services [INSTANCE RUNNING]...: procd's answer to ubus call service list {"name":"cloudme-test"},
# as the ubus command prints it (tabs, "key": value), with these instances of the service;
# without arguments the service is there with no instance (start_service started none: the
# agent is disabled). An instance that runs has a pid, one that does not has none.
services() {
  {
    printf '{\n\t"cloudme-test": {\n\t\t"instances": {\n'
    sep=""
    while [ $# -ge 2 ]; do
      printf '%s\t\t\t"%s": {\n\t\t\t\t"running": %s,\n' "$sep" "$1" "$2"
      [ "$2" = true ] && printf '\t\t\t\t"pid": 4242,\n'
      printf '\t\t\t\t"command": [\n\t\t\t\t\t"/usr/bin/cloudme-test-agent",\n\t\t\t\t\t"run"\n\t\t\t\t],\n\t\t\t\t"term_timeout": 5\n\t\t\t}'
      sep=",
"
      shift 2
    done
    printf '\n\t\t},\n\t\t"triggers": [\n\t\t\t[\n\t\t\t\t"config.change"\n\t\t\t]\n\t\t]\n\t}\n}\n'
  } > "$t/services"
  jq -e . "$t/services" > /dev/null || { echo "FAIL the test's procd answer is no JSON"; cat "$t/services"; exit 1; }
}

# list: the two methods
is "list" "$(PATH="$t/bin:$PATH" sh "$t/plugin" list | jq -c .)" '{"status":{},"set":{"values":{}}}'

echo secret > "$t/root-only"; chmod 0600 "$t/root-only"
: > "$t/empty"
# status_cases HOW: what status answers, the same with setsid and without (HOW names the run).
# No status file: "starting" when procd has a running instance of the service (the agent has
# not written its status yet, or the RAM variant's downloader still fetches it), "not_running"
# when it has none or does not know the service, "unusable" when ubus does not answer; the
# file is not read then. An empty file is "starting" (the agent has not written its status
# yet; nothing is read); what is read is "raw", garbage too (the page parses it); anything but
# a regular file, a file the agent's user can not read, and what has nothing but NUL bytes and
# line breaks is "unusable".
status_cases() {
  reset
  is "no status file, no such service$1" "$(call status)" '{"not_running":true}'
  is "procd asked about the service" "$(cat "$t/ubus.log" 2>/dev/null)" '-t 2 call service list {"name":"cloudme-test"}'
  reset; services agent true
  is "no status file, the agent runs$1" "$(call status)" '{"starting":true}'
  [ ! -e "$t/ssd.log" ] || bad "no status file, the agent runs$1: something was read: $(cat "$t/ssd.log")"
  reset; services fetcher true
  is "no status file, the RAM variant's downloader runs$1" "$(call status)" '{"starting":true}'
  reset; services fetcher false agent true
  is "no status file, the second instance runs$1" "$(call status)" '{"starting":true}'
  reset; services agent false
  is "no status file, the agent's instance does not run (procd waits to restart it)$1" "$(call status)" '{"not_running":true}'
  reset; services
  is "no status file, the service has no instance (disabled)$1" "$(call status)" '{"not_running":true}'
  reset; services agent true; sed -i 's/"cloudme-test"/"cloudme-test-other"/' "$t/services"
  is "no status file, only another service runs$1" "$(call status)" '{"not_running":true}'
  reset; printf '{\n\t\n}\n' > "$t/services"
  is "no status file, procd answers an empty object$1" "$(call status)" '{"not_running":true}'
  reset; printf 'garbage' > "$t/services"
  is "no status file, procd's answer is no JSON$1" "$(call status)" '{"not_running":true}'
  reset; services agent true; : > "$t/ubus-fail"
  is "no status file, ubus does not answer$1" "$(call status)" '{"unusable":true}'
  reset; services agent true; printf '{"version":"v1"}' > "$ST"
  is "a status file while the agent runs$1" "$(call status)" '{"raw":"{\"version\":\"v1\"}"}'
  ! grep -q 'service list' "$t/ubus.log" 2>/dev/null || bad "a status file$1: procd was asked about the service"
  reset; services agent true; ln -s "$t/nowhere" "$ST"
  is "a link to nothing while the agent runs$1" "$(call status)" '{"unusable":true}'
  reset; : > "$ST"
  is "an empty status file$1" "$(call status)" '{"starting":true}'
  [ ! -e "$t/ssd.log" ] || bad "an empty status file$1: it was read: $(cat "$t/ssd.log")"
  reset; : > "$ST"; chmod 0600 "$ST"
  is "an empty status file only root can read$1" "$(call status)" '{"starting":true}'
  reset; printf 'not-json{' > "$ST"
  is "garbage$1" "$(call status)" '{"raw":"not-json{"}'
  reset; printf '\n\n' > "$ST"
  is "line breaks only$1" "$(call status)" '{"unusable":true}'
  reset; head -c 100 /dev/zero > "$ST"
  is "NUL bytes only$1" "$(call status)" '{"unusable":true}'
  reset; printf '{"version":"v1"}' > "$ST"; chmod 0600 "$ST"
  is "a status file only root can read$1" "$(call status)" '{"unusable":true}'
  reset; ln -s "$t/root-only" "$ST"
  is "a link$1" "$(call status)" '{"unusable":true}'
  reset; ln -s "$t/empty" "$ST"
  is "a link to an empty file$1" "$(call status)" '{"unusable":true}'
  reset; mkfifo "$ST"
  is "a FIFO$1" "$(call status)" '{"unusable":true}'
  reset; mkdir "$ST"
  is "a directory$1" "$(call status)" '{"unusable":true}'
  # emptied between the check and the read: what the agent's user read is nothing
  reset; printf '{"version":"v1"}' > "$ST"
  printf 'rm -f %s && : > %s\n' "$ST" "$ST" > "$t/ssd-swap.sh"
  is "emptied between the check and the read$1" "$(call status)" '{"starting":true}'
}

# status: the file as the agent's user; none; empty; anything but a regular file
reset; printf '{"version":"v1","node_id":"n1"}' > "$ST"
is "status" "$(call status)" '{"raw":"{\"version\":\"v1\",\"node_id\":\"n1\"}"}'
is "status read as the agent's user with dd" "$(cut -d' ' -f1-2 "$t/ssd.log")" "nobody /bin/dd"
status_cases ""
reset; head -c 1000000 /dev/zero | tr '\0' x > "$ST"
is "a huge file: 64 KiB of it" "$(call status | jq -r '.raw | length')" 65536
# swapped between the check and the read: a FIFO (given up after 3 s), a link to a file only
# root can read, a link to /dev/zero (read as the agent: at most 64 KiB of NUL bytes), a link
# to /dev/null (read as the agent: nothing, but no empty file)
for how in "mkfifo $ST" "ln -s $t/root-only $ST" "ln -s /dev/zero $ST" "ln -s /dev/null $ST"; do
  reset; printf '{"version":"v1"}' > "$ST"
  printf 'rm -f %s && %s\n' "$ST" "$how" > "$t/ssd-swap.sh"
  start=$(date +%s)
  out="$(call status)"
  case "$out" in '{"unusable":true}') ;; *) bad "status swapped for '$how': $out" ;; esac
  [ $(($(date +%s) - start)) -le 8 ] || bad "status swapped for '$how': took $(($(date +%s) - start)) s"
done
[ "$(cat "$t/root-only")" = secret ] || bad "the root-only file changed"
# Without setsid (OpenWrt 23.05 and older): a detached dd (start-stop-daemon -b) as the agent's
# user writes into a file of that user in a directory of root's (0711) that is gone afterwards;
# the swaps end as above, a FIFO after 3 seconds with its reader killed.
sed 's/command -v setsid /command -v cmt-test-no-setsid /' "$t/plugin" > "$t/plugin-nosetsid"
grep -q 'command -v cmt-test-no-setsid ' "$t/plugin-nosetsid" || bad "the plugin no longer looks for setsid"
PLUGIN="$t/plugin-nosetsid"
reset; printf '{"version":"v1","node_id":"n1"}' > "$ST"
is "status without setsid" "$(call status)" '{"raw":"{\"version\":\"v1\",\"node_id\":\"n1\"}"}'
grep -qE "^detached nobody /bin/dd if=$ST of=/tmp/cloudme-test-read\.[A-Za-z0-9]+/out bs=65536 count=1 dir=711 owner=0 out=nobody\$" "$t/ssd.log" \
  || bad "without setsid the status is not read by a detached dd as nobody: $(cat "$t/ssd.log")"
status_cases " (without setsid)"
reset; head -c 1000000 /dev/zero | tr '\0' x > "$ST"
is "a huge file without setsid: 64 KiB of it" "$(call status | jq -r '.raw | length')" 65536
for how in "mkfifo $ST" "ln -s $t/root-only $ST" "ln -s /dev/zero $ST" "ln -s /dev/null $ST"; do
  reset; printf '{"version":"v1"}' > "$ST"
  printf 'rm -f %s && %s\n' "$ST" "$how" > "$t/ssd-swap.sh"
  start=$(date +%s)
  out="$(call status)"
  case "$out" in '{"unusable":true}') ;; *) bad "status swapped for '$how', without setsid: $out" ;; esac
  [ $(($(date +%s) - start)) -le 8 ] || bad "status swapped for '$how', without setsid: took $(($(date +%s) - start)) s"
  if grep -las -- "if=$ST" /proc/[0-9]*/cmdline >/dev/null; then bad "status swapped for '$how', without setsid: a reader is left"; fi
done
[ "$(cat "$t/root-only")" = secret ] || bad "the root-only file changed (without setsid)"
PLUGIN=""

# rpcd ends the plugin while it reads (here from a FIFO, which blocks): no process and nothing in
# /tmp is left behind, with setsid and without.
for how in plugin plugin-nosetsid; do
  reset; printf '{"version":"v1"}' > "$ST"
  printf 'rm -f %s && mkfifo %s\n' "$ST" "$ST" > "$t/ssd-swap.sh"
  rm -rf "$t/tmpdir"; mkdir "$t/tmpdir"
  before=$(ls -d /tmp/cloudme-test-read.* 2>/dev/null || true)
  PATH="$t/bin:$PATH" CMT_T="$t" TMPDIR="$t/tmpdir" sh "$t/$how" call status </dev/null >/dev/null 2>&1 &
  pid=$!
  for _ in $(seq 50); do grep -las -- "if=$ST" /proc/[0-9]*/cmdline >/dev/null && [ -p "$ST" ] && break; sleep 0.1; done
  grep -las -- "if=$ST" /proc/[0-9]*/cmdline >/dev/null || bad "$how: nobody reads: the test shows nothing"
  kill -TERM "$pid"
  rc=0; wait "$pid" || rc=$?
  [ "$rc" = 1 ] || bad "$how ended with $rc when told to stop, want 1"
  if grep -las -- "if=$ST" /proc/[0-9]*/cmdline >/dev/null; then bad "$how was told to stop: its reader is left"; fi
  [ -z "$(ls -A "$t/tmpdir")" ] || bad "$how was told to stop: left in the temporary directory: $(ls -A "$t/tmpdir")"
  [ "$(ls -d /tmp/cloudme-test-read.* 2>/dev/null || true)" = "$before" ] || bad "$how was told to stop: a directory of the reader is left"
done
# The reader is killed by its pid and the time it started: a pid alone may be another process by then.
sed -n -e '/^started() {/,/^}/p' -e '/^kill_reader() {/,/^}/p' "$t/plugin" > "$t/kill.sh"
sh -c '. "$1"; sleep 60 & reader=$!
  since=1; kill_reader; kill -0 "$reader" || { echo "another process with that pid was killed"; exit 1; }
  since=$(started "$reader"); [ -n "$since" ] || { echo "no start time"; exit 1; }
  kill_reader || exit 1; wait "$reader" 2>/dev/null
  [ -z "$(started "$reader")" ] || { echo "a start time for a process that is gone"; exit 1; }' sh "$t/kill.sh" || bad "the reader's kill"

# set: the page's options, checked, as one uci batch, then the config.change event
reset
out="$(call set '{"values":{"enabled":"1","token":"tok-1_a.B~","max_concurrency":"8","traffic_day_mb":"1024","traffic_month_mb":"",
  "allowed_kinds":["ping","dns"],"active_hours":"08:00-23:00, 23:30-02:00","log_level":"debug",
  "dl_base":"https://evil.example/dl","extra_ca":"/etc/passwd","center":"https://evil.example","channel":"beta"}}')"
is "set" "$out" '{"ok":true}'
want="
set cloudme-test.main.enabled='1'
set cloudme-test.main.token='tok-1_a.B~'
set cloudme-test.main.max_concurrency='8'
set cloudme-test.main.traffic_day_mb='1024'
delete cloudme-test.main.traffic_month_mb
delete cloudme-test.main.allowed_kinds
add_list cloudme-test.main.allowed_kinds='ping'
add_list cloudme-test.main.allowed_kinds='dns'
set cloudme-test.main.active_hours='08:00-23:00, 23:30-02:00'
set cloudme-test.main.log_level='debug'
commit cloudme-test"
is "the uci batch" "$(cat "$t/uci.batch")" "$want"
! grep -qE 'dl_base|extra_ca|center|channel' "$t/uci.batch" || bad "set wrote an option the page does not have"
grep -q '^call service event .*"package":"cloudme-test"' "$t/ubus.log" || bad "no config.change event: $(cat "$t/ubus.log" 2>/dev/null)"
# options that are not sent stay as they are; an empty list deletes the list
reset
is "set one option" "$(call set '{"values":{"allowed_kinds":[]}}')" '{"ok":true}'
is "an empty list" "$(cat "$t/uci.batch")" "$(printf '\ndelete cloudme-test.main.allowed_kinds\ncommit cloudme-test')"
# a type the page does not know, set with uci, is not taken away by saving another choice; no choice is every type
reset; echo "ping newer_kind tls" > "$t/kinds"
is "save beside a type the page does not know" "$(call set '{"values":{"allowed_kinds":["tls","dns"]}}')" '{"ok":true}'
is "the type the page does not know stays" "$(cat "$t/uci.batch")" "
delete cloudme-test.main.allowed_kinds
add_list cloudme-test.main.allowed_kinds='tls'
add_list cloudme-test.main.allowed_kinds='dns'
add_list cloudme-test.main.allowed_kinds='newer_kind'
commit cloudme-test"
reset; echo "ping newer_kind" > "$t/kinds"
is "every type" "$(call set '{"values":{"allowed_kinds":""}}')" '{"ok":true}'
is "no choice is every type" "$(cat "$t/uci.batch")" "$(printf '\ndelete cloudme-test.main.allowed_kinds\ncommit cloudme-test')"
reset
is "working hours with a tab after the comma" "$(call set '{"values":{"active_hours":"08:00-09:00,\t10:00-11:00"}}')" '{"ok":true}'
reset
is "only options the page does not have" "$(call set '{"values":{"dl_base":"https://evil.example/dl"}}' | jq -r .error)" "nothing to set"
[ ! -e "$t/uci.batch" ] || bad "uci ran for options the page does not have"
# every value the page refuses is refused, and then nothing at all is written
for v in '"enabled":"2"' '"enabled":1' '"token":"a b"' "\"token\":\"a'b\"" '"token":"a\"b"' '"token":"a\\b"' '"token":"a\nb"' \
         "\"token\":\"$(head -c 1025 /dev/zero | tr '\0' a)\"" '"max_concurrency":"65"' '"max_concurrency":"-1"' '"max_concurrency":"1a"' \
         '"max_concurrency":"0064"' '"traffic_day_mb":"1099511627777"' '"traffic_month_mb":"99999999999999"' '"traffic_day_mb":"1e3"' \
         '"active_hours":"08:00-08:00"' '"active_hours":"25:00-26:00"' '"active_hours":"8:00-9:00"' '"active_hours":"24:00-02:00"' \
         '"active_hours":"08:00-23:00,"' "\"active_hours\":\"08:00-09:00'\"" '"active_hours":"\u000108:00-23:00"' \
         '"active_hours":"08:00-23:00\u0001x"' '"active_hours":"08:00-23:00\t;"' '"active_hours":"08:00-23:00\r"' '"log_level":"trace"' '"allowed_kinds":["ping","bogus"]' \
         '"allowed_kinds":["ping","*"]' '"allowed_kinds":[{"a":1}]' '"allowed_kinds":{"a":1}' '"token":["x"]'; do
  reset
  out="$(call set "{\"values\":{\"log_level\":\"info\",$v}}")"
  case "$out" in *'"error"'*) ;; *) bad "set accepted {$v}: $out" ;; esac
  [ ! -e "$t/uci.batch" ] || bad "set {$v}: uci ran: $(cat "$t/uci.batch")"
done
reset
case "$(call set 'not json')" in *'"error"'*) ;; *) bad "set accepted input that is not JSON" ;; esac
[ ! -e "$t/uci.batch" ] || bad "uci ran for input that is not JSON"
is "an unknown method" "$(call bogus | jq -r .error)" "unknown method"

# the ujail of OpenWrt 21.02 on a router that has been up for 24.9 to 49.7 days: the page says that
# the router has to be restarted, whatever else it says; with any other ujail or uptime it does not
echo ELF > "$t/ujail"; chmod +x "$t/ujail"
for c in "2156040.63 true" "100.00 null"; do
  read -r up want <<< "$c"; echo "$up 90.00" > "$t/uptime"
  reset; services agent true
  is "old ujail, up for $up s" "$(call status | jq -c '[.starting, .restart_router]')" "[true,$want]"
  printf '{"version":"v1"}' > "$ST"; chown nobody "$ST"
  is "old ujail, up for $up s, a status" "$(call status | jq -c '[.raw, .restart_router]')" "[\"{\\\"version\\\":\\\"v1\\\"}\",$want]"
done
echo "import environment variable" > "$t/ujail"; echo "2156040.63 90.00" > "$t/uptime"
is "a newer ujail" "$(call status | jq -c '.restart_router')" null
rm -f "$t/ujail" "$t/uptime"

[ "$fail" = 0 ] && echo "check-luci-rpc: OK"
exit "$fail"
