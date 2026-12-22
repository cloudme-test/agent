#!/system/bin/sh
# Start, stop and supervise the Cloud.me Test agent on a rooted Android phone (v1.5): the
# script of the Magisk module (KernelSU and APatch run the same module). service.sh runs
# "cloudme-test.sh start" at every boot.
#
# Usage: cloudme-test.sh start|stop|restart|status|bind TOKEN|import-token|purge
#   start         start the supervisor (it starts the agent); nothing when it runs already
#   stop          stop the supervisor and every agent process
#   status        the module's state, then `cloudme-test-agent status`
#   bind TOKEN    store a one-time install token, restart, wait until the agent has used it
#   import-token  read the token file the member center downloads (see below), restart
#   purge         stop, give up the wake lock and delete /data/adb/cloudme-test (uninstall)
#
# The agent runs as root, as Magisk starts it. Everything it keeps is in
# /data/adb/cloudme-test (root only), outside the module directory, which a module update
# replaces: agent.conf (the install token while it is unused), identity.json, state/, run/
# (status.json, agent.log, this script's log) and bin/ (the agent's own upgrades). The
# module's settings are module.conf there (WAKELOCK, ONLY_CELLULAR; see that file).
#
# The supervisor
#   - starts the agent and restarts it at once after exit code 75 (upgrade or rollback),
#     after any other exit with a delay growing from 5 seconds to 5 minutes (a run of more
#     than a minute starts the delay over); it never gives up;
#   - with ONLY_CELLULAR=1 (the default) runs the agent only while the phone's default
#     network is mobile data (`cloudme-test-agent netinfo`): it stops the agent on Wi-Fi
#     and starts it again on mobile data;
#   - keeps the phone awake as WAKELOCK says (charging, the default: while charging;
#     always; off) with the kernel's /sys/power/wake_lock;
#   - takes an install token from the member center's token file in the Download folder
#     (cloudme-test-token.txt, or "cloudme-test-token (1).txt" ...) while the node has no
#     node ID (registered): a file that is exactly one install token is stored in agent.conf
#     and the agent, which waits for a token without reading agent.conf again, starts over;
#     every such file is deleted once read, valid or not (the token is single-use, and any app
#     with access to all files can read the Download folder). The token is removed from
#     agent.conf as soon as the agent has connected or the center has rejected it;
#   - stops everything when the module is disabled or removed in the Magisk app.
#
# Variables named CMT_TEST_* move the paths for the packaging tests only; nothing shipped
# sets them.
PATH=/system/bin:/system/xbin:/sbin:/bin:/usr/bin
export PATH
umask 077
# The agent sets CMT_LAUNCHED itself when it starts an upgraded binary; an inherited one
# would stop it from doing so.
unset CMT_LAUNCHED

MODDIR=${CMT_TEST_MODDIR:-/data/adb/modules/cloudme-test}
DATA=${CMT_TEST_DATA:-/data/adb/cloudme-test}
SYS_POWER=${CMT_TEST_SYS_POWER:-/sys/power}
SUPPLY=${CMT_TEST_POWER_SUPPLY:-/sys/class/power_supply}
DOWNLOAD=${CMT_TEST_DOWNLOAD:-/data/media/0/Download}
TICK=${CMT_TEST_TICK:-20}
PROC=${CMT_TEST_PROC:-/proc}
RUN=$DATA/run
CONF=$DATA/agent.conf
MCONF=$DATA/module.conf
AGENT=$MODDIR/bin/cloudme-test-agent
SUP=$RUN/supervisor.pid
SLOG=$RUN/supervisor.log
LOCK=cloudme-test
STOP_SEC=15
WAIT_SEC=${CMT_INSTALL_WAIT_SEC:-90}

# note MESSAGE appends a line to the supervisor's log (kept below 64 KiB).
note() {
	[ -d "$RUN" ] || return 0
	if [ -f "$SLOG" ] && [ "$(wc -c < "$SLOG" 2>/dev/null || echo 0)" -gt 65536 ]; then
		mv -f "$SLOG" "$SLOG.1"
	fi
	echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >> "$SLOG"
}

# conf KEY DEFAULT prints KEY of module.conf (letters, digits and _ only), else DEFAULT.
conf() {
	v=""
	if [ -f "$MCONF" ]; then
		v=$(sed -n "s/^[[:space:]]*$1=\([A-Za-z0-9_]*\)[[:space:]]*\$/\1/p" "$MCONF" | tail -n 1)
	fi
	echo "${v:-$2}"
}

# prep_dirs prepares /data/adb/cloudme-test: directories of root's that only root can enter.
prep_dirs() {
	for d in "$DATA" "$DATA/state" "$RUN" "$DATA/bin"; do
		if [ -L "$d" ] || { [ -e "$d" ] && [ ! -d "$d" ]; }; then rm -f -- "$d"; fi
		[ -d "$d" ] || mkdir -p -- "$d" || return 1
		chown 0:0 "$d" 2>/dev/null
	done
	chmod 0700 "$DATA" "$DATA/state" "$RUN"
	chmod 0755 "$DATA/bin"
}

# --- the install token ------------------------------------------------------------------

# valid_token T: T is "cmtn_" and 43 base64url characters, nothing else.
valid_token() {
	case "$1" in
	cmtn_*) ;;
	*) return 1 ;;
	esac
	case "$1" in
	*[!A-Za-z0-9_-]*) return 1 ;;
	esac
	[ "${#1}" -eq 48 ]
}

has_token() { grep -q '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$CONF" 2>/dev/null; }

# write_conf [TOKEN] rewrites agent.conf without its CMT_TOKEN line, with CMT_TOKEN=TOKEN
# when TOKEN is given; mode 0600, replaced in one rename. The temporary file is this
# process's own: bind and the supervisor may both drop a used token at the same moment, and
# with one shared name either could remove the other's file and fail (seen in CI: bind said
# "connected" with the token still in agent.conf for a moment).
write_conf() {
	new=$CONF.new.$$
	rm -f -- "$new"
	{
		if [ -f "$CONF" ]; then grep -v '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$CONF"; fi
		if [ -n "${1:-}" ]; then echo "CMT_TOKEN=$1"; fi
	} > "$new" && chmod 0600 "$new" && mv -f -- "$new" "$CONF"
}

forget_token() {
	if has_token; then write_conf; fi
}

# CHANNEL_MARK is the line this script put above the CMT_CHANNEL=beta it wrote before v2.0.0, when
# Android was in the beta channel only: that channel was the installer's, not the owner's choice.
CHANNEL_MARK='# CMT_CHANNEL_SET_BY=installer'

# leave_beta takes those two lines out of agent.conf, so the node follows the stable channel like
# every other one. A channel the owner chose (no mark right above it, or not beta) stays.
leave_beta() {
	grep -qxF -e "$CHANNEL_MARK" "$CONF" 2> /dev/null || return 0
	new=$CONF.new.$$
	rm -f -- "$new"
	# A copy that fails half way must not replace agent.conf (the token and the settings).
	sed -e "/^$CHANNEL_MARK\$/{" -e '$!N' -e '/\nCMT_CHANNEL=beta$/d' -e '}' "$CONF" > "$new" || {
		rm -f -- "$new"
		return 1
	}
	chmod 0600 "$new" && mv -f -- "$new" "$CONF"
}

# registered: the node has its node ID. The agent writes identity.json, with its key only,
# before it looks for an install token, so the file alone does not make the phone a node. customize.sh
# asks the same.
registered() { grep -q '"node_id": *"[A-Za-z0-9]' "$DATA/identity.json" 2> /dev/null; }

# import_token_file takes the newest token file of the Download folder (see the top) and
# deletes them all. 0: the token is in agent.conf; 1: there was no token file; 2: there was,
# but it held no install token (deleted all the same).
import_token_file() {
	[ -d "$DOWNLOAD" ] || return 1
	newest=""
	for f in "$DOWNLOAD"/cloudme-test-token*.txt; do
		if [ -f "$f" ] && [ ! -L "$f" ]; then
			# -nt is not POSIX, but Magisk, KernelSU and APatch run module scripts with their
			# BusyBox ash, which has it (test/host-android.sh runs these scripts in BusyBox too).
			# shellcheck disable=SC3013
			if [ -z "$newest" ] || [ "$f" -nt "$newest" ]; then newest=$f; fi
		fi
	done
	tok=""
	# At most 256 bytes, with dd: Android 8's toybox head has no -c, and import-token from a root
	# shell (su -c 'sh ...': mksh and toybox, not Magisk's BusyBox) used to read nothing there.
	if [ -n "$newest" ]; then tok=$(dd if="$newest" bs=256 count=1 2> /dev/null | tr -d ' \t\r\n'); fi
	found=0
	for f in "$DOWNLOAD"/cloudme-test-token*.txt; do
		if [ -e "$f" ] || [ -L "$f" ]; then
			rm -f -- "$f"
			found=1
		fi
	done
	[ "$found" = 1 ] || return 1
	if valid_token "$tok"; then
		write_conf "$tok"
		note "install token taken from the Download folder (the file is deleted)"
		return 0
	fi
	note "the token file in the Download folder held no install token; it was deleted"
	return 2
}

# phase prints the phase of the agent's status (empty when unknown).
phase() {
	"$AGENT" status --platform android --run-dir "$RUN" 2> /dev/null < /dev/null |
		sed -n 's/.*"phase": *"\([a-z_]*\)".*/\1/p' | head -n 1
}

connected() { "$AGENT" status --platform android --run-dir "$RUN" > /dev/null 2>&1 < /dev/null; }

# check_token removes a token the agent has used up or the center has rejected.
check_token() {
	has_token || return 0
	if connected; then
		forget_token
		note "the agent has connected; install token removed"
	elif [ "$(phase)" = token_rejected ]; then
		forget_token
		note "the center rejected the install token (expired or used); create a new one in the member center"
	fi
}

# --- the wake lock ----------------------------------------------------------------------

# charging: a charger is online, or the battery says it is charging or full.
charging() {
	for d in "$SUPPLY"/*; do
		[ -r "$d/type" ] || continue
		case "$(cat "$d/type" 2> /dev/null)" in
		Battery)
			case "$(cat "$d/status" 2> /dev/null)" in
			Charging | Full) return 0 ;;
			esac
			;;
		*) [ "$(cat "$d/online" 2> /dev/null)" = 1 ] && return 0 ;;
		esac
	done
	return 1
}

held() { grep -qw "$LOCK" "$SYS_POWER/wake_lock" 2> /dev/null; }

hold_lock() {
	if ! held; then
		echo "$LOCK" > "$SYS_POWER/wake_lock" 2> /dev/null && note "wake lock taken"
	fi
}

release_lock() {
	if held; then
		echo "$LOCK" > "$SYS_POWER/wake_unlock" 2> /dev/null && note "wake lock released"
	fi
	return 0
}

# awake: 0 when the owner lets the phone sleep through (WAKELOCK=off), else 1: the agent then wakes
# the phone for its heartbeats and tasks by itself, whatever lock is held here.
awake() { if [ "$(conf WAKELOCK charging)" = off ]; then echo 0; else echo 1; fi; }

# uptime sets up to the seconds since the phone started. They go on while the phone sleeps, which
# the seconds a sleep(1) waits do not.
uptime() {
	read -r up _ < /proc/uptime
	up=${up%%.*}
}

apply_wakelock() {
	case "$(conf WAKELOCK charging)" in
	always) hold_lock ;;
	off) release_lock ;;
	*)
		if charging; then hold_lock; else release_lock; fi
		;;
	esac
}

# --- the network --------------------------------------------------------------------------

# net_ok: the agent may run on the phone's current network.
net_ok() {
	[ "$(conf ONLY_CELLULAR 1)" = 0 ] && return 0
	case "$("$AGENT" netinfo 2> /dev/null < /dev/null)" in
	transport=cellular*) return 0 ;;
	esac
	return 1
}

# --- processes ----------------------------------------------------------------------------

# agent_pids prints the process ids of every agent of this module, also of one whose
# supervisor is gone. Its command line starts with the program's path, which after a
# self-upgrade is the upgraded binary in bin/. One grep reads every command line and names
# the few that hold either path; only those are looked at closely. A phone runs hundreds of
# processes, and a tr for each took 22 s on one. (PROC is /proc; the packaging
# test points it at command lines of its own, as a stand-in agent's starts with /bin/sh.)
agent_pids() {
	# shellcheck disable=SC2013 # file names <PROC>/<pid>/cmdline, one word each
	for f in $(grep -l -F -e "$AGENT" -e "$DATA/bin/cloudme-test-agent-" "$PROC"/[0-9]*/cmdline 2> /dev/null); do
		case "$(tr '\0' ' ' 2> /dev/null < "$f")" in
		"$AGENT run "* | "$DATA/bin/cloudme-test-agent-"*" run "*)
			p=${f#"$PROC"/}
			echo "${p%/cmdline}"
			;;
		esac
	done
}

# stop_pids PIDS: SIGTERM, up to STOP_SEC seconds, then SIGKILL.
stop_pids() {
	[ -n "$1" ] || return 0
	# shellcheck disable=SC2086 # process ids only
	kill $1 2> /dev/null
	i=0
	while [ "$i" -lt "$STOP_SEC" ]; do
		alive=""
		for p in $1; do
			if kill -0 "$p" 2> /dev/null; then alive="$alive $p"; fi
		done
		[ -n "$alive" ] || return 0
		sleep 1
		i=$((i + 1))
	done
	# shellcheck disable=SC2086
	kill -9 $alive 2> /dev/null
	return 0
}

stop_agents() {
	stop_pids "$(agent_pids)"
	[ -z "$(agent_pids)" ]
}

# stopped: the module is disabled or removed in the Magisk app, or stop was asked for.
stopped() { [ -e "$MODDIR/disable" ] || [ -e "$MODDIR/remove" ] || [ -f "$RUN/stopping" ]; }

# start_child starts the agent in the background; its pid is in child.
start_child() {
	if ! grep -q '^[[:space:]]*CMT_TZ_OFFSET[[:space:]]*=' "$CONF" 2> /dev/null; then
		# Go finds no time zone on Android: the agent's day starts at the phone's midnight.
		tz=$(date +%z 2> /dev/null)
		case "$tz" in
		[+-][0-9][0-9][0-9][0-9]) CMT_TZ_OFFSET=$tz && export CMT_TZ_OFFSET ;;
		esac
	fi
	child_awake=$(awake)
	CMT_PHONE_AWAKE=$child_awake "$AGENT" run --platform android --config-dir "$DATA" --state-dir "$DATA/state" --run-dir "$RUN" \
		--bin-dir "$DATA/bin" --log-file "$RUN/agent.log" < /dev/null > /dev/null 2>&1 &
	child=$!
	started=$(date +%s)
}

supervise() {
	trap '' HUP
	trap 'stopnow=1' TERM INT
	cd / || exit 1
	stopnow=0
	delay=5
	child=""
	waiting=""
	while [ "$stopnow" = 0 ] && ! stopped; do
		apply_wakelock
		if ! registered && ! has_token && import_token_file && [ -n "$child" ]; then
			# The agent waits for a token (need_token, token_rejected) without reading agent.conf
			# again: it starts over with this one.
			note "restarting the agent with the install token"
			stop_pids "$child"
			wait "$child" 2> /dev/null
			child=""
		fi
		if [ -z "$child" ]; then
			if net_ok; then
				waiting=""
				start_child
			else
				if [ -z "$waiting" ]; then note "not on mobile data: the node waits (ONLY_CELLULAR=1)"; fi
				waiting=1
				sleep "$TICK"
				continue
			fi
		fi
		# Watch the agent: every second for an exit, every TICK seconds the network and token.
		uptime
		until=$((up + TICK))
		while [ "$up" -lt "$until" ] && [ "$stopnow" = 0 ] && kill -0 "$child" 2> /dev/null && ! stopped; do
			sleep 1
			uptime
		done
		if [ "$stopnow" = 1 ] || stopped; then break; fi
		if kill -0 "$child" 2> /dev/null; then
			check_token
			if [ "$(awake)" != "$child_awake" ]; then
				note "WAKELOCK changed: restarting the agent"
				stop_pids "$child"
				wait "$child" 2> /dev/null
				child=""
				continue
			fi
			if ! net_ok; then
				note "left mobile data: stopping the node (ONLY_CELLULAR=1)"
				stop_pids "$child"
				wait "$child" 2> /dev/null
				child=""
			fi
			continue
		fi
		rc=0
		wait "$child" || rc=$?
		child=""
		check_token
		if [ "$rc" -eq 75 ] || [ $(($(date +%s) - started)) -gt 60 ]; then
			delay=5
			sleep 1
		else
			note "the agent exited with code $rc; restarting in ${delay}s"
			sleep "$delay"
			delay=$((delay * 2))
			[ "$delay" -gt 300 ] && delay=300
		fi
	done
	# On the way out: a start in the meantime waits for this (do_start), it does not take
	# this supervisor for one that keeps running.
	: > "$RUN/exiting"
	if [ -n "$child" ]; then stop_pids "$child"; fi
	stop_agents
	release_lock
	# Only this supervisor's pid file.
	if [ "$(cat "$SUP" 2> /dev/null)" = "$$" ]; then rm -f -- "$SUP"; fi
	rm -f -- "$RUN/exiting"
}

# supervisor_alive succeeds when the pid file names a live process of this script.
supervisor_alive() {
	[ -f "$SUP" ] || return 1
	SPID=$(cat "$SUP" 2> /dev/null)
	[ -n "$SPID" ] || return 1
	kill -0 "$SPID" 2> /dev/null || return 1
	# A pid used again after a reboot may be this very command, which is no supervisor.
	[ "$SPID" != "$$" ] || return 1
	case "$(tr '\0' ' ' 2> /dev/null < "/proc/$SPID/cmdline")" in
	*cloudme-test.sh" supervise"*) return 0 ;;
	esac
	return 1
}

do_start() {
	prep_dirs || {
		echo "cloudme-test: cannot prepare $DATA" >&2
		return 1
	}
	[ -f "$MCONF" ] || cp -- "$MODDIR/module.conf" "$MCONF" 2> /dev/null
	# A supervisor on its way out (the module was disabled or removed a moment ago) is waited
	# for, else this start would find it alive and the node would stay off once it is gone.
	# Its way out may take STOP_SEC for its agent and STOP_SEC more for one left over.
	i=0
	while supervisor_alive && [ -f "$RUN/exiting" ] && [ "$i" -lt $((2 * STOP_SEC + 5)) ]; do
		sleep 1
		i=$((i + 1))
	done
	if supervisor_alive; then
		if [ -f "$RUN/exiting" ]; then
			echo "cloudme-test: the supervisor that is stopping does not end; try again" >&2
			return 1
		fi
		echo "cloudme-test: already running"
		return 0
	fi
	rm -f -- "$RUN/stopping" "$RUN/exiting"
	# An agent that lost its supervisor (it was killed) would run twice.
	stop_agents || {
		echo "cloudme-test: an agent that was left running does not stop" >&2
		return 1
	}
	# Here, with no supervisor running, nothing else rewrites agent.conf at the same time.
	leave_beta || {
		echo "cloudme-test: cannot rewrite $CONF" >&2
		return 1
	}
	sh "$0" supervise < /dev/null > /dev/null 2>&1 &
	echo $! > "$SUP"
	note "started"
}

# The supervisor goes first, so that it cannot restart the agent that is stopped next.
do_stop() {
	[ -d "$RUN" ] || return 0
	touch "$RUN/stopping"
	if supervisor_alive; then
		kill "$SPID" 2> /dev/null
		i=0
		while kill -0 "$SPID" 2> /dev/null && [ "$i" -lt $((STOP_SEC + 5)) ]; do
			sleep 1
			i=$((i + 1))
		done
		# One still asleep (a crash delay lasts up to 5 minutes) would wake up after a new start
		# and run next to the new supervisor.
		if supervisor_alive; then kill -9 "$SPID" 2> /dev/null; fi
	fi
	rm -f -- "$SUP"
	stop_agents
	release_lock
	note "stopped"
}

do_status() {
	echo "Cloud.me Test node (module $(sed -n 's/^version=//p' "$MODDIR/module.prop" 2> /dev/null))"
	if supervisor_alive; then echo "supervisor: running"; else echo "supervisor: not running"; fi
	echo "network: $("$AGENT" netinfo 2> /dev/null)"
	echo "settings: WAKELOCK=$(conf WAKELOCK charging) ONLY_CELLULAR=$(conf ONLY_CELLULAR 1)"
	if held; then echo "wake lock: held"; else echo "wake lock: not held"; fi
	if has_token; then echo "install token: stored, not used yet"; fi
	"$AGENT" status --platform android --run-dir "$RUN"
}

# wait_connected waits until the agent has connected or the center rejected the token.
wait_connected() {
	i=0
	while [ "$i" -lt "$WAIT_SEC" ]; do
		if connected; then
			forget_token
			echo "cloudme-test: connected"
			return 0
		fi
		case "$(phase)" in
		token_rejected)
			forget_token
			echo "cloudme-test: the install token was rejected (expired or already used); create a new one in the member center" >&2
			return 1
			;;
		esac
		sleep 1
		i=$((i + 1))
	done
	if ! net_ok; then
		echo "cloudme-test: the phone is not on mobile data; the node connects once it is (ONLY_CELLULAR=1)"
	else
		echo "cloudme-test: not connected yet; the node keeps trying. See $RUN/agent.log" >&2
	fi
	return 0
}

do_bind() {
	valid_token "${1:-}" || {
		echo "cloudme-test: that is not an install token (cmtn_ and 43 more characters)" >&2
		return 2
	}
	prep_dirs || return 1
	write_conf "$1" || return 1
	do_stop
	do_start || return 1
	wait_connected
}

do_purge() {
	do_stop
	release_lock
	if [ -d "$DATA" ] && [ ! -L "$DATA" ]; then rm -rf -- "$DATA"; fi
	return 0
}

rc=0
case "${1:-}" in
start) do_start || rc=$? ;;
stop) do_stop || rc=$? ;;
restart)
	do_stop || rc=$?
	if [ "$rc" -eq 0 ]; then do_start || rc=$?; fi
	;;
status) do_status || rc=$? ;;
bind) do_bind "${2:-}" || rc=$? ;;
import-token)
	prep_dirs || exit 1
	import_token_file
	case $? in
	0)
		do_stop
		if do_start; then wait_connected || rc=$?; else rc=1; fi
		;;
	2)
		echo "cloudme-test: the token file in the Download folder held no valid install token; it was deleted. Download a new one in the member center (Contribute a node > Android)" >&2
		rc=1
		;;
	*)
		echo "cloudme-test: no install token file in the Download folder" >&2
		rc=1
		;;
	esac
	;;
purge) do_purge || rc=$? ;;
supervise) supervise ;;
*)
	echo "usage: cloudme-test.sh start|stop|restart|status|bind TOKEN|import-token|purge" >&2
	rc=2
	;;
esac
exit "$rc"
