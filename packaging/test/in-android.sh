#!/bin/sh
# Runs inside alpine:3.22 (BusyBox, as Magisk runs module scripts; started by
# host-android.sh). Tests the Magisk module's scripts (agent/packaging/android) with a
# stand-in agent:
#  1. customize.sh: keeps the build of the phone's CPU, refuses an old Android, an unknown
#     CPU and a damaged binary;
#  2. the install token: bind refuses what is no token; a token file in the Download folder
#     is taken (the newest), every such file is deleted, a file that is no token is only
#     deleted; the token leaves agent.conf when the agent has connected or was rejected;
#  3. the supervisor: exit code 75 restarts at once, a crash after a growing delay; no
#     CMT_LAUNCHED in the agent's environment, CMT_TZ_OFFSET from the phone's clock unless
#     agent.conf sets it; one supervisor only; stop leaves no agent;
#  4. ONLY_CELLULAR: no agent on Wi-Fi, started on mobile data, stopped on Wi-Fi again; with
#     ONLY_CELLULAR=0 on any network;
#  5. the wake lock: charging (taken while a charger is online or the battery charges, given
#     back otherwise), always, off;
#  6. disabled or removed in the Magisk app: the node stops; purge deletes everything;
#  7. a phone is a node once identity.json has a node ID, not as soon as the agent
#     wrote its key there: until then token files are taken (and the waiting agent starts over),
#     and customize.sh says how to add the phone; import-token tells a missing file from a bad
#     one; agent_pids reads the command lines with one grep, not a tr for each process, and
#     still finds exactly the module's agents (command lines of its own, with NUL separators,
#     under CMT_TEST_PROC: the stand-in's own command line starts with /bin/sh).
set -eu
pk=/src/agent/packaging/android
MOD=/data/adb/modules/cloudme-test
DATA=/data/adb/cloudme-test
RUN=$DATA/run
CONF=$DATA/agent.conf
DL=/data/media/0/Download
SYSP=/fake/sys/power
PS=/fake/power_supply
STUB=/tmp/stub
export CMT_TEST_SYS_POWER=$SYSP CMT_TEST_POWER_SUPPLY=$PS CMT_TEST_TICK=2 CMT_INSTALL_WAIT_SEC=5
TOKEN=cmtn_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
TOKEN2=cmtn_BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB
# identity.json as the agent writes it (identity.go): its key first, the node ID once registered.
KEYONLY=$(printf '{\n  "format": 1,\n  "private_key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="\n}')
NODE=$(printf '{\n  "format": 1,\n  "private_key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",\n  "node_id": "n4yTestNode01"\n}')

fail() {
	echo "FAIL $*"
	for f in "$RUN/supervisor.log" "$STUB/starts"; do
		if [ -f "$f" ]; then echo "--- $f"; tail -n 30 "$f"; fi
	done
	echo "--- processes"
	ps -o pid,ppid,args 2> /dev/null || ps
	for f in "$RUN/supervisor.pid" "$STUB/running" "$STUB/mode" "$STUB/net" "$RUN/stopping" "$MOD/disable" "$MOD/remove"; do
		if [ -e "$f" ]; then echo "--- $f: $(cat "$f" 2> /dev/null)"; fi
	done
	exit 1
}
step() { echo "ok   $*"; }
svc() { sh "$MOD/cloudme-test.sh" "$@"; }
# cleanup stops whatever a failed step left running.
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() { svc stop > /dev/null 2>&1 || true; }
trap cleanup EXIT

# waitfor SECONDS WHAT COMMAND...: COMMAND succeeds within SECONDS.
waitfor() {
	n=$1 what=$2
	shift 2
	i=0
	while ! "$@"; do
		i=$((i + 1))
		[ "$i" -le $((n * 5)) ] || fail "$what (not within ${n}s)"
		sleep 0.2
	done
}
# agents counts the stand-ins alive now (each one adds its pid to $STUB/all).
agents() {
	n=0
	if [ -f "$STUB/all" ]; then
		while read -r p; do
			if kill -0 "$p" 2> /dev/null; then n=$((n + 1)); fi
		done < "$STUB/all"
	fi
	echo "$n"
}
running() { [ -s "$STUB/running" ] && kill -0 "$(cat "$STUB/running")" 2> /dev/null; }
not_running() { ! running; }
# grep -c prints 0 for an empty file and fails: "|| echo 0" would print a second 0.
starts() {
	n=$(grep -c . "$STUB/starts" 2> /dev/null)
	echo "${n:-0}"
}
starts_at_least() { [ "$(starts)" -ge "$1" ]; }

# --- the module, with a stand-in agent ------------------------------------------------------
mkdir -p "$MOD/bin" "$DL" "$SYSP" "$PS/battery" "$PS/usb" "$STUB"
cp "$pk/cloudme-test.sh" "$pk/service.sh" "$pk/uninstall.sh" "$pk/action.sh" "$pk/module.conf" "$MOD/"
sed 's/@VERSION@/v1.5.0/; s/@VERSIONCODE@/10500/' "$pk/module.prop.in" > "$MOD/module.prop"
echo Battery > "$PS/battery/type"
echo Discharging > "$PS/battery/status"
echo USB > "$PS/usb/type"
echo 0 > "$PS/usb/online"
: > "$SYSP/wake_lock"
: > "$SYSP/wake_unlock"
echo "transport=cellular interface=rmnet_data0 dns=2 nat64=no" > "$STUB/net"
echo stay > "$STUB/mode"
# The stand-in: run records its start and environment and does what $STUB/mode says (stay:
# until SIGTERM; crash: exit 1; upgrade: exit 75 once, then stay); netinfo prints $STUB/net;
# status is connected while $STUB/connected exists, else reports $STUB/phase.
cat > "$MOD/bin/cloudme-test-agent" << 'EOS'
#!/bin/sh
S=/tmp/stub
case "$1" in
run)
	echo "$(date +%s) launched=${CMT_LAUNCHED:-} tz=${CMT_TZ_OFFSET:-} awake=${CMT_PHONE_AWAKE:-} args=$*" >> "$S/starts"
	case "$(cat "$S/mode")" in
	crash) exit 1 ;;
	upgrade) echo stay > "$S/mode"; exit 75 ;;
	esac
	echo $$ > "$S/running"
	echo $$ >> "$S/all"
	trap 'rm -f "$S/running"; exit 0' TERM
	while :; do sleep 1; done
	;;
netinfo)
	cat "$S/net"
	case "$(cat "$S/net")" in transport=none*) exit 3 ;; esac
	;;
status)
	if [ -f "$S/connected" ]; then echo '{"phase": "connected"}'; exit 0; fi
	echo "{\"phase\": \"$(cat "$S/phase" 2> /dev/null)\"}"
	exit 3
	;;
esac
EOS
chmod 0755 "$MOD/bin/cloudme-test-agent" "$MOD/cloudme-test.sh"
for f in "$pk"/*.sh; do sh -n "$f" || fail "syntax of $f"; done
step "the scripts parse"

# --- 1. customize.sh --------------------------------------------------------------------------
# shellcheck disable=SC2317,SC2329 # called by customize.sh, which custom() sources (SC2317 in older shellcheck)
ui_print() { :; }
abort() {
	echo "$1" > /tmp/aborted
	exit 1
}
set_perm() { :; }
set_perm_recursive() { :; }
custom() { # ARCH API: run customize.sh on a fresh copy of the package in a subshell
	rm -rf /tmp/inst /tmp/aborted
	mkdir -p /tmp/inst/bin
	cp "$pk/module.conf" /tmp/inst/
	sed 's/@VERSION@/v1.5.0/; s/@VERSIONCODE@/10500/' "$pk/module.prop.in" > /tmp/inst/module.prop
	for a in arm64 armv7 amd64; do echo "agent $a" > "/tmp/inst/bin/cloudme-test-agent-$a"; done
	(cd /tmp/inst/bin && sha256sum cloudme-test-agent-* > SHA256SUMS)
	(
		# shellcheck disable=SC2034 # read by customize.sh
		MODPATH=/tmp/inst ARCH=$1 API=$2
		# shellcheck disable=SC1091
		. "$pk/customize.sh"
	) > /dev/null 2>&1
}
custom arm64 34 || fail "customize.sh failed on arm64: $(cat /tmp/aborted 2> /dev/null)"
[ "$(cat /tmp/inst/bin/cloudme-test-agent)" = "agent arm64" ] || fail "customize.sh kept the wrong build"
[ "$(ls /tmp/inst/bin)" = cloudme-test-agent ] || fail "customize.sh left other builds: $(ls /tmp/inst/bin)"
[ -f "$DATA/module.conf" ] || fail "customize.sh made no module.conf"
custom arm 26 || fail "customize.sh failed on arm"
[ "$(cat /tmp/inst/bin/cloudme-test-agent)" = "agent armv7" ] || fail "arm is not armv7"
custom x86 30 && fail "an x86 phone was accepted"
grep -q "not supported" /tmp/aborted || fail "x86: $(cat /tmp/aborted)"
custom arm64 25 && fail "Android 7 was accepted"
rm -rf /tmp/inst && mkdir -p /tmp/inst/bin
(
	cp "$pk/module.conf" /tmp/inst/
	cp "$MOD/module.prop" /tmp/inst/
	echo good > /tmp/inst/bin/cloudme-test-agent-arm64
	(cd /tmp/inst/bin && sha256sum cloudme-test-agent-arm64 > SHA256SUMS)
	echo damaged > /tmp/inst/bin/cloudme-test-agent-arm64
	# shellcheck disable=SC2034 # read by customize.sh
	MODPATH=/tmp/inst ARCH=arm64 API=34
	# shellcheck disable=SC1091
	. "$pk/customize.sh"
) > /dev/null 2>&1 && fail "a damaged binary was installed"
grep -q damaged /tmp/aborted || fail "damaged: $(cat /tmp/aborted)"
step "customize.sh keeps the right build and refuses old Android, other CPUs and damaged binaries"
# What customize.sh says: a phone whose identity.json has no node ID yet (the
# agent ran without a token) is no node; one with a node ID is.
# shellcheck disable=SC2317,SC2329 # called by customize.sh, which custom() sources (SC2317 in older shellcheck)
ui_print() { echo "$*" >> /tmp/ui; }
printf '%s\n' "$KEYONLY" > "$DATA/identity.json"
rm -f /tmp/ui
custom arm64 34 || fail "customize.sh failed: $(cat /tmp/aborted 2> /dev/null)"
grep -q "To add this phone to your account" /tmp/ui || fail "customize.sh took a phone without a node ID for a node: $(cat /tmp/ui)"
grep -q "a node already" /tmp/ui && fail "customize.sh said both: $(cat /tmp/ui)"
printf '%s\n' "$NODE" > "$DATA/identity.json"
rm -f /tmp/ui
custom arm64 34 || fail "customize.sh failed: $(cat /tmp/aborted 2> /dev/null)"
grep -q "This phone is a node already" /tmp/ui || fail "customize.sh did not see the node ID: $(cat /tmp/ui)"
rm -f /tmp/ui "$DATA/identity.json"
# shellcheck disable=SC2317,SC2329 # called by customize.sh, which custom() sources (SC2317 in older shellcheck)
ui_print() { :; }
step "customize.sh: a phone is a node once identity.json has a node ID"

# --- 2. the token: bind -------------------------------------------------------------------------
svc bind "cmtn_short" > /dev/null 2>&1 && fail "bind took a short token"
svc bind "$TOKEN
CMT_CENTER=https://evil.example" > /dev/null 2>&1 && fail "bind took a token with a second line"
[ ! -f "$CONF" ] || ! grep -q CMT_ "$CONF" || fail "a refused token reached agent.conf"
echo rejected_never > "$STUB/phase"
( sleep 2 && touch "$STUB/connected" ) &
svc bind "$TOKEN" > /tmp/bind.out 2>&1 || fail "bind failed: $(cat /tmp/bind.out)"
grep -q connected /tmp/bind.out || fail "bind did not wait for the connection: $(cat /tmp/bind.out)"
grep -q CMT_TOKEN "$CONF" && fail "the token stayed in agent.conf after the connection"
[ "$(stat -c %a "$CONF")" = 600 ] || fail "agent.conf is $(stat -c %a "$CONF")"
running || fail "no agent after bind"
svc stop > /dev/null
not_running || fail "an agent after stop"
rm -f "$STUB/connected"
step "bind refuses what is no token, waits for the connection and then forgets the token"

# --- 2a. the channel: stable, like every node; the beta the module wrote before v2.0.0 goes ------
# try <agent.conf before> <agent.conf after a start>
try() {
	printf '%b' "$1" > "$CONF"
	chmod 0600 "$CONF"
	svc start > /dev/null
	waitfor 6 "no agent" running
	svc stop > /dev/null
	[ "$(cat "$CONF")" = "$(printf '%b' "$2")" ] || fail "agent.conf '$1' became '$(cat "$CONF")', want '$2'"
	[ "$(stat -c %a "$CONF")" = 600 ] || fail "agent.conf is $(stat -c %a "$CONF")"
}
saved=$(cat "$CONF")
grep -q CMT_CHANNEL "$CONF" && fail "the module wrote a channel: $saved"
mark='# CMT_CHANNEL_SET_BY=installer'
try "$mark\nCMT_CHANNEL=beta\n" ''
try "CMT_MAX_CONCURRENCY=2\n$mark\nCMT_CHANNEL=beta\nCMT_LOG=debug\n" 'CMT_MAX_CONCURRENCY=2\nCMT_LOG=debug'
try "CMT_MAX_CONCURRENCY=2\n$mark\nCMT_CHANNEL=beta" 'CMT_MAX_CONCURRENCY=2' # no newline at the end
# The owner's: no mark right above it, another value under the mark, any form the agent reads.
for line in 'CMT_CHANNEL=beta' 'CMT_CHANNEL=stable' ' CMT_CHANNEL = "stable"' "CMT_CHANNEL='beta'" 'CMT_CHANNEL=' '#CMT_CHANNEL=beta' \
	"$mark\nCMT_CHANNEL=stable" "$mark\nCMT_LOG=debug\nCMT_CHANNEL=beta" "$mark"; do
	try "$line\n" "$line"
done
printf '%s\n' "$saved" > "$CONF"
chmod 0600 "$CONF"
step "the module writes no channel; the beta it wrote before v2.0.0 goes; an owner's channel stays, in any form"

# --- 2. the token: the Download folder ---------------------------------------------------------
echo token_rejected > "$STUB/phase"
printf '%s\n' "$TOKEN" > "$DL/cloudme-test-token (1).txt"
touch -d '2020-01-01' "$DL/cloudme-test-token (1).txt"
printf '%s\r\n' "$TOKEN2" > "$DL/cloudme-test-token.txt"
echo "not mine" > "$DL/other.txt"
svc start > /dev/null
waitfor 10 "the token file was not taken" grep -q "CMT_TOKEN=$TOKEN2" "$CONF"
for f in "$DL"/cloudme-test-token*; do [ ! -e "$f" ] || fail "token file left: $f"; done
[ -f "$DL/other.txt" ] || fail "another file was deleted"
waitfor 10 "a rejected token stayed in agent.conf" sh -c "! grep -q CMT_TOKEN '$CONF'"
svc stop > /dev/null
echo "cmtn_tooshort" > "$DL/cloudme-test-token.txt"
svc start > /dev/null
waitfor 10 "a file without a token was not deleted" sh -c "[ ! -e '$DL/cloudme-test-token.txt' ]"
grep -q CMT_TOKEN "$CONF" && fail "a bad token file reached agent.conf"
svc stop > /dev/null
printf '%s\n' "$NODE" > "$DATA/identity.json"
printf '%s\n' "$TOKEN" > "$DL/cloudme-test-token.txt"
svc start > /dev/null
sleep 3
[ -f "$DL/cloudme-test-token.txt" ] || fail "a node with a node ID took a token file"
svc stop > /dev/null
rm -f "$DL/cloudme-test-token.txt"
step "token files: the newest is taken, all are deleted, a bad one only deleted; none once the node has a node ID"

# --- 2b. a phone that is no node yet -----------------------------------------
# The agent wrote identity.json (its key, no node ID) before it found no token, and waits
# (need_token) without reading agent.conf again: a token file that comes now is taken, and the
# supervisor starts the agent over so that it registers with it.
printf '%s\n' "$KEYONLY" > "$DATA/identity.json"
echo need_token > "$STUB/phase"
: > "$STUB/starts"
svc start > /dev/null
waitfor 6 "no agent" running
first=$(cat "$STUB/running")
sleep 3
[ "$(starts)" = 1 ] || fail "$(starts) starts before the token file"
printf '%s\n' "$TOKEN" > "$DL/cloudme-test-token.txt"
waitfor 10 "a phone without a node ID did not take the token file" grep -q "CMT_TOKEN=$TOKEN" "$CONF"
[ ! -e "$DL/cloudme-test-token.txt" ] || fail "the token file was left"
restarted() { running && [ "$(cat "$STUB/running")" != "$first" ] && [ "$(starts)" -ge 2 ]; }
waitfor 10 "the agent waiting for a token was not started again" restarted
grep -q "restarting the agent with the install token" "$RUN/supervisor.log" || fail "the restart is not in the log"
svc stop > /dev/null
sed -i '/CMT_TOKEN/d' "$CONF"
rm -f "$DATA/identity.json"
step "a phone without a node ID takes a token file and starts the waiting agent over"

# --- 2c. import-token: no file, or a file that holds no token -----------------
echo "cmtn_tooshort" > "$DL/cloudme-test-token.txt"
svc import-token > /tmp/imp.out 2>&1 && fail "import-token took a bad file: $(cat /tmp/imp.out)"
grep -q "held no valid install token; it was deleted" /tmp/imp.out || fail "import-token of a bad file said: $(cat /tmp/imp.out)"
grep -q "no install token file" /tmp/imp.out && fail "import-token of a bad file said there was none: $(cat /tmp/imp.out)"
[ ! -e "$DL/cloudme-test-token.txt" ] || fail "the bad token file was kept"
svc import-token > /tmp/imp.out 2>&1 && fail "import-token without a file succeeded"
grep -q "no install token file in the Download folder" /tmp/imp.out || fail "import-token without a file said: $(cat /tmp/imp.out)"
grep -q CMT_TOKEN "$CONF" && fail "a token reached agent.conf"
step "import-token says whether the file was missing or held no token"

# --- 2d. import-token from a root shell on Android 8 (toybox head without -c, seen in N3a, API 26) ---
# A shell other than Magisk's BusyBox ash (su -c 'sh ...': mksh and toybox) finds /system/bin's
# programs; Android 8's toybox head knows no -c. The token is still read.
mkdir -p /system/bin
cat > /system/bin/head << 'EOS'
#!/bin/sh
case " $* " in *" -c "*) echo "head: not integer: c" >&2; exit 1 ;; esac
exec /usr/bin/head "$@"
EOS
chmod 0755 /system/bin/head
touch "$STUB/connected"
printf '%s\n' "$TOKEN" > "$DL/cloudme-test-token.txt"
svc import-token > /tmp/imp.out 2>&1 || fail "import-token with Android 8's head: $(cat /tmp/imp.out)"
grep -q "cloudme-test: connected" /tmp/imp.out || fail "import-token with Android 8's head said: $(cat /tmp/imp.out)"
[ ! -e "$DL/cloudme-test-token.txt" ] || fail "the token file was left"
svc stop > /dev/null
rm -f /system/bin/head "$STUB/connected"
sed -i '/CMT_TOKEN/d' "$CONF"
step "import-token reads the token file without head -c (Android 8's toybox has none)"

# --- 3. the supervisor ---------------------------------------------------------------------------
: > "$STUB/starts"
echo upgrade > "$STUB/mode"
svc start > /dev/null
waitfor 6 "no restart after exit code 75" starts_at_least 2
waitfor 6 "the agent does not run after 75" running
grep -q "launched= " "$STUB/starts" || fail "CMT_LAUNCHED was inherited: $(cat "$STUB/starts")"
grep -q "tz=[+-][0-9][0-9][0-9][0-9] " "$STUB/starts" || fail "no CMT_TZ_OFFSET: $(cat "$STUB/starts")"
grep -q -- "--platform android --config-dir $DATA --state-dir $DATA/state --run-dir $RUN --bin-dir $DATA/bin" "$STUB/starts" ||
	fail "agent arguments: $(cat "$STUB/starts")"
svc start | grep -q "already running" || fail "a second supervisor"
[ "$(agents)" = 1 ] || fail "$(agents) agents"
svc stop > /dev/null
not_running || fail "an agent after stop"
: > "$STUB/starts"
echo crash > "$STUB/mode"
svc start > /dev/null
sleep 9
n=$(starts)
if [ "$n" -lt 2 ] || [ "$n" -gt 3 ]; then fail "$n starts of a crashing agent in 9 s, want 2 or 3 (5 s, then 10 s)"; fi
svc stop > /dev/null
echo stay > "$STUB/mode"
echo "CMT_TZ_OFFSET=+0930" >> "$CONF"
: > "$STUB/starts"
svc start > /dev/null
waitfor 6 "no agent" running
grep -q "tz= " "$STUB/starts" || fail "CMT_TZ_OFFSET exported over agent.conf's: $(cat "$STUB/starts")"
svc stop > /dev/null
step "75 restarts at once, crashes after 5 s, 10 s, ...; clean environment; one supervisor; stop is complete"

# --- 4. ONLY_CELLULAR ----------------------------------------------------------------------------
echo "transport=wifi interface=wlan0 dns=1 nat64=no" > "$STUB/net"
: > "$STUB/starts"
svc start > /dev/null
sleep 5
[ "$(starts)" = 0 ] || fail "the agent ran on Wi-Fi"
echo "transport=cellular interface=rmnet_data0 dns=2 nat64=no" > "$STUB/net"
waitfor 6 "no agent on mobile data" running
echo "transport=wifi interface=wlan0 dns=1 nat64=no" > "$STUB/net"
waitfor 8 "the agent kept running on Wi-Fi" not_running
echo "transport=none" > "$STUB/net"
sleep 3
not_running || fail "an agent without a network"
sed -i 's/^ONLY_CELLULAR=.*/ONLY_CELLULAR=0/' "$DATA/module.conf"
waitfor 8 "ONLY_CELLULAR=0 does not run on any network" running
svc stop > /dev/null
sed -i 's/^ONLY_CELLULAR=.*/ONLY_CELLULAR=1/' "$DATA/module.conf"
echo "transport=cellular interface=rmnet_data0 dns=2 nat64=no" > "$STUB/net"
step "ONLY_CELLULAR: the node runs on mobile data only (and anywhere with 0)"

# --- 5. the wake lock ----------------------------------------------------------------------------
locked() { tail -n 1 "$SYSP/wake_lock" | grep -qx cloudme-test; }
unlocked() { [ "$(cat "$SYSP/wake_unlock")" = cloudme-test ] && : > "$SYSP/wake_lock"; }
svc start > /dev/null
sleep 3
[ -s "$SYSP/wake_lock" ] && fail "a wake lock while discharging"
echo 1 > "$PS/usb/online"
waitfor 6 "no wake lock while charging" locked
echo 0 > "$PS/usb/online"
waitfor 6 "the wake lock was kept on battery" unlocked
echo Charging > "$PS/battery/status"
waitfor 6 "no wake lock while the battery charges" locked
: > "$SYSP/wake_unlock"
echo Discharging > "$PS/battery/status"
waitfor 6 "the wake lock was kept" unlocked
sed -i 's/^WAKELOCK=.*/WAKELOCK=always/' "$DATA/module.conf"
waitfor 6 "WAKELOCK=always" locked
: > "$SYSP/wake_unlock"
sed -i 's/^WAKELOCK=.*/WAKELOCK=off/' "$DATA/module.conf"
waitfor 6 "WAKELOCK=off" unlocked
sed -i 's/^WAKELOCK=.*/WAKELOCK=always/' "$DATA/module.conf"
waitfor 6 "WAKELOCK=always again" locked
: > "$SYSP/wake_unlock"
svc stop > /dev/null
[ "$(cat "$SYSP/wake_unlock")" = cloudme-test ] || fail "stop kept the wake lock"
sed -i 's/^WAKELOCK=.*/WAKELOCK=charging/' "$DATA/module.conf"
step "wake lock: charging, always and off; given back on stop"

# --- 5a. the agent wakes the phone by itself, unless the owner lets it sleep through ---------------
last_awake() { tail -n 1 "$STUB/starts" | grep -o 'awake=[01]*'; }
: > "$STUB/starts"
svc start > /dev/null
waitfor 6 "no agent" running
[ "$(last_awake)" = awake=1 ] || fail "the agent was started with $(last_awake), WAKELOCK=charging"
sed -i 's/^WAKELOCK=.*/WAKELOCK=always/' "$DATA/module.conf"
sleep 4
[ "$(starts)" = 1 ] || fail "always restarted the agent"
sed -i 's/^WAKELOCK=.*/WAKELOCK=off/' "$DATA/module.conf"
waitfor 12 "WAKELOCK=off did not restart the agent" sh -c "tail -n 1 '$STUB/starts' | grep -q 'awake=0 '"
waitfor 6 "no agent" running
sed -i 's/^WAKELOCK=.*/WAKELOCK=charging/' "$DATA/module.conf"
waitfor 12 "WAKELOCK=charging did not restart the agent" sh -c "tail -n 1 '$STUB/starts' | grep -q 'awake=1 '"
svc stop > /dev/null
step "CMT_PHONE_AWAKE follows WAKELOCK; a change of it restarts the agent"

# --- 6. disabled, removed, purge ----------------------------------------------------------------
svc start > /dev/null
waitfor 6 "no agent" running
touch "$MOD/disable"
waitfor 25 "the node kept running in a disabled module" not_running
waitfor 6 "the supervisor stayed" test ! -f "$RUN/supervisor.pid"
rm -f "$MOD/disable"
svc start > /dev/null
waitfor 6 "no agent" running
touch "$MOD/remove"
waitfor 25 "the node kept running in a removed module" not_running
rm -f "$MOD/remove"
# Started again at once, while the old supervisor may still be on its way out: the start waits
# for it instead of taking it for a running one (seen in CI: the node stayed off).
svc start > /dev/null
waitfor 6 "no agent after a start right after remove" running
sh "$MOD/uninstall.sh" > /dev/null 2>&1 || fail "uninstall.sh failed"
not_running || fail "an agent after uninstall"
[ ! -e "$DATA" ] || fail "$DATA is left after uninstall"
step "disable and remove stop the node; uninstall deletes $DATA"

# --- 7. agent_pids reads the command lines with one grep -----------------------
# A phone runs hundreds of processes; a tr for each made stop take 22 s on one. tr is counted
# through /system/bin, which comes first in the script's PATH.
mkdir -p /system/bin
cat > /system/bin/tr << 'EOS'
#!/bin/sh
echo x >> /tmp/tr.count
exec /usr/bin/tr "$@"
EOS
chmod 0755 /system/bin/tr
rm -f /tmp/tr.count "$CONF"
svc start > /dev/null
waitfor 6 "no agent" running
busy=""
i=0
while [ "$i" -lt 100 ]; do
	sleep 300 &
	busy="$busy $!"
	i=$((i + 1))
done
: > /tmp/tr.count
svc stop > /dev/null
n=$(grep -c . /tmp/tr.count || true)
# shellcheck disable=SC2086 # process ids only
kill $busy 2> /dev/null || true
not_running || fail "an agent after stop"
[ "${n:-0}" -ge 1 ] || fail "tr was not counted (is it run from /system/bin?)"
[ "$n" -le 10 ] || fail "stop ran tr $n times with 100 more processes"
rm -f /system/bin/tr /tmp/tr.count
step "stop looks at the command lines of the agent's processes only ($n tr)"

# agent_pids finds the module's agents by their command lines, NUL-separated as the kernel keeps
# them: the module's program or an upgraded one in bin/, then "run"; nothing else. A start finds
# such an agent left over (its supervisor killed) and stops it first; one that does not stop makes
# the start fail ("an agent that was left running does not stop"), which is what shows here: the
# pids are above the kernel's PID_MAX_LIMIT (4194304), so nothing is signalled. Each case is a fresh process table.
P=/tmp/fakeproc
fake() { # PID ARG...: a process whose command line is the arguments
	pid=$1
	shift
	mkdir -p "$P/$pid"
	printf '%s\0' "$@" > "$P/$pid/cmdline"
}
startfails() { ! CMT_TEST_PROC=$P svc start > /tmp/start.out 2>&1 && grep -q "an agent that was left running does not stop" /tmp/start.out; }
CMT_STOP() { CMT_TEST_PROC=$P svc stop > /dev/null 2>&1 || true; }
rm -rf "$P"
fake 5000101 tail -f "$MOD/bin/cloudme-test-agent"
fake 5000102 "$MOD/bin/cloudme-test-agent" status --platform android
fake 5000103 grep -l -F -e "$MOD/bin/cloudme-test-agent" -e "$DATA/bin/cloudme-test-agent-"
fake 5000104 /bin/sh "$MOD/bin/cloudme-test-agent" run --platform android
fake 5000105 "$DATA/bin/cloudme-test-agent-v1.5.2" netinfo
mkdir -p "$P/5000106" && : > "$P/5000106/cmdline"
CMT_TEST_PROC=$P svc start > /tmp/start.out 2>&1 || fail "start took one of these for an agent: $(cat /tmp/start.out)"
waitfor 6 "no agent" running
CMT_STOP
rm -rf "$P"
fake 5000201 "$MOD/bin/cloudme-test-agent" run --platform android --config-dir "$DATA"
startfails || fail "start did not see the module's agent left running: $(cat /tmp/start.out)"
CMT_STOP
rm -rf "$P"
fake 5000301 "$DATA/bin/cloudme-test-agent-v1.5.2" run --platform android --config-dir "$DATA"
startfails || fail "start did not see an upgraded agent left running: $(cat /tmp/start.out)"
CMT_STOP
rm -rf "$P"
step "agent_pids finds the module's agent and an upgraded one, and nothing else"

echo "PASS in-android"
