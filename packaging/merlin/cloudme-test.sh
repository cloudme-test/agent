#!/bin/sh
# Start, stop and supervise the Cloud.me Test agent on Asuswrt-Merlin.
# /jffs/scripts/services-start runs "cloudme-test.sh start" at boot.
# Usage: cloudme-test.sh start|stop|restart|status
# Exit code 75 from the agent means "restart me" (upgrade or rollback): it is
# restarted at once. After any other exit it is restarted after a delay that grows
# from 5 seconds to 5 minutes (a run of more than a minute starts the delay over).
# The supervisor never gives up. The agent runs as root, like everything on
# Asuswrt; its log is /tmp/cloudme-test/agent.log.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
# The agent sets CMT_LAUNCHED itself when it starts an upgraded binary; an
# inherited one would stop it from doing so.
unset CMT_LAUNCHED
ADDON=/jffs/addons/cloudme-test
RUN=/tmp/cloudme-test
AGENT=$ADDON/cloudme-test-agent
SUP=$RUN/supervisor.pid
CA_COPY=$ADDON/ca-bundle.crt
STOP_SEC=${CMT_STOP_SEC:-15}

# The agent looks for the system CA certificates where Go does
# (/etc/ssl/certs/ca-certificates.crt among others), not in the firmware's /rom or in
# Entware's /opt, so it is handed a bundle: the first one of /etc and /rom. Entware's
# bundle goes through a copy on JFFS (the installer makes it): the USB drive that holds /opt
# is usually mounted after services-start has run and the agent retries without exiting, so
# nothing here may depend on /opt at boot. The copy is refreshed from /opt whenever that is
# there, and used when it is not.
export_ca() {
	[ -z "${SSL_CERT_FILE:-}" ] || return 0
	for f in /etc/ssl/certs/ca-certificates.crt /rom/etc/ssl/certs/ca-certificates.crt; do
		if [ -s "$f" ]; then
			SSL_CERT_FILE=$f
			export SSL_CERT_FILE
			return 0
		fi
	done
	opt=/opt/etc/ssl/certs/ca-certificates.crt
	if [ -s "$opt" ] && ! cmp -s "$opt" "$CA_COPY"; then
		rm -f "$CA_COPY.new"
		if ! { cp "$opt" "$CA_COPY.new" && chmod 0644 "$CA_COPY.new" && mv -f "$CA_COPY.new" "$CA_COPY"; }; then
			rm -f "$CA_COPY.new"
		fi
	fi
	for f in "$CA_COPY" "$opt"; do
		if [ -s "$f" ]; then
			SSL_CERT_FILE=$f
			export SSL_CERT_FILE
			return 0
		fi
	done
	return 0
}

# agent_pids prints the process ids of the agent, also of one whose supervisor is gone.
# Its command line starts with the program's path, which after a self-upgrade is the
# upgraded binary in bin/ (the agent starts it in its own place); a process that has
# exited has no command line.
agent_pids() {
	for f in /proc/[0-9]*/cmdline; do
		case "$(tr '\0' ' ' 2>/dev/null < "$f")" in
		"$AGENT run "* | "$ADDON/bin/cloudme-test-agent-"*" run "*)
			p=${f#/proc/}
			echo "${p%/cmdline}"
			;;
		esac
	done
}

# run_ok: $RUN is a directory, not a link, of root's, that neither its group nor others can
# write. It lies in /tmp, which every user can write, and root writes the pid file, the stop
# mark and (the agent) the log there: a directory or a link that another user put there first
# would let that user make root write elsewhere. One lstat (ls -ldn), nothing followed.
run_ok() {
	l=$(ls -ldn -- "$RUN" 2>/dev/null) || return 1
	set -f
	# shellcheck disable=SC2086 # the words of one line of ls: mode, links, uid, ...
	set -- $l
	set +f
	case "${1:-}" in d????-??-*) ;; *) return 1 ;; esac
	[ "${3:-}" = 0 ]
}

# prep_run makes $RUN such a directory. A link or a file in its place is removed (rm does not
# follow it); a directory that is not root's, or that others can write, is renamed into a new
# directory only root can enter (not deleted: removing a tree another user can still change
# is a race; /tmp is RAM) and made again. mkdir fails on anything that is there by then. It
# fails when $RUN is not such a directory in the end.
prep_run() {
	if [ -L "$RUN" ] || { [ -e "$RUN" ] && [ ! -d "$RUN" ]; }; then rm -f "$RUN"; fi
	if [ -d "$RUN" ] && ! run_ok; then
		q=$(mktemp -d "$RUN.untrusted.XXXXXX") && mv -- "$RUN" "$q/" || return 1
		logger -t cloudme-test "$RUN was not root's, or others could write it: moved to $q" 2>/dev/null
	fi
	[ -d "$RUN" ] || (umask 022 && mkdir -- "$RUN") || return 1
	run_ok
}

# supervisor_alive succeeds when the pid file names a live process of this script (the
# file is in RAM, but a pid can be reused); the pid is left in SPID.
supervisor_alive() {
	[ -f "$SUP" ] || return 1
	SPID=$(cat "$SUP" 2>/dev/null)
	[ -n "$SPID" ] || return 1
	kill -0 "$SPID" 2>/dev/null || return 1
	case "$(tr '\0' ' ' 2>/dev/null < "/proc/$SPID/cmdline")" in
	*cloudme-test*) return 0 ;;
	esac
	return 1
}

supervise() {
	trap '' HUP
	cd / || exit 1
	delay=5
	while [ ! -f "$RUN/stopping" ]; do
		export_ca
		started=$(date +%s)
		"$AGENT" run --platform merlin --log-file "$RUN/agent.log" >/dev/null 2>&1 &
		rc=0
		wait $! || rc=$?
		[ -f "$RUN/stopping" ] && break
		if [ "$rc" -eq 75 ] || [ $(($(date +%s) - started)) -gt 60 ]; then
			delay=5
			sleep 1
		else
			logger -t cloudme-test "agent exited with code $rc, restarting in ${delay}s" 2>/dev/null
			sleep "$delay"
			delay=$((delay * 2))
			[ "$delay" -gt 300 ] && delay=300
		fi
	done
}

# stop_agents ends every agent process: SIGTERM, up to STOP_SEC seconds for it to save its
# state and exit, then SIGKILL. It succeeds only when none is left.
stop_agents() {
	pids=$(agent_pids)
	[ -n "$pids" ] || return 0
	# shellcheck disable=SC2086 # process ids only
	kill $pids 2>/dev/null
	i=0
	while [ -n "$(agent_pids)" ] && [ "$i" -lt "$STOP_SEC" ]; do
		sleep 1
		i=$((i + 1))
	done
	pids=$(agent_pids)
	if [ -n "$pids" ]; then
		# shellcheck disable=SC2086
		kill -9 $pids 2>/dev/null
		sleep 1
	fi
	[ -z "$(agent_pids)" ]
}

do_start() {
	prep_run || {
		echo "cloudme-test: $RUN is not a directory of root's that only root can write" >&2
		return 1
	}
	if supervisor_alive; then
		echo "cloudme-test: already running"
		return 0
	fi
	rm -f "$RUN/stopping"
	# An agent that lost its supervisor (it was killed) would run twice.
	stop_agents || {
		echo "cloudme-test: an agent that was left running does not stop" >&2
		return 1
	}
	supervise < /dev/null > /dev/null 2>&1 &
	echo $! > "$SUP"
}

# The supervisor goes first, so that it cannot restart the agent that is stopped next.
do_stop() {
	prep_run || {
		echo "cloudme-test: $RUN is not a directory of root's that only root can write" >&2
		return 1
	}
	touch "$RUN/stopping"
	if supervisor_alive; then kill "$SPID" 2>/dev/null; fi
	rm -f "$SUP"
	stop_agents
}

rc=0
case "${1:-}" in
start) do_start || rc=$? ;;
stop) do_stop || rc=$? ;;
restart)
	do_stop || rc=$?
	if [ "$rc" -eq 0 ]; then do_start || rc=$?; fi
	;;
status) exec "$AGENT" status --platform merlin ;;
*)
	echo "usage: $0 start|stop|restart|status" >&2
	rc=2
	;;
esac
exit "$rc"
