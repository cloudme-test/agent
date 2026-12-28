#!/bin/sh
# Cloud.me Test agent installer for OpenWrt and ImmortalWrt. Published as
# https://www.cloud.me/dl/openwrt/install.sh:
#
#   wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token XXX
#
# It adds the signed Cloud.me Test feed for this router's CPU, installs the agent
# with opkg (.ipk, OpenWrt 24.10 and older) or apk (.apk, 25.12 and newer), and waits
# until the agent has reached the center. The one-time install token is written to
# /etc/config/cloudme-test and deleted again once the agent has connected (or the
# center has rejected it); if the agent has not connected when the installer stops
# waiting, the token stays there and the installer says how to remove it. Later
# upgrades are done by the agent itself (signed).
#
# Usage: install.sh [--token T | --token-file FILE] [--mode auto|flash|tmp] [--luci]
#                   [--base-url URL] [--extra-ca FILE] [--set OPTION=VALUE]...
#                   [--print-arch] [--uninstall]
#   --token T            one-time install token from the member center
#   --token-file FILE    the same, from the first line of a file: for a router with other
#                        users, who can see the arguments of a command while it runs
#   --mode M             auto (default): the flash variant when /overlay has 12 MiB free,
#                        else the RAM variant; an installed variant is kept. flash: the
#                        program stays in flash. tmp: the program is downloaded into RAM
#                        at every boot (routers with little flash)
#   --luci               also install the LuCI settings page
#   --base-url URL       center and download origin (default https://www.cloud.me);
#                        for test centers and private deployments only
#   --extra-ca FILE      CA certificate of such a center, for the agent (the package
#                        manager's own downloads use the system certificates)
#   --set OPTION=VALUE   set an option of /etc/config/cloudme-test before the agent
#                        starts (repeatable), e.g. --set traffic_month_mb=30720
#   --print-arch         print the agent architecture of this router and exit
#   --uninstall          remove the agent, its feed and keys, and every file it made
# Exit status: 0 done (also when the agent is installed but has not connected yet),
# 1 failed, 2 bad usage. CMT_INSTALL_WAIT_SEC (default 180) is how many seconds to wait
# for the agent to connect. CMT_INSTALL_STOP_SEC (default 15) is how long a running
# agent gets to exit after it was told to stop, before it is killed.
#
# The script is a set of functions and one last call, in braces, so a download that
# stops early (wget | sh) runs nothing: a cut inside the braces is a syntax error.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 022

DEFAULT_BASE=https://www.cloud.me
BASE=$DEFAULT_BASE
TOKEN=""
TOKEN_FILE=""
MODE=auto
LUCI=0
EXTRA_CA=""
SETS=""
ACTION=install
WAIT_SEC=${CMT_INSTALL_WAIT_SEC:-180}
STOP_WAIT_SEC=${CMT_INSTALL_STOP_SEC:-15}
FLASH_MIN_KB=12288
FEED_NAME=cloudme_test
PKG_FLASH=cloudme-test-agent
PKG_TMP=cloudme-test-agent-tmp
PKG_LUCI=luci-app-cloudme-test
OPKG_CONF=/etc/opkg/customfeeds.conf
OPKG_KEYS=/etc/opkg/keys
OPKG_KEYID=/etc/opkg/cloudme-test.keyid
# Where opkg keeps the package lists: OPKG_LISTS unless /etc/opkg.conf says otherwise
# (an extroot setup often moves them to the flash).
OPKG_CONF_MAIN=/etc/opkg.conf
OPKG_LISTS=/var/opkg-lists
APK_LIST=/etc/apk/repositories.d/customfeeds.list
APK_KEY=/etc/apk/keys/cloudme-test-apk.pem
CONF_DIR=/etc/cloudme-test
RUN_DIR=/tmp/cloudme-test
UCI_FILE=/etc/config/cloudme-test
INIT=/etc/init.d/cloudme-test
STATUS=$RUN_DIR/status.json
AGENT_USER=cloudme-test
# The uid the packages give AGENT_USER; the user's real uid is looked up when it is needed.
AGENT_UID_DEFAULT=377
AGENT_UID=""
PROC_DIR=/proc
# The saved copy of a swap lives in a directory of its own, for root only (see swap_variants).
KEEP_PREFIX=/tmp/cloudme-test-keep
# The extra CA lives in /etc, which only root can write, and not in /etc/cloudme-test,
# which belongs to the agent.
CA_FILE=/etc/cloudme-test-extra-ca.pem
# The init script's copy of the install token for the agent, and of the other settings for a
# ujail that does not pass the environment on.
JAIL_CONF=/var/run/cloudme-test-jail.conf
# What the agent writes below /etc/cloudme-test, all of it (see clear_linked).
AGENT_FILES="identity.json pin pin.back state/traffic.json state/bootstrap.json state/release-chain.json"
# What of the agent's files survives swapping the variant (names below $CONF_DIR).
KEEP_FILES="identity.json state/traffic.json state/bootstrap.json"
# The options of /etc/config/cloudme-test the init script and the RAM variant read.
UCI_OPTIONS="enabled token center fallback_url dl_base extra_ca channel max_concurrency traffic_day_mb traffic_month_mb active_hours mem_limit_mb clock_wait_sec upgrade_health_sec log_level allowed_kinds"
NL='
'
tmp=""
KEEP=""
KEEP_NEEDED=0
# When $CONF_DIR is a link: what it says, and the directory it leads to (see look_at_link).
LINK=""
LINK_DIR=""
DL=""
PM=""
LOG_MARK=""
rd=""

die() { echo "cloudme-test: $*" >&2; exit 1; }
bad_usage() {
	echo "cloudme-test: $*" >&2
	echo "usage: install.sh [--token T | --token-file FILE] [--mode auto|flash|tmp] [--luci] [--base-url URL] [--extra-ca FILE] [--set OPTION=VALUE]... [--print-arch] [--uninstall]" >&2
	exit 2
}
usage() {
	cat <<'EOF'
usage: install.sh [--token T | --token-file FILE] [--mode auto|flash|tmp] [--luci]
                  [--base-url URL] [--extra-ca FILE] [--set OPTION=VALUE]...
                  [--print-arch] [--uninstall]
  --token T            one-time install token from the member center
  --token-file FILE    the token from a file (other users can see the arguments of a command)
  --mode M             auto (default), flash (program in flash) or tmp (program in RAM)
  --luci               also install the LuCI settings page
  --base-url URL       center and download origin (default https://www.cloud.me)
  --extra-ca FILE      CA certificate of a private center, for the agent
  --set OPTION=VALUE   set an option of /etc/config/cloudme-test (repeatable)
  --print-arch         print the agent architecture of this router and exit
  --uninstall          remove the agent, its feed and keys, and every file it made
EOF
}
cleanup() {
	if [ -n "$KEEP" ]; then
		# The saved copy is deleted when it is not needed (nothing was removed yet, or the
		# files are back) and kept when it may be the only one left.
		if [ "$KEEP_NEEDED" = 1 ]; then keep_notice; else rm -rf -- "$KEEP"; fi
	fi
	if [ -n "$tmp" ]; then rm -rf -- "$tmp"; fi
	# the reader's directory of read_detached, when a signal came while it ran
	if [ -n "$rd" ]; then
		rm -f -- "$rd/out" "$rd/dd.pid"
		rmdir -- "$rd" 2>/dev/null || true
	fi
	return 0
}

# set_traps: a signal ends the installer cleanly (cleanup runs). ignore_signals: it does not,
# for the stretch where an interrupted installer would leave the router without its agent.
set_traps() {
	trap 'exit 129' HUP
	trap 'exit 130' INT
	trap 'exit 143' TERM
}
ignore_signals() {
	trap '' HUP INT TERM
}

need_value() { [ $# -ge 2 ] || bad_usage "$1 needs a value"; }

# check_token TOKEN: one word without quotes (it is written between quotes).
check_token() {
	case "$1" in
	*[[:space:]]* | *[[:cntrl:]]* | *\"* | *\'*) bad_usage "the token has characters that are not allowed" ;;
	esac
}

# check_set OPTION=VALUE: only the options the agent's init script reads, and a value
# that is one line. Nothing else is ever handed to uci.
check_set() {
	case "$1" in *=*) ;; *) bad_usage "--set needs OPTION=VALUE, not $1" ;; esac
	set_name=${1%%=*}
	set_value=${1#*=}
	case "$set_name" in "" | *[!a-z_]*) bad_usage "--set: $set_name is not an option name" ;; esac
	case " $UCI_OPTIONS " in *" $set_name "*) ;; *) bad_usage "--set: unknown option $set_name (known: $UCI_OPTIONS)" ;; esac
	case "$set_value" in
	*"$NL"* | *[[:cntrl:]]*) bad_usage "--set $set_name: the value must be one line without control characters" ;;
	esac
	case "$set_name" in
	allowed_kinds) case "$set_value" in *[!a-z_,[:space:]]*) bad_usage "--set allowed_kinds: kinds separated by commas, e.g. ping,dns,http" ;; esac ;;
	token) check_token "$set_value" ;;
	esac
}

# read_token_file FILE: the token from the first line of a file. The arguments of a command can be
# read by every user of the router in the process list, a file of mode 0600 can not.
read_token_file() {
	{ [ -f "$1" ] && [ -r "$1" ]; } || bad_usage "--token-file: no such file: $1"
	case "$(ls -ldL -- "$1" 2>/dev/null)" in
	???????r*) echo "cloudme-test: warning: every user of this router can read $1; delete it when the installation is done" >&2 ;;
	esac
	TOKEN=$(sed -n '1{s/^[[:space:]]*//;s/[[:space:]]*$//;p;}' < "$1")
	[ -n "$TOKEN" ] || bad_usage "--token-file: no token in the first line of $1"
}

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--token) need_value "$@"; TOKEN=$2; shift 2 ;;
		--token-file) need_value "$@"; TOKEN_FILE=$2; shift 2 ;;
		--mode) need_value "$@"; MODE=$2; shift 2 ;;
		--luci) LUCI=1; shift ;;
		--base-url) need_value "$@"; BASE=$2; shift 2 ;;
		--extra-ca) need_value "$@"; EXTRA_CA=$2; shift 2 ;;
		--set) need_value "$@"; check_set "$2"; SETS="$SETS$2$NL"; shift 2 ;;
		--print-arch) ACTION=arch; shift ;;
		--uninstall) ACTION=uninstall; shift ;;
		-h | --help) usage; exit 0 ;;
		*) bad_usage "unknown option $1" ;;
		esac
	done
	case "$MODE" in auto | flash | tmp) ;; *) bad_usage "--mode must be auto, flash or tmp" ;; esac
	while [ "${BASE%/}" != "$BASE" ]; do BASE=${BASE%/}; done
	case "$BASE" in https://?*) ;; *) bad_usage "--base-url must be an https:// URL" ;; esac
	case "$BASE" in
	*[[:space:]]* | *[[:cntrl:]]* | *\"* | *\'* | *\\* | *\$* | *\`* | *\?* | *\#*)
		bad_usage "--base-url has characters that are not allowed" ;;
	esac
	case "$WAIT_SEC" in "" | *[!0-9]*) WAIT_SEC=180 ;; esac
	case "$STOP_WAIT_SEC" in "" | *[!0-9]*) STOP_WAIT_SEC=15 ;; esac
	if [ -n "$TOKEN_FILE" ]; then
		[ -z "$TOKEN" ] || bad_usage "--token and --token-file: use one of them"
		read_token_file "$TOKEN_FILE"
	fi
	check_token "$TOKEN"
	if [ -n "$EXTRA_CA" ]; then
		{ [ -f "$EXTRA_CA" ] && [ -r "$EXTRA_CA" ]; } || bad_usage "--extra-ca: no such file: $EXTRA_CA"
		grep -q 'BEGIN CERTIFICATE' "$EXTRA_CA" || bad_usage "--extra-ca: no PEM certificate in $EXTRA_CA"
	fi
	DL=$BASE/dl
}

# distrib_arch prints the OpenWrt package architecture of this router. For --print-arch
# only, CMT_TEST_DISTRIB_ARCH stands in for /etc/openwrt_release (the architecture table
# is tested with it); an installation always goes by the file.
distrib_arch() {
	if [ "$ACTION" = arch ] && [ -n "${CMT_TEST_DISTRIB_ARCH:-}" ]; then
		echo "$CMT_TEST_DISTRIB_ARCH"
		return
	fi
	[ -f /etc/openwrt_release ] || die "this is not OpenWrt (no /etc/openwrt_release)"
	# shellcheck source=/dev/null
	. /etc/openwrt_release
	# shellcheck disable=SC2154 # DISTRIB_ARCH comes from /etc/openwrt_release
	echo "${DISTRIB_ARCH:-}"
}

agent_arch() {
	case "$1" in
	x86_64) echo amd64 ;;
	i386_pentium4) echo 386 ;;
	aarch64_*) echo arm64 ;;
	arm_arm1176* | arm_arm11*) echo armv6 ;;
	arm_cortex-a*) echo armv7 ;;
	mips64el_*) echo mips64le ;;
	mips64_*) echo mips64 ;;
	mipsel_*) echo mipsle_softfloat ;;
	mips_*) echo mips_softfloat ;;
	riscv64_*) echo riscv64 ;;
	*) return 1 ;;
	esac
}

# unsupported_why DISTRIB_ARCH: why an architecture is not supported, where that is not obvious.
unsupported_why() {
	case "$1" in
	i386_* | i486_* | i686_*) echo " (the 32-bit x86 build needs SSE2: only i386_pentium4 routers are supported)" ;;
	esac
}

print_arch() {
	da=$(distrib_arch)
	agent_arch "$da" || { echo "cloudme-test: unsupported router architecture $da$(unsupported_why "$da")" >&2; exit 1; }
}

detect_pm() {
	if command -v apk >/dev/null 2>&1 && [ -d /etc/apk ]; then PM=apk; else PM=opkg; fi
}

installed() {
	if [ "$PM" = apk ]; then
		apk info -e "$1" >/dev/null 2>&1
	else
		opkg list-installed "$1" 2>/dev/null | grep -q "^$1 "
	fi
}
pm_install() {
	if [ "$PM" = apk ]; then apk add "$1"; else opkg install "$1"; fi
}
pm_remove() {
	installed "$1" || return 0
	if [ "$PM" = apk ]; then apk del "$1"; else opkg remove "$1"; fi
}

# lookup_agent_uid sets AGENT_UID to the uid of the agent's user. When the user is not in
# /etc/passwd (any more), a process may still run under the uid the packages gave it: that
# one is used. Never 0, which would be root's own processes.
lookup_agent_uid() {
	AGENT_UID=$(id -u "$AGENT_USER" 2>/dev/null) || AGENT_UID=""
	case "$AGENT_UID" in "" | 0 | *[!0-9]*) AGENT_UID=$AGENT_UID_DEFAULT ;; esac
}

# agent_pids prints the process id of every process that runs as the agent's user, once each
# (real, effective, saved or file-system uid). Every thread is looked at on its own, so a
# thread-group leader that has exited does not hide the threads that still run; a process
# that has exited but is not yet collected cannot act and is not counted.
agent_pids() {
	cat "$PROC_DIR"/[0-9]*/task/[0-9]*/status 2>/dev/null | awk -v uid="$AGENT_UID" '
		$1 == "Name:" { state = ""; tgid = "" }
		$1 == "State:" { state = $2 }
		$1 == "Tgid:" { tgid = $2 }
		$1 == "Uid:" && state != "Z" && state != "X" && tgid != "" && !(tgid in seen) {
			if ($2 == uid || $3 == uid || $4 == uid || $5 == uid) { seen[tgid] = 1; print tgid }
		}
	'
}

# ujail_waits: the ujail of this router, started now, would not start its program but wait. The one
# of OpenWrt 21.02 does while the router has been up for 24.9 to 49.7 days, and in the same half of
# every further 49.7 days: libubox computes with the uptime in signed 32-bit milliseconds. It was
# repaired there in 2021-11, when ujail also learned to pass the environment on (22.03 has both). A
# restart of the router ends it; without one the program starts when that time is over.
ujail_waits() {
	[ -x /sbin/ujail ] && ! grep -q 'import environment variable' /sbin/ujail 2>/dev/null &&
		awk '{ exit !($1 * 1000 % 4294967296 >= 2147483648) }' /proc/uptime 2>/dev/null
}

# wait_no_agent SECONDS succeeds as soon as the agent's user has no process left, and fails
# when it still has one after that many seconds.
wait_no_agent() {
	left=$1
	while [ -n "$(agent_pids)" ]; do
		[ "$left" -gt 0 ] || return 1
		sleep 1
		left=$((left - 1))
	done
	return 0
}

# kill_agent sends SIGKILL to every process of the agent's user, in up to three rounds (a
# process that was started in the meantime is caught by the next one), and succeeds as soon
# as none is left.
kill_agent() {
	round=0
	while [ "$round" -lt 3 ]; do
		round=$((round + 1))
		# shellcheck disable=SC2046 # agent_pids prints process ids only
		kill -9 $(agent_pids) 2>/dev/null || true
		if wait_no_agent 2; then return 0; fi
	done
	return 1
}

# stop_agent stops the service and returns only when no process of the agent's user is left
# (the uid is looked up, the processes are read from /proc), or fails, after saying why,
# when that cannot be made sure of. The service's stop only sends SIGTERM and returns at
# once: the agent goes on for a while (it drains its tasks, saves its traffic counters,
# writes a last status), and an agent that has been taken over could use that time to put
# links in the place of entries of /etc/cloudme-test and /tmp/cloudme-test while root
# reads, copies or deletes them. So: wait for the agent to leave (STOP_WAIT_SEC seconds),
# kill what stays, and look again. The service is told to stop once more before the kill, so
# that procd, which respawns a process that dies, has no instance left to respawn.
stop_agent() {
	if [ -x "$INIT" ]; then "$INIT" stop >/dev/null 2>&1 || true; fi
	# Without a process table there is no telling that no process is left.
	if [ ! -d "$PROC_DIR/self" ]; then
		echo "cloudme-test: cannot read the process table ($PROC_DIR)" >&2
		return 1
	fi
	lookup_agent_uid
	if [ -n "$(agent_pids)" ]; then echo "cloudme-test: waiting for the agent to stop"; fi
	if wait_no_agent "$STOP_WAIT_SEC"; then return 0; fi
	echo "cloudme-test: the agent is still running after $STOP_WAIT_SEC s; killing it" >&2
	if [ -x "$INIT" ]; then "$INIT" stop >/dev/null 2>&1 || true; fi
	if kill_agent; then return 0; fi
	echo "cloudme-test: processes of user $AGENT_USER (uid $AGENT_UID) are still there after SIGKILL" >&2
	return 1
}

# ours_dir DIR [root]: DIR is a directory (not a link) of root's or of the agent's user (with
# "root": of root's only) that neither its group nor others can write. One lstat (ls -ldn),
# nothing followed.
ours_dir() {
	only=${2:-}
	l=$(ls -ldn -- "$1" 2>/dev/null) || return 1
	set -f
	# shellcheck disable=SC2086 # the words of one line of ls: mode, links, uid, ...
	set -- $l
	set +f
	case "${1:-}" in d????-??-*) ;; *) return 1 ;; esac
	[ "${3:-}" = 0 ] || { [ "$only" != root ] && [ "${3:-x}" = "$AGENT_UID" ]; }
}

# link_target LINK prints the directory that a link of the router's owner (to a disk) leads to.
# It fails when there is none, and when somebody else could put another one in its place: every
# directory above it must be root's and writable by nobody else (the init script's conf_ok, without
# which the agent does not start).
link_target() {
	t=$(readlink -f -- "$1") || return 1
	case "$t" in /?*) ;; *) return 1 ;; esac
	[ -d "$t" ] || return 1
	p=${t%/*}
	while :; do
		[ -n "$p" ] || p=/
		ours_dir "$p" root || return 1
		[ "$p" = / ] && break
		p=${p%/*}
	done
	printf '%s\n' "$t"
}

# look_at_link: the owner of the router may have made $CONF_DIR a link to a disk. LINK is what the
# link says then, and LINK_DIR the directory it leads to; it fails when that directory is not there
# (a disk that is not mounted) or could be changed by others. Called before the packages are
# removed: their post-remove script deletes the link.
look_at_link() {
	LINK=""
	LINK_DIR=""
	[ -L "$CONF_DIR" ] || return 0
	LINK=$(readlink -- "$CONF_DIR") || return 1
	LINK_DIR=$(link_target "$CONF_DIR") || { LINK_DIR=""; return 1; }
}

# clear_linked DIR: DIR, which /etc/cloudme-test led to, is a directory of the router's owner, who
# may keep other files there: only the agent's go, by their names (AGENT_FILES, and what is left
# of one that was being written: .NAME.tmp*), and state/ when nothing else is in it. DIR itself stays and
# is given back to root. No process of the agent is left, so nothing changes DIR meanwhile.
clear_linked() {
	if ! ours_dir "$1"; then
		echo "cloudme-test: warning: $1, where /etc/cloudme-test led, is not a directory of root or cloudme-test that only they can write; it was left alone" >&2
		return 0
	fi
	for f in $AGENT_FILES; do
		d=$1
		case "$f" in state/*)
			d=$1/state
			ours_dir "$d" || continue
			;;
		esac
		rm -f -- "$d/${f##*/}" "$d/.${f##*/}.tmp"* 2>/dev/null || true
	done
	if ours_dir "$1/state"; then rmdir -- "$1/state" 2>/dev/null || true; fi
	chown -h root:root "$1" 2>/dev/null || true
	return 0
}

# remove_tree PATH [root]: a link, or anything else that is not a directory, is unlinked (rm -f does
# not follow it); a directory is removed with what is in it only when ours_dir says so (the
# agent has been stopped: nothing changes it while rm walks it); any other directory (one that
# somebody else made in /tmp, or made writable for others) is left alone, and that is said.
remove_tree() {
	if [ -L "$1" ] || { [ -e "$1" ] && [ ! -d "$1" ]; }; then
		rm -f -- "$1"
	elif [ -d "$1" ]; then
		if ours_dir "$1" "${2:-}"; then
			rm -rf -- "$1"
		else
			echo "cloudme-test: warning: $1 is not a directory of root or $AGENT_USER that only they can write; it was left alone" >&2
		fi
	fi
	return 0
}

# drop_feed_key [KEEP]: delete the feed key an earlier run of the installer wrote down in
# $OPKG_KEYID, unless it is KEEP. opkg accepts every key of its directory for every feed, so a key
# that this feed no longer uses must not stay there.
drop_feed_key() {
	[ -f "$OPKG_KEYID" ] || return 0
	old_id=$(cat "$OPKG_KEYID")
	# The fingerprint becomes a file name: 8 bytes in hex, nothing else.
	case "$old_id" in *[!0-9a-f]*) return 0 ;; esac
	if [ "${#old_id}" = 16 ] && [ "$old_id" != "${1:-}" ]; then rm -f -- "$OPKG_KEYS/$old_id"; fi
	return 0
}

uninstall() {
	stop_agent || die "cannot make sure that the agent has stopped, so nothing was removed; restart the router and run this again"
	if [ -x "$INIT" ]; then "$INIT" disable >/dev/null 2>&1 || true; fi
	look_at_link || echo "cloudme-test: warning: $CONF_DIR is a link to $LINK, which is not there now or could be changed by others; what the agent left there is not removed" >&2
	for p in "$PKG_LUCI" "$PKG_FLASH" "$PKG_TMP"; do pm_remove "$p" || true; done
	if [ -f "$OPKG_CONF" ]; then sed -i "/^src\/gz $FEED_NAME /d" "$OPKG_CONF"; fi
	if [ -f "$APK_LIST" ]; then sed -i '/\/dl\/openwrt\/apk\//d' "$APK_LIST"; fi
	rm -f -- "$APK_KEY"
	drop_feed_key
	rm -f -- "$OPKG_KEYID"
	lists=$(opkg_lists_dir)
	rm -f -- "$lists/$FEED_NAME" "$lists/$FEED_NAME.sig"
	if [ -n "$LINK_DIR" ]; then
		# also when the installed package was an older one, which only deletes the link
		clear_linked "$LINK_DIR"
		echo "cloudme-test: the agent's files were removed from $LINK_DIR, where $CONF_DIR led; the directory itself is yours and stays"
	fi
	remove_tree "$CONF_DIR"
	remove_tree "$RUN_DIR"
	rm -f -- "$UCI_FILE" "$CA_FILE" "$CA_FILE.new" "$JAIL_CONF" "$JAIL_CONF.new"
	# The saved copies of swaps that did not end well: root's own (mktemp), never another
	# user's directory of the same name.
	for d in "$KEEP_PREFIX".*; do
		if [ -L "$d" ]; then continue; fi
		if [ -d "$d" ]; then remove_tree "$d" root; fi
	done
	echo "cloudme-test: removed"
}

fetch_to() { # URL FILE
	uclient-fetch -q -T 60 -O "$2" "$1"
}

# feed_line FILE DELETE-SCRIPT LINE: FILE ends up with LINE and no line the sed script deletes.
feed_line() {
	touch "$1"
	sed -i "$2" "$1"
	if [ -s "$1" ] && [ -n "$(tail -c 1 "$1")" ]; then echo >> "$1"; fi
	echo "$3" >> "$1"
}

# opkg_lists_dir prints where opkg keeps its package lists (lists_dir of /etc/opkg.conf).
opkg_lists_dir() {
	d=""
	if [ -f "$OPKG_CONF_MAIN" ]; then
		d=$(awk '$1 == "lists_dir" && NF >= 2 { d = $NF } END { print d }' "$OPKG_CONF_MAIN" 2>/dev/null) || d=""
	fi
	case "$d" in /?*) echo "$d" ;; *) echo "$OPKG_LISTS" ;; esac
}

# A router often lists feeds of others that are down at the moment (a mirror, a
# third-party feed): the package manager's update then fails although it has loaded
# this installer's feed. So the update counts as done when the Cloud.me Test feed was
# loaded, and the failures of other feeds are shown as a warning; it fails when this
# feed was not loaded.
feed_warning() { # PM: the update failed for other feeds only
	echo "cloudme-test: warning: $1 update reported errors (see the output above), but the Cloud.me Test feed was loaded; going on" >&2
}

# opkg_update: opkg writes the list of a feed only when the list was downloaded and its
# signature checked (it deletes it when the check fails, without counting that as an
# error), so the list of this feed, removed before, must be there afterwards.
opkg_update() {
	lists=$(opkg_lists_dir)
	rm -f -- "$lists/$FEED_NAME" "$lists/$FEED_NAME.sig"
	rc=0
	out=$(opkg update 2>&1) || rc=$?
	if [ ! -s "$lists/$FEED_NAME" ]; then
		echo "$out" >&2
		die "opkg update failed for the Cloud.me Test feed $DL/openwrt/ipk/$ARCH (see the output above)"
	fi
	if [ "$rc" != 0 ]; then
		echo "$out" >&2
		feed_warning opkg
	fi
	return 0
}

# apk_update: apk names the index of each feed it could not load in a warning. This
# feed was loaded when no warning or error names it and the agent package is offered
# from it (apk policy lists the feeds a package comes from).
apk_update() {
	rc=0
	out=$(apk update 2>&1) || rc=$?
	[ "$rc" != 0 ] || return 0
	echo "$out" >&2
	feed="$DL/openwrt/apk/$ARCH/"
	if printf '%s\n' "$out" | grep -E 'WARNING|ERROR' | grep -qF "$feed"; then
		die "apk update failed for the Cloud.me Test feed ${feed}packages.adb (see the output above)"
	fi
	if ! apk policy "$PKG_FLASH" 2>/dev/null | grep -qF "$DL/openwrt/apk/$ARCH"; then
		die "apk update failed, and the Cloud.me Test feed ${feed}packages.adb was not loaded (see the output above)"
	fi
	feed_warning apk
	return 0
}

add_feed() {
	echo "cloudme-test: adding the $ARCH feed ($PM)"
	if [ "$PM" = apk ]; then
		mkdir -p "${APK_KEY%/*}" "${APK_LIST%/*}"
		fetch_to "$DL/keys/cloudme-test-apk.pem" "$tmp/apk.pem" || die "cannot download the feed key $DL/keys/cloudme-test-apk.pem"
		grep -q 'BEGIN PUBLIC KEY' "$tmp/apk.pem" || die "the feed key is not a public key"
		cp -- "$tmp/apk.pem" "$APK_KEY.new" && mv -f -- "$APK_KEY.new" "$APK_KEY"
		feed_line "$APK_LIST" '/\/dl\/openwrt\/apk\//d' "$DL/openwrt/apk/$ARCH/packages.adb"
		apk_update
	else
		fetch_to "$DL/keys/cloudme-test-opkg.pub" "$tmp/opkg.pub" || die "cannot download the feed key $DL/keys/cloudme-test-opkg.pub"
		id=$(usign -F -p "$tmp/opkg.pub") || die "invalid feed key"
		# The fingerprint becomes a file name: 8 bytes in hex, nothing else.
		case "$id" in *[!0-9a-f]*) die "invalid feed key fingerprint" ;; esac
		[ "${#id}" = 16 ] || die "invalid feed key fingerprint"
		mkdir -p "$OPKG_KEYS"
		cp -- "$tmp/opkg.pub" "$OPKG_KEYS/$id"
		drop_feed_key "$id"
		echo "$id" > "$OPKG_KEYID"
		feed_line "$OPKG_CONF" "/^src\\/gz $FEED_NAME /d" "src/gz $FEED_NAME $DL/openwrt/ipk/$ARCH"
		opkg_update
	fi
}

# choose_mode sets MODE to flash or tmp. Auto keeps the variant that is installed (the
# program itself has used flash space, so a second run would see less than the first),
# and otherwise decides by the free space of the flash.
choose_mode() {
	[ "$MODE" = auto ] || return 0
	if installed "$PKG_FLASH"; then
		MODE=flash
		echo "cloudme-test: keeping the installed flash variant"
		return 0
	fi
	if installed "$PKG_TMP"; then
		MODE=tmp
		echo "cloudme-test: keeping the installed RAM variant"
		return 0
	fi
	free=$(df -k /overlay 2>/dev/null | awk 'NR > 1 { print $(NF - 2); exit }') || free=""
	case "$free" in "" | *[!0-9]*) free=$(df -k / 2>/dev/null | awk 'NR > 1 { print $(NF - 2); exit }') || free="" ;; esac
	case "$free" in "" | *[!0-9]*) die "cannot tell how much flash space is free; use --mode flash or --mode tmp" ;; esac
	if [ "$free" -ge "$FLASH_MIN_KB" ]; then MODE=flash; else MODE=tmp; fi
	echo "cloudme-test: $free KiB free on flash, using the $MODE variant"
}

# regular_file FILE: a plain file with one name. Not a link, not a FIFO, a device or a
# directory, and not a second name for some other file: the agent can make a hard link
# to any file of root's, and a copy of that would hand the agent its content.
regular_file() {
	[ -f "$1" ] && [ ! -L "$1" ] || return 1
	# shellcheck disable=SC2012 # one known path; busybox find may lack -links
	links=$(ls -ln "$1" 2>/dev/null | awk '{ print $2; exit }') || return 1
	[ "$links" = 1 ]
}

# The node identity and the traffic counters live in /etc/cloudme-test, which removing a
# package variant deletes (and the other one does not bring back). Only the files the
# agent writes there are kept, and only if they are plain files; everything else the agent
# could have put there (links, FIFOs, directories, unknown names) is dropped. The callers
# have run stop_agent, which returns only when no process of the agent's user is left, so
# nothing changes between the check and the copy. The copies are for root only (0600). It
# fails when a file could not be copied.
save_agent_files() { # DEST
	[ -d "$CONF_DIR" ] || return 0
	mkdir -p "$1/state" || return 1
	for f in $KEEP_FILES; do
		case "$f" in
		state/*) { [ -d "$CONF_DIR/state" ] && [ ! -L "$CONF_DIR/state" ]; } || continue ;;
		esac
		if regular_file "$CONF_DIR/$f"; then
			(umask 077 && cp -- "$CONF_DIR/$f" "$1/$f") || return 1 # allowed: reads a checked file; the agent is stopped
		fi
	done
	return 0
}

# save_all DEST: the agent's files, the owner's settings and the extra CA they name, which removing
# a package deletes too.
save_all() {
	save_agent_files "$1" || return 1
	if [ -f "$UCI_FILE" ] && [ ! -L "$UCI_FILE" ]; then
		(umask 077 && cp -- "$UCI_FILE" "$1/uci") || return 1
	fi
	if [ -f "$CA_FILE" ] && [ ! -L "$CA_FILE" ]; then
		cp -- "$CA_FILE" "$1/extra-ca.pem" || return 1
	fi
	return 0
}

# restore_link makes $CONF_DIR the owner's link again (LINK), when it was one before the swap:
# removing the package deleted the link, and the post-install script of the next one made a
# directory in its place, on the flash, in which nothing is yet (the agent has not been
# started). The directory on the disk is prepared as that script prepares the one it makes. It
# fails when something is in the way.
restore_link() {
	[ -n "$LINK" ] || return 0
	if [ ! -L "$CONF_DIR" ]; then
		rmdir -- "$CONF_DIR/state" 2>/dev/null || true
		rmdir -- "$CONF_DIR" 2>/dev/null || true
		if [ -e "$CONF_DIR" ] || ! ln -s -- "$LINK" "$CONF_DIR"; then
			echo "cloudme-test: warning: could not make $CONF_DIR a link to $LINK again" >&2
			return 1
		fi
	fi
	if [ ! -d "$LINK_DIR/state" ]; then (umask 077 && mkdir -- "$LINK_DIR/state") || return 1; fi
	{ chown -h "$AGENT_USER:$AGENT_USER" "$LINK_DIR/state" && chown -h "$AGENT_USER:$AGENT_USER" "$LINK_DIR" && chmod 0700 "$LINK_DIR"; } || return 1
}

# restore_agent_files SRC puts them back into the fresh /etc/cloudme-test of the package
# that was just installed (its post-install script made the directories). Each file is
# made new with mode 0600 (umask, so no chmod is needed) and handed to the agent with
# chown -h; nothing is followed and nothing is chowned recursively. It fails when a
# saved file could not be put back.
restore_agent_files() {
	restored=0
	for f in $KEEP_FILES; do
		[ -f "$1/$f" ] || continue
		usable=1
		[ -d "$CONF_DIR" ] || usable=0
		case "$f" in
		state/*) { [ -d "$CONF_DIR/state" ] && [ ! -L "$CONF_DIR/state" ]; } || usable=0 ;;
		esac
		if [ "$usable" = 0 ]; then
			echo "cloudme-test: warning: no directory for $CONF_DIR/$f" >&2
			restored=1
			continue
		fi
		rm -f -- "$CONF_DIR/$f" # allowed: the agent is stopped (stop_agent: no process of its user left)
		if ! (umask 077 && cp -- "$1/$f" "$CONF_DIR/$f"); then # allowed: the agent is stopped
			echo "cloudme-test: warning: could not restore $CONF_DIR/$f" >&2
			restored=1
		elif ! chown -h "$AGENT_USER:$AGENT_USER" "$CONF_DIR/$f"; then # allowed: the agent is stopped
			echo "cloudme-test: warning: could not hand $CONF_DIR/$f to the agent" >&2
			restored=1
		fi
	done
	return "$restored"
}

# put_ca FILE makes FILE the extra CA of the agent: root's, readable for everybody, renamed into place.
put_ca() {
	if cp -- "$1" "$CA_FILE.new" && chmod 0644 "$CA_FILE.new" && mv -f -- "$CA_FILE.new" "$CA_FILE"; then return 0; fi
	rm -f -- "$CA_FILE.new"
	return 1
}

# restore_saved puts the whole saved copy back (agent files and settings), behind the owner's
# link when there was one; it fails when some part could not be put back.
restore_saved() {
	restored_all=0
	restore_link || restored_all=1
	restore_agent_files "$KEEP" || restored_all=1
	if [ -f "$KEEP/uci" ]; then
		if ! cp -- "$KEEP/uci" "$UCI_FILE"; then
			echo "cloudme-test: warning: could not restore $UCI_FILE" >&2
			restored_all=1
		fi
	fi
	if [ -f "$KEEP/extra-ca.pem" ] && ! put_ca "$KEEP/extra-ca.pem"; then
		echo "cloudme-test: warning: could not restore $CA_FILE" >&2
		restored_all=1
	fi
	return "$restored_all"
}

# drop_keep deletes the saved copy; only after everything in it is back.
drop_keep() {
	rm -rf -- "$KEEP"
	KEEP=""
	KEEP_NEEDED=0
}

# keep_notice tells where the saved copy is and how to put it back by hand. Root runs
# these commands in the agent's directory: the agent is stopped first (and no process of
# it may be left, or it could still put a link in the place of a file), and each file is
# removed before the copy and handed over with chown -h, so that nothing is followed.
keep_notice() {
	echo "cloudme-test: the node identity and settings of this router are saved in $KEEP (readable by root only); that copy was not deleted." >&2
	echo "cloudme-test: once the agent is installed, stop it and make sure that no process of it is left (the second command must print nothing; if it does, wait a little and run both again):" >&2
	echo "cloudme-test:   $INIT stop" >&2
	echo "cloudme-test:   ps w | grep '[c]loudme-test-agent'" >&2
	echo "cloudme-test: then put the files back (each one is removed first, so that nothing the agent left in its place is followed) and start the agent:" >&2
	if [ -n "$LINK" ] && [ ! -L "$CONF_DIR" ]; then
		echo "cloudme-test:   rm -rf $CONF_DIR && ln -s '$(printf '%s' "$LINK" | sed "s/'/'\\\\''/g")' $CONF_DIR && mkdir -p $CONF_DIR/state && chown -h $AGENT_USER:$AGENT_USER $CONF_DIR/state" >&2 # allowed: printed, not run
	fi
	for f in $KEEP_FILES; do
		if [ -f "$KEEP/$f" ]; then
			guard=""
			case "$f" in state/*) guard="[ -d $CONF_DIR/state ] && [ ! -L $CONF_DIR/state ] && " ;; esac
			echo "cloudme-test:   ${guard}rm -f $CONF_DIR/$f && cp $KEEP/$f $CONF_DIR/$f && chown -h $AGENT_USER:$AGENT_USER $CONF_DIR/$f" >&2 # allowed: printed, not run
		fi
	done
	if [ -f "$KEEP/uci" ]; then echo "cloudme-test:   cp $KEEP/uci $UCI_FILE" >&2; fi
	if [ -f "$KEEP/extra-ca.pem" ]; then echo "cloudme-test:   cp $KEEP/extra-ca.pem $CA_FILE" >&2; fi
	echo "cloudme-test:   $INIT start" >&2
	echo "cloudme-test: the copy is in RAM and is gone after a reboot; --uninstall deletes it." >&2
	return 0
}

# start_again starts the service after a swap was given up: the swap had stopped it.
start_again() {
	if [ -x "$INIT" ]; then
		"$INIT" enable >/dev/null 2>&1 || true
		"$INIT" start || echo "cloudme-test: could not start the agent again; see: logread -e cloudme-test" >&2
	fi
	return 0
}

# put_back PKG: after a failed swap, leave the router as it was: PKG installed again with
# its identity, state and settings, and running (its post-install script found no identity
# yet and did not start it). If PKG can not be installed, the saved copy stays and the
# agent stays stopped.
put_back() {
	if ! installed "$1" && ! pm_install "$1"; then
		echo "cloudme-test: could not put $1 back" >&2
		return 0
	fi
	if restore_saved; then drop_keep; fi
	start_again
	return 0
}

# swap_variants NEW OLD: replace the installed variant OLD by NEW and keep the node identity
# and the owner's settings. Removing a package deletes /etc/cloudme-test and the settings, so
# from the removal of OLD until they are back, the copy made here is the only one. It lives in
# a directory of its own, for root only, which is deleted only once everything is back; when
# something fails, cleanup keeps it and says where it is. HUP, INT and TERM are ignored from
# the copy until then (a dropped SSH session or Ctrl-C must not end the installer between the
# removal and the restore). When NEW can not be installed, OLD is put back and started again.
swap_variants() {
	echo "cloudme-test: replacing $2 by $1"
	look_at_link || die "$CONF_DIR is a link to $LINK, which is not there (a disk that is not mounted?) or lies below a directory that others can write; put that right first. Nothing was changed"
	KEEP=$(mktemp -d "$KEEP_PREFIX.XXXXXX") || die "cannot make a directory for the saved copy; nothing was changed"
	stop_agent || die "cannot make sure that the agent has stopped, so nothing was changed; restart the router and run this installer again"
	ignore_signals
	if ! save_all "$KEEP"; then
		echo "cloudme-test: cannot save the node identity and settings; nothing was changed" >&2
		start_again
		die "saving the node identity failed"
	fi
	KEEP_NEEDED=1
	if ! pm_remove "$2"; then
		echo "cloudme-test: removing $2 failed; starting it again" >&2
		put_back "$2"
		die "removing $2 failed"
	fi
	# What the agent has behind the owner's link goes as what it has in a directory of its own
	# does; the post-remove script of an older package only deletes the link.
	if [ -n "$LINK_DIR" ]; then clear_linked "$LINK_DIR"; fi
	if ! pm_install "$1"; then
		echo "cloudme-test: installing $1 failed; putting $2 back" >&2
		put_back "$2"
		die "installing $1 failed"
	fi
	if restore_saved; then drop_keep; fi
	set_traps
}

# install_packages PKG OTHER: install PKG; when the other variant is installed, swap it out.
install_packages() {
	if installed "$2"; then
		swap_variants "$1" "$2"
	else
		pm_install "$1" || die "installing $1 failed"
	fi
	if [ "$LUCI" = 1 ]; then pm_install "$PKG_LUCI" || die "installing the LuCI page failed"; fi
}

# set_token TOKEN: uci reads it from its standard input. As an argument every user of the router
# could read it in the process list. check_token let through nothing that ends the quotes.
set_token() {
	printf "set cloudme-test.main.token='%s'\n" "$1" | uci -q batch || true
	[ "$(uci -q get cloudme-test.main.token)" = "$1" ] || die "cannot write the install token to $UCI_FILE"
}

# set_option OPTION VALUE: allowed_kinds is a list option, the others are plain ones.
set_option() {
	if [ "$1" = token ]; then
		set_token "$2"
		return 0
	fi
	if [ "$1" = allowed_kinds ]; then
		uci -q delete cloudme-test.main.allowed_kinds || true
		# shellcheck disable=SC2046 # check_set only lets lower case words, commas and blanks through
		for kind in $(printf '%s' "$2" | tr ',' ' '); do uci add_list "cloudme-test.main.allowed_kinds=$kind"; done
		return 0
	fi
	uci set "cloudme-test.main.$1=$2"
}

apply_sets() {
	while IFS= read -r kv; do
		[ -n "$kv" ] || continue
		set_option "${kv%%=*}" "${kv#*=}"
	done <<EOF
$SETS
EOF
}

# write_config writes every setting before the agent is started, so that it starts once,
# with all of them.
write_config() {
	# The settings hold the install token: root's only (uci commit keeps the mode).
	[ -f "$UCI_FILE" ] || (umask 077 && : > "$UCI_FILE")
	uci set cloudme-test.main=agent
	uci set cloudme-test.main.enabled=1
	if [ -n "$TOKEN" ]; then set_token "$TOKEN"; fi
	if [ "$BASE" != "$DEFAULT_BASE" ]; then
		uci set "cloudme-test.main.center=$BASE"
		uci set "cloudme-test.main.fallback_url=wss://${BASE#https://}/v1/ws"
		uci set "cloudme-test.main.dl_base=$DL"
	fi
	if [ -n "$EXTRA_CA" ]; then
		put_ca "$EXTRA_CA" || die "cannot install the extra CA certificate"
		uci set "cloudme-test.main.extra_ca=$CA_FILE"
	fi
	apply_sets
	uci commit cloudme-test
	chmod 0600 "$UCI_FILE"
}

# start_agent (re)starts the service. A status.json that is still there is from an
# earlier instance (it lives in RAM, but a rerun, or a router that was not rebooted, has
# one): it must not be taken for this instance's. stop_agent returns only when no process
# of the agent is left, so the agent cannot write the file again, and a link that took the
# place of the directory is removed.
start_agent() {
	stop_agent || die "cannot make sure that the agent has stopped; restart the router to start it with the new settings"
	if [ -L "$RUN_DIR" ]; then rm -f -- "$RUN_DIR"; fi
	# Only in a directory of the agent's (or root's) that nobody else can write: the init script
	# sets any other one aside when it starts the service. stop_agent returned only when no process
	# of the agent's user was left, so nothing can put a link in the way of rm, which does not
	# follow a link in the last part of the path anyway.
	if ours_dir "$RUN_DIR"; then rm -f -- "$STATUS"; fi # allowed: after stop_agent, in a directory ours_dir checked
	"$INIT" enable || die "cannot enable the service"
	# What the system log says from here on is about this start (see jail_failed).
	LOG_MARK="cloudme-test-installer-start-$$-$(date +%s)"
	logger -t cloudme-test "$LOG_MARK" 2>/dev/null || LOG_MARK=""
	"$INIT" start || die "cannot start the service; see: logread -e cloudme-test"
}

# jail_lines prints the errors ujail logged for the agent since the start of the service
# (LOG_MARK): procd logs the stderr of the ujail it starts for the agent as
# "daemon.err cloudme-test-agent[pid]: jail: ..." (ujail also sends a copy to syslog, without
# the name). What ujail says when all is well ("jail: exec-ing ...", "jail: jail (pid) exited
# with exit: N") goes to its stdout, which procd logs at level info. The jails of other
# services carry their own names. Nothing when there is no logread or no mark.
jail_lines() {
	[ -n "$LOG_MARK" ] && command -v logread >/dev/null 2>&1 || return 0
	logread 2>/dev/null | sed -n "/$LOG_MARK/,\$p" | grep -E '\.err cloudme-test-agent\[[0-9]+\]: jail: ' || true
}

# jail_failed: the agent runs only in a jail, and procd's ujail could not start it there.
# procd then starts the jail again every 5 seconds, forever, and the agent never runs. That
# is so when, since the service was started, the agent has not written its status file,
# no process of its user is running, and two jails (two process ids) of the agent logged
# errors: the first start and at least one restart failed. It is asked from the 8th second
# of the wait on: by then an agent that started has written its status, and procd has
# restarted a jail that failed.
jail_failed() {
	[ ! -f "$STATUS" ] || return 1
	[ -z "$(agent_pids)" ] || return 1
	[ "$(jail_lines | sed -n 's/.*cloudme-test-agent\[\([0-9]*\)\]: jail: .*/\1/p' | sort -u | wc -l)" -ge 2 ]
}

# openwrt_version prints the OpenWrt release and the version of procd-ujail, as far as they
# can be found.
openwrt_version() {
	# shellcheck source=/dev/null
	rel=$( (. /etc/openwrt_release && echo "${DISTRIB_DESCRIPTION:-${DISTRIB_RELEASE:-}}") 2>/dev/null) || rel=""
	if [ "$PM" = apk ]; then
		uj=$(apk list -I procd-ujail 2>/dev/null | awk 'NR == 1 { print $1 }')
	else
		uj=$(opkg list-installed procd-ujail 2>/dev/null | awk 'NR == 1 { print $1 " " $3 }')
	fi
	echo "${rel:-unknown OpenWrt release}, ${uj:-procd-ujail of unknown version}"
}

# jail_failure stops and disables the service (a respawn loop helps nobody and would start
# again at every boot), says why, and fails. The settings, the install token among them,
# are left as they are: the agent never ran, so the token is unused.
jail_failure() {
	# What ujail said, once each, in plain characters only (anything can write to syslog).
	lines=$(jail_lines | sed 's/^.*\(jail: \)/\1/' | tr -cd ' -~\n' | awk '!seen[$0]++' | tail -n 5)
	stop_agent || true
	"$INIT" disable >/dev/null 2>&1 || true
	echo "cloudme-test: procd could not start the agent in its jail (ujail). The system log says:" >&2
	printf '%s\n' "$lines" | sed 's/^/  /' >&2
	echo "cloudme-test: this router ($(openwrt_version)) cannot run the agent, which runs only in a jail; it is not supported." >&2
	echo "cloudme-test: upgrading OpenWrt to a current release usually fixes this; then run this installer again." >&2
	echo "cloudme-test: the service has been stopped and disabled. The install token is still stored in $UCI_FILE;" >&2
	echo "cloudme-test: to remove it: uci delete cloudme-test.main.token; uci commit cloudme-test" >&2
	exit 1
}

# read_as_agent FILE MAX OUT copies at most MAX bytes of FILE, a path in the agent's own
# directories, to OUT (in $tmp, root's). It reads as the agent's user, not as root: the agent
# can put a link to anything in the place of FILE at any moment, also between a check and the
# open, and what root would open through it (a device such as /dev/watchdog, a file of root's)
# the agent's user can not. A FIFO or anything else that blocks is given up after 3 seconds
# (BusyBox has no timeout by default). The same as the RAM variant's fetch.sh.
read_as_agent() {
	rm -f "$3" "$tmp/none.pid"
	# The BusyBox of OpenWrt 23.05 and older has no setsid: see read_detached.
	if ! command -v setsid >/dev/null 2>&1; then
		read_detached "$1" "$2" "$3"
		return
	fi
	# -p names a pid file that does not exist: start-stop-daemon looks for no running
	# process (it would otherwise refuse to start dd while one matches) and runs dd at once.
	# setsid: a session of its own, without a controlling terminal, and with no file of this
	# script open but its output (stdin /dev/null, 3 to 9 closed): even a process of the agent's
	# user that could trace it would find no terminal of root's to push input into.
	setsid start-stop-daemon -S -c "$AGENT_USER" -p "$tmp/none.pid" -x /bin/dd -- \
		if="$1" bs="$2" count=1 </dev/null >"$3" 2>/dev/null 3>&- 4>&- 5>&- 6>&- 7>&- 8>&- 9>&- &
	reader=$!
	(sleep 3 && kill -9 "$reader") >/dev/null 2>&1 &
	watch=$!
	rc=0
	wait "$reader" || rc=$?
	kill "$watch" 2>/dev/null || true
	return "$rc"
}

# read_detached FILE MAX OUT: what read_as_agent does, on a BusyBox without setsid (OpenWrt
# 23.05 and older). start-stop-daemon -b gives dd a session of its own instead: it calls
# setsid and points stdin, stdout and stderr at /dev/null; 3 to 9 are closed here. dd
# writes what it read into a file of the agent's user in a new directory of root's in /tmp,
# which that user can pass through but not change (0711), and start-stop-daemon writes the
# pid of dd there (as root, before it becomes the agent's user): dd is done when that process
# is gone. After 3 seconds it is killed, if that pid is still a process of the agent's user,
# and nothing is read. At most MAX bytes of what dd wrote go to OUT; nothing written is a
# failure. RD names the directory while it exists (a signal handler may remove it).
read_detached() {
	rd=$(mktemp -d /tmp/cloudme-test-read.XXXXXX) || return 1
	rd_rc=1
	rd_pid=""
	if chmod 0711 "$rd" && (umask 077 && : >"$rd/out") && chown "$AGENT_USER" "$rd/out" &&
		start-stop-daemon -S -b -m -c "$AGENT_USER" -p "$rd/dd.pid" -x /bin/dd -- \
			if="$1" of="$rd/out" bs="$2" count=1 </dev/null >/dev/null 2>&1 3>&- 4>&- 5>&- 6>&- 7>&- 8>&- 9>&-; then
		# BusyBox sleeps whole seconds only: look 20 times at once (dd is usually done within
		# them), then once a second, 3 seconds in all.
		rd_n=0
		while :; do
			rd_pid=$(cat "$rd/dd.pid" 2>/dev/null) || rd_pid=""
			case "$rd_pid" in
			"" | *[!0-9]*) rd_pid="" ;;
			*) if ! kill -0 "$rd_pid" 2>/dev/null; then rd_rc=0; break; fi ;;
			esac
			[ "$rd_n" -lt 23 ] || break
			[ "$rd_n" -lt 20 ] || sleep 1
			rd_n=$((rd_n + 1))
		done
		rd_uid=$(id -u "$AGENT_USER" 2>/dev/null) || rd_uid=""
		case "$rd_uid" in "" | *[!0-9]*) rd_uid=x ;; esac
		if [ "$rd_rc" != 0 ] && [ -n "$rd_pid" ] &&
			grep -q "^Uid:[[:space:]]*${rd_uid}[[:space:]]" "/proc/$rd_pid/status" 2>/dev/null; then
			kill -9 "$rd_pid" 2>/dev/null || true
		fi
		# dd's exit status is not known here: nothing read counts as a failure (dd could not
		# open the file, or it was empty).
		[ -s "$rd/out" ] || rd_rc=1
		if [ "$rd_rc" = 0 ]; then head -c "$2" "$rd/out" >"$3" || rd_rc=1; fi
	fi
	rm -f "$rd/out" "$rd/dd.pid"
	rmdir "$rd" 2>/dev/null || true
	rd=""
	return "$rd_rc"
}

# read_status prints status.json (its first 16 KiB), nothing when it is not a plain file or
# can not be read (see read_as_agent).
read_status() {
	{ [ -f "$STATUS" ] && [ ! -L "$STATUS" ]; } || return 0
	read_as_agent "$STATUS" 16384 "$tmp/status.json" || return 0
	head -c 16384 "$tmp/status.json"
}

# forget_token removes the install token (it is single-use) from the settings and from the init
# script's copy for the running agent. That copy is changed in place, without a new file: the
# jail holds the file itself, and would keep the old one with the token.
forget_token() {
	if [ -n "$(uci -q get cloudme-test.main.token)" ]; then
		uci -q delete cloudme-test.main.token || true
		uci commit cloudme-test
	fi
	{ [ -f "$JAIL_CONF" ] && [ ! -L "$JAIL_CONF" ] && grep -q '^CMT_TOKEN=' "$JAIL_CONF"; } || return 0
	others=$(grep -v '^CMT_TOKEN=' "$JAIL_CONF") || others=""
	printf '%s' "${others:+$others$NL}" > "$JAIL_CONF" ||
		echo "cloudme-test: warning: could not remove the install token from $JAIL_CONF" >&2
	return 0
}

wait_connected() {
	i=0
	phase=""
	while [ "$i" -lt "$WAIT_SEC" ]; do
		# Not st=$(read_status): in that subshell a signal would leave read_detached's directory
		# behind (traps are cleared there, and rd is only set there).
		read_status >"$tmp/st" || : >"$tmp/st"
		st=$(cat "$tmp/st")
		if [ -n "$st" ]; then
			if [ "$(jsonfilter -s "$st" -e '@.connected' 2>/dev/null)" = true ]; then
				forget_token # never keep it on flash
				# The agent wrote this, so only plain characters reach the terminal.
				node=$(jsonfilter -s "$st" -e '@.node_id' 2>/dev/null | tr -cd 'A-Za-z0-9._-')
				echo "cloudme-test: connected as node $node"
				return 0
			fi
			phase=$(jsonfilter -s "$st" -e '@.phase' 2>/dev/null | tr -cd 'a-z_') || phase=""
			case "$phase" in
			token_rejected)
				forget_token
				die "the install token was rejected (expired or already used); create a new one in the member center and run this installer again"
				;;
			need_token) die "no install token; run this installer again with --token" ;;
			identity_error) die "the agent cannot use $CONF_DIR; see: logread -e cloudme-test" ;;
			esac
		elif [ "$i" -ge 8 ] && [ $((i % 4)) = 0 ] && jail_failed; then
			jail_failure
		fi
		sleep 1
		i=$((i + 1))
	done
	echo "cloudme-test: installed, but the agent has not connected yet (last state: ${phase:-unknown}); it keeps trying." >&2
	echo "cloudme-test: the install token is still stored in $UCI_FILE. When the agent has connected, run this installer again without --token," >&2
	echo "cloudme-test: or remove it with: uci delete cloudme-test.main.token; uci commit cloudme-test; $INIT reload. See also: logread -e cloudme-test" >&2
	return 0
}

install_agent() {
	DA=$(distrib_arch)
	ARCH=$(agent_arch "$DA") || die "unsupported router architecture $DA$(unsupported_why "$DA")"
	lookup_agent_uid
	if ujail_waits && [ -n "$(agent_pids)" ]; then
		die "this router has been running for more than 24 days, after which OpenWrt 21.02 does not start the node again; restart the router (or update OpenWrt), then run this installer again. The node runs on and nothing was changed"
	fi
	tmp=$(mktemp -d)
	add_feed
	choose_mode
	if [ "$MODE" = tmp ]; then
		install_packages "$PKG_TMP" "$PKG_FLASH"
		pkg=$PKG_TMP
	else
		install_packages "$PKG_FLASH" "$PKG_TMP"
		pkg=$PKG_FLASH
	fi
	write_config
	start_agent
	if ujail_waits; then
		echo "cloudme-test: installed ($pkg). Now restart the router, and the node starts: the router has been running for more than 24 days, after which OpenWrt 21.02 does not start the node. An update of OpenWrt cures this for good."
		if [ -n "$(uci -q get cloudme-test.main.token)" ]; then
			echo "cloudme-test: do it soon: the install token works for 24 hours from when you created it."
		fi
		return 0
	fi
	echo "cloudme-test: installed ($pkg), waiting for the agent to connect..."
	wait_connected
}

main() {
	parse_args "$@"
	if [ "$ACTION" = arch ]; then
		print_arch
		return 0
	fi
	[ "$(id -u)" = 0 ] || die "run as root"
	detect_pm
	if [ "$ACTION" = uninstall ]; then
		uninstall
		return 0
	fi
	trap cleanup EXIT
	set_traps
	install_agent
}
{ main "$@"; }
