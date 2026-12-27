#!/bin/sh
# Cloud.me Test agent installer for Asuswrt-Merlin. Published as
# https://www.cloud.me/dl/merlin/install.sh:
#
#   curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token XXX
#
# Run it over SSH with the router's admin account (JFFS must be on: Administration >
# System > Persistent JFFS2 partition). It installs the current stable build for this CPU
# that /dl/agent/stable.txt lists (size and sha256 are checked) into
# /jffs/addons/cloudme-test, puts a small supervisor script next to it, adds one line to
# /jffs/scripts/services-start so that the agent starts at every boot, and waits until the
# agent has reached the center. The one-time install token is written to
# /jffs/addons/cloudme-test/agent.conf and deleted again once the agent has connected (or
# the center has rejected it); if the agent has not connected when the installer stops
# waiting, the token stays there and the installer says how to remove it. Later upgrades
# are done by the agent itself (signed); they are kept on /jffs, so they survive a reboot.
#
# Usage: install.sh [--token T | --token-file FILE] [--base-url URL] [--extra-ca FILE] [--uninstall]
#   --token T        one-time install token from the member center
#   --token-file FILE  the same, from the first line of a file: for a router with other
#                    users, who can see the arguments of a command while it runs
#   --base-url URL   center and download origin (default: https://www.cloud.me);
#                    for test centers and private deployments only
#   --extra-ca FILE  CA certificate of such a center: trusted for the downloads here
#                    (instead of the system CAs) and installed for the agent
#   --uninstall      stop the agent and delete every file and the boot hook it made
# Exit status: 0 done (also when the agent is installed but has not connected yet),
# 1 failed, 2 bad usage. CMT_INSTALL_WAIT_SEC (default 90) is how many seconds to wait for
# the agent to connect, CMT_INSTALL_STALL_SEC (default 60) after how many seconds a download that
# stands still is given up.
#
# Asuswrt has no separate user for services: the agent runs as root, as everything else
# does. Nothing is followed through a link that the installer did not create when it
# deletes (an uninstall removes a link where one of its directories should be).
#
# The script is a set of functions and one last call, in braces, so a download that
# stops early (curl | sh) runs nothing: a cut inside the braces is a syntax error.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin:/opt/sbin:/opt/bin
export PATH
umask 022

DEFAULT_BASE=https://www.cloud.me
BASE=$DEFAULT_BASE
TOKEN=""
TOKEN_FILE=""
EXTRA_CA=""
ACTION=install
WAIT_SEC=${CMT_INSTALL_WAIT_SEC:-90}
STALL_SEC=${CMT_INSTALL_STALL_SEC:-60}
# The largest files that are downloaded: the list (4 KB) and the program (about 9 MB).
MAX_LIST=65536
MAX_AGENT=104857600
ADDON=/jffs/addons/cloudme-test
RUN=/tmp/cloudme-test
CONF=$ADDON/agent.conf
CA_FILE=$ADDON/extra-ca.pem
CA_COPY=$ADDON/ca-bundle.crt
CA_ETC=/etc/ssl/certs/ca-certificates.crt
CA_ROM=/rom/etc/ssl/certs/ca-certificates.crt
CA_OPT=/opt/etc/ssl/certs/ca-certificates.crt
STATUS=$RUN/status.json
HOOK_DIR=/jffs/scripts
HOOK=$HOOK_DIR/services-start
MARK='# cloudme-test'
HOOK_LINE="$ADDON/cloudme-test.sh start & $MARK"
tmp=""
STAGING=0
HAS_TOKEN=0
CA_BUNDLE=""
DL=""

die() { echo "cloudme-test: $*" >&2; exit 1; }
bad_usage() {
	echo "cloudme-test: $*" >&2
	echo "usage: install.sh [--token T | --token-file FILE] [--base-url URL] [--extra-ca FILE] [--uninstall]" >&2
	exit 2
}
usage() {
	cat <<'EOF'
usage: install.sh [--token T | --token-file FILE] [--base-url URL] [--extra-ca FILE] [--uninstall]
  --token T        one-time install token from the member center
  --token-file FILE  the token from a file (other users can see the arguments of a command)
  --base-url URL   center and download origin (default: https://www.cloud.me);
                   for test centers and private deployments only
  --extra-ca FILE  CA certificate of such a center
  --uninstall      stop the agent and delete every file and the boot hook it made
EOF
}
cleanup() {
	if [ -n "$tmp" ]; then rm -rf -- "$tmp"; fi
	if [ "$STAGING" = 1 ]; then rm -f -- "$ADDON/cloudme-test-agent.new" "$ADDON/cloudme-test.sh.new" "$CONF.new" "$CA_FILE.new" "$CA_COPY.new"; fi
	return 0
}

need_value() { [ $# -ge 2 ] || bad_usage "$1 needs a value"; }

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
		--base-url) need_value "$@"; BASE=$2; shift 2 ;;
		--extra-ca) need_value "$@"; EXTRA_CA=$2; shift 2 ;;
		--uninstall) ACTION=uninstall; shift ;;
		-h | --help) usage; exit 0 ;;
		*) bad_usage "unknown option $1" ;;
		esac
	done
	while [ "${BASE%/}" != "$BASE" ]; do BASE=${BASE%/}; done
	case "$BASE" in https://?*) ;; *) bad_usage "--base-url must be an https:// URL" ;; esac
	case "$BASE" in
	*[[:space:]]* | *[[:cntrl:]]* | *\"* | *\'* | *\\* | *\$* | *\`* | *\?* | *\#*)
		bad_usage "--base-url has characters that are not allowed" ;;
	esac
	case "$WAIT_SEC" in "" | *[!0-9]*) WAIT_SEC=90 ;; esac
	case "$STALL_SEC" in "" | *[!0-9]*) STALL_SEC=60 ;; esac
	if [ -n "$TOKEN_FILE" ]; then
		[ -z "$TOKEN" ] || bad_usage "--token and --token-file: use one of them"
		read_token_file "$TOKEN_FILE"
	fi
	# The token goes into agent.conf: one line, no quoting surprises.
	case "$TOKEN" in
	*[[:space:]]* | *[[:cntrl:]]* | *\"* | *\'*) bad_usage "the token has characters that are not allowed" ;;
	esac
	if [ -n "$EXTRA_CA" ]; then
		{ [ -f "$EXTRA_CA" ] && [ -r "$EXTRA_CA" ]; } || bad_usage "--extra-ca: no such file: $EXTRA_CA"
		grep -q 'BEGIN CERTIFICATE' "$EXTRA_CA" || bad_usage "--extra-ca: no PEM certificate in $EXTRA_CA"
	fi
	DL=$BASE/dl
}

check_router() {
	command -v nvram >/dev/null 2>&1 || die "this does not look like Asuswrt-Merlin (no nvram command)"
	{ [ -d /jffs ] && [ -w /jffs ]; } || die "JFFS is not available (or read-only); turn it on under Administration > System > Persistent JFFS2 partition"
}

# Canonical architecture names (proto.Arch). Merlin builds exist for armv7 and arm64; amd64
# is listed only in the test manifest (the test container).
detect_arch() {
	case "$(uname -m)" in
	aarch64 | arm64) ARCH=arm64 ;;
	armv7* | armv8l) ARCH=armv7 ;;
	x86_64 | amd64) ARCH=amd64 ;;
	*) die "unsupported CPU $(uname -m); builds exist for ARMv7 and ARM64 routers" ;;
	esac
}

# The agent verifies the center's TLS certificate with the system CA certificates. The
# firmware and Entware keep a bundle in different places; without any (and without
# --extra-ca) nothing would connect, so that is said now and not after the install.
find_ca() {
	for f in "$CA_ETC" "$CA_ROM" "$CA_OPT"; do
		if [ -s "$f" ]; then CA_BUNDLE=$f; return 0; fi
	done
	return 1
}

check_paths() {
	if [ -L "$ADDON" ]; then
		die "$ADDON is a symbolic link; remove it (or move its contents to a real directory) and run the installer again"
	fi
	if [ -e "$ADDON" ] && [ ! -d "$ADDON" ]; then die "$ADDON exists and is not a directory"; fi
	if [ -e "$HOOK_DIR" ] && [ ! -d "$HOOK_DIR" ]; then die "$HOOK_DIR exists and is not a directory"; fi
	if [ -L "$HOOK" ] || { [ -e "$HOOK" ] && [ ! -f "$HOOK" ]; }; then
		die "$HOOK is not a regular file (a link?); the installer does not edit through links"
	fi
}

# fetch URL FILE MAX downloads at most about MAX bytes. Redirects are not followed: /dl/ has none,
# and one would lead past the check of the address. The limit of the shell (ulimit, in blocks of
# 512 or 1024 bytes) holds also when the server does not say how much is coming. There is no limit
# of the whole time: a slow line may take long. A connection that brings less than 1000 bytes a
# second for a minute stands still and is given up.
fetch() {
	code=$(
		ulimit -f $(($3 / 512 + 2))
		url=$1 file=$2 max=$3
		set -- --cacert "${EXTRA_CA:-$CA_BUNDLE}"
		curl -fsS "$@" --proto '=https' --connect-timeout 20 --speed-limit 1000 --speed-time "$STALL_SEC" \
			--retry 3 --retry-max-time 600 --max-filesize "$max" -w '%{http_code}' -o "$file" "$url" </dev/null
	) || return 1
	[ "$code" = 200 ]
}

# download_agent leaves the verified build in $tmp/agent and its version in $VERSION.
download_agent() {
	fetch "$DL/agent/stable.txt" "$tmp/stable.txt" "$MAX_LIST" || die "download failed: $DL/agent/stable.txt"
	VERSION=$(awk '$1 == "version" { print $2; exit }' "$tmp/stable.txt" | tr -cd 'A-Za-z0-9._-')
	entry=$(awk -v a="$ARCH" '$1 == "merlin" && $2 == a { print $3, $4, $5; exit }' "$tmp/stable.txt")
	{ [ -n "$VERSION" ] && [ -n "$entry" ]; } || die "no stable Merlin build for $ARCH in $DL/agent/stable.txt"
	# shellcheck disable=SC2086 # three words: sha256 size url
	set -- $entry
	[ $# = 3 ] || die "malformed line for $ARCH in $DL/agent/stable.txt"
	want_sha=$1
	want_size=$2
	url=$3
	# Nothing is downloaded from outside <base>/dl/, and from there only a plain file.
	case "$url" in
	*..* | *\?* | *\#*) die "unexpected download URL $url (not a plain file under $DL/)" ;;
	"$DL/"?*) ;;
	*) die "unexpected download URL $url (not under $DL/)" ;;
	esac
	case "$want_sha" in *[!0-9a-f]*) die "malformed checksum for $ARCH in $DL/agent/stable.txt" ;; esac
	[ "${#want_sha}" = 64 ] || die "malformed checksum for $ARCH in $DL/agent/stable.txt"
	case "$want_size" in "" | *[!0-9]* | ??????????*) die "malformed size for $ARCH in $DL/agent/stable.txt" ;; esac
	[ "$want_size" -le "$MAX_AGENT" ] || die "malformed size for $ARCH in $DL/agent/stable.txt"
	echo "cloudme-test: downloading $VERSION for $ARCH"
	fetch "$url" "$tmp/agent" "$want_size" || die "download failed: $url"
	[ "$(wc -c < "$tmp/agent" | tr -d ' ')" = "$want_size" ] || die "size mismatch for the $ARCH binary"
	[ "$(sha256sum "$tmp/agent" | cut -d' ' -f1)" = "$want_sha" ] || die "checksum mismatch for the $ARCH binary"
}

# stage_binary makes the directories and puts the verified build next to its final place and
# runs it once, so that a build that does not run here (wrong CPU, no space, a file system
# that does not allow exec) is found before anything is stopped or replaced. A router that
# never used custom scripts has no /jffs/scripts yet: it is made now (root, 0755), not when
# the boot script is written, which is after the running agent was stopped.
stage_binary() {
	STAGING=1
	mkdir -p "$ADDON"
	if [ ! -d "$HOOK_DIR" ]; then
		{ mkdir -p "$HOOK_DIR" && chmod 0755 "$HOOK_DIR"; } || die "cannot create $HOOK_DIR"
	fi
	rm -f -- "$ADDON/cloudme-test-agent.new"
	if ! cp "$tmp/agent" "$ADDON/cloudme-test-agent.new"; then
		rm -f -- "$ADDON/cloudme-test-agent.new"
		die "cannot copy the agent to $ADDON (is JFFS full?)"
	fi
	chmod 0755 "$ADDON/cloudme-test-agent.new"
	if ! "$ADDON/cloudme-test-agent.new" --version > /dev/null 2>&1 < /dev/null; then
		rm -f -- "$ADDON/cloudme-test-agent.new"
		die "the downloaded binary does not run on this router"
	fi
}

# stop_agent returns only when the supervisor and the agent are gone (the supervisor script
# waits for that and fails when it cannot be sure).
stop_agent() {
	if [ -x "$ADDON/cloudme-test.sh" ]; then
		"$ADDON/cloudme-test.sh" stop < /dev/null || die "cannot stop the running agent; restart the router and run this installer again"
	fi
}

# write_supervisor writes the supervisor script. The text between the CMT_SVC markers is
# agent/packaging/merlin/cloudme-test.sh verbatim (checked by
# agent/packaging/test/check-embedded.sh). It is renamed into place: a supervisor that still
# runs keeps reading the old file.
write_supervisor() {
	rm -f -- "$ADDON/cloudme-test.sh.new"
	cat > "$ADDON/cloudme-test.sh.new" <<'CMT_SVC'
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
CMT_SVC
	chmod 0755 "$ADDON/cloudme-test.sh.new"
	mv -f "$ADDON/cloudme-test.sh.new" "$ADDON/cloudme-test.sh"
}

# keep_ca_copy: Entware lives on a USB drive that is usually mounted after services-start has
# run, and the agent keeps retrying TLS without exiting, so a bundle that exists only under
# /opt could be missing for good after a reboot. When the firmware has none, the bundle of
# Entware is copied to JFFS ($CA_COPY: root, 0644, renamed into place) and the supervisor
# hands that copy to the agent (and refreshes it whenever /opt is there). A copy that is not
# needed because the firmware has a bundle is removed.
keep_ca_copy() {
	rm -f -- "$CA_COPY.new"
	if [ -s "$CA_ETC" ] || [ -s "$CA_ROM" ]; then
		rm -f -- "$CA_COPY"
		return 0
	fi
	[ -s "$CA_OPT" ] || return 0
	if ! { cp "$CA_OPT" "$CA_COPY.new" && chmod 0644 "$CA_COPY.new" && mv -f "$CA_COPY.new" "$CA_COPY"; }; then
		rm -f -- "$CA_COPY.new"
		die "cannot copy $CA_OPT to $CA_COPY (is JFFS full?)"
	fi
	echo "cloudme-test: copied the CA bundle of Entware to $CA_COPY (the USB drive may not be mounted yet when the router starts)"
}

default_conf() {
	cat <<EOF
# Cloud.me Test agent settings (KEY=VALUE). Environment variables with the same
# names override this file. After editing: $ADDON/cloudme-test.sh restart
#
# One-time install token from the member center ("Contribute a node"):
#CMT_TOKEN=
# Owner limits; the stricter of these and the member-center limits applies.
#CMT_MAX_CONCURRENCY=0
#CMT_TRAFFIC_DAY_MB=0
#CMT_TRAFFIC_MONTH_MB=0
#CMT_ALLOWED_KINDS=http,ping,tcping,dns,trace,mtr,ping_stream,tcping_stream,pollution_probe,doh,dot,tls
#CMT_ACTIVE_HOURS=08:00-23:00
#CMT_TZ_OFFSET=+0800
#CMT_LOG_LEVEL=info
EOF
}

# conf_unset FILE KEY / conf_set FILE KEY VALUE edit a settings file in $tmp. The agent
# trims blanks around keys, so those are matched too; the last assignment wins.
conf_unset() {
	grep -v "^[[:space:]]*$2[[:space:]]*=" "$1" > "$1.next" || true
	mv -f "$1.next" "$1"
}
conf_set() {
	conf_unset "$1" "$2"
	printf '%s=%s\n' "$2" "$3" >> "$1"
}

# seed_conf: the current settings when agent.conf is a regular file, else the defaults.
seed_conf() {
	if [ -f "$CONF" ] && [ ! -L "$CONF" ]; then
		cat < "$CONF" > "$tmp/seed"
		if [ -n "$(tail -c 1 "$tmp/seed")" ]; then echo >> "$tmp/seed"; fi
	else
		default_conf > "$tmp/seed"
	fi
}

# render_conf FILE WITH_TOKEN writes the settings this run wants to FILE: the seed, the
# center and CA settings, and the install token (1) or no token at all (0).
render_conf() {
	cp "$tmp/seed" "$1"
	if [ "$BASE" != "$DEFAULT_BASE" ]; then
		conf_set "$1" CMT_CENTER "$BASE"
		conf_set "$1" CMT_FALLBACK_URL "wss://${BASE#https://}/v1/ws"
	fi
	if [ -n "$EXTRA_CA" ]; then conf_set "$1" CMT_EXTRA_CA "$CA_FILE"; fi
	if [ "$2" = 1 ]; then
		if [ -n "$TOKEN" ]; then conf_set "$1" CMT_TOKEN "$TOKEN"; fi
	else
		conf_unset "$1" CMT_TOKEN
	fi
}

# put_conf FILE makes FILE the agent's settings (root only). It is renamed into place, which
# replaces a link instead of following it.
put_conf() {
	rm -f -- "$CONF.new"
	if ! (umask 077 && cat "$1" > "$CONF.new"); then
		rm -f -- "$CONF.new"
		return 1
	fi
	mv -f "$CONF.new" "$CONF"
}

configure() {
	seed_conf
	render_conf "$tmp/install.conf" 1
	render_conf "$tmp/final.conf" 0
	if [ -n "$EXTRA_CA" ]; then
		rm -f -- "$CA_FILE.new"
		if ! { cp "$EXTRA_CA" "$CA_FILE.new" && chmod 0644 "$CA_FILE.new" && mv -f "$CA_FILE.new" "$CA_FILE"; }; then
			rm -f -- "$CA_FILE.new"
			die "cannot install the extra CA certificate"
		fi
	fi
	# Whether there is a token to forget later: the given one, or one left by an earlier run.
	if grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$tmp/install.conf"; then HAS_TOKEN=1; fi
	put_conf "$tmp/install.conf" || die "cannot write $CONF (is JFFS full?)"
}

# forget_token removes the install token from agent.conf (it is single-use). The file is the
# one built before the agent started, not a re-read of what is on disk now.
forget_token() {
	[ "$HAS_TOKEN" = 1 ] || return 0
	if ! put_conf "$tmp/final.conf"; then
		echo "cloudme-test: warning: could not remove the install token from $CONF" >&2
	fi
	return 0
}

# add_hook adds our one line to services-start (the file is created when there is none):
# other lines stay as they are, the file stays executable, a second run adds nothing.
add_hook() {
	if [ ! -e "$HOOK" ]; then printf '#!/bin/sh\n' > "$HOOK"; fi
	if ! grep -qxF "$HOOK_LINE" "$HOOK"; then
		if [ -n "$(tail -c 1 "$HOOK")" ]; then echo >> "$HOOK"; fi
		echo "$HOOK_LINE" >> "$HOOK"
	fi
	if [ ! -x "$HOOK" ]; then chmod 0755 "$HOOK"; fi
}

# remove_hook deletes our line and nothing else. The new file is written next to the old one
# (a copy, so it keeps its mode) and renamed over it: a full JFFS or a power cut leaves either
# the old file or the new one, never a cut one.
remove_hook() {
	[ -f "$HOOK" ] || return 0
	grep -qxF "$HOOK_LINE" "$HOOK" || return 0
	if [ -L "$HOOK" ]; then
		echo "cloudme-test: warning: $HOOK is a link; remove its line ending in '$MARK' yourself" >&2
		return 0
	fi
	new="$HOOK.cloudme-test.new"
	[ -d "$new" ] || rm -f -- "$new"
	if ! { [ ! -e "$new" ] && cp -p -- "$HOOK" "$new" && { grep -vxF "$HOOK_LINE" "$HOOK" > "$new" || [ $? = 1 ]; } \
		&& mv -f -- "$new" "$HOOK"; }; then
		[ -d "$new" ] || rm -f -- "$new"
		echo "cloudme-test: warning: could not remove the line ending in '$MARK' from $HOOK; remove it yourself" >&2
	fi
	return 0
}

# Without "custom scripts" Merlin does not run services-start at all.
enable_jffs_scripts() {
	if [ "$(nvram get jffs2_scripts)" != 1 ]; then
		nvram set jffs2_scripts=1
		nvram commit
		echo "cloudme-test: turned on JFFS custom scripts (Administration > System); they start the agent at boot"
	fi
}

# roots_dir DIR: DIR is a directory (not a link) of root's that neither its group nor others
# can write. One lstat (ls -ldn), nothing followed.
roots_dir() {
	l=$(ls -ldn -- "$1" 2>/dev/null) || return 1
	set -f
	# shellcheck disable=SC2086 # the words of one line of ls: mode, links, uid, ...
	set -- $l
	set +f
	case "${1:-}" in d????-??-*) ;; *) return 1 ;; esac
	[ "${3:-}" = 0 ]
}

# run_is_roots: $RUN is such a directory (the supervisor makes it so; one that another user
# made first in /tmp is never entered here).
run_is_roots() { roots_dir "$RUN"; }

# remove PATH: a link, or anything else that is not a directory, is unlinked (rm -f does not
# follow it); a directory is removed with what is in it only when it is root's and nobody else
# can write it (the agent has stopped); any other directory is left alone, and that is said.
remove() {
	if [ -L "$1" ] || { [ -e "$1" ] && [ ! -d "$1" ]; }; then
		rm -f -- "$1"
	elif [ -d "$1" ]; then
		if roots_dir "$1"; then
			rm -rf -- "$1"
		else
			echo "cloudme-test: warning: $1 is not a directory of root's that only root can write; it was left alone" >&2
		fi
	fi
	return 0
}

# start_agent starts the supervisor. A status file that is still there is from an earlier
# instance (it lives in RAM, but a rerun has one): it must not be taken for this instance's.
# stop_agent returned only when no agent was left, so nothing writes it again.
start_agent() {
	if [ -L "$RUN" ]; then rm -f -- "$RUN"; fi
	if run_is_roots; then rm -f -- "$STATUS"; fi
	"$ADDON/cloudme-test.sh" start < /dev/null || die "cannot start the agent; see $RUN/agent.log"
}

wait_connected() {
	i=0
	phase=""
	while [ "$i" -lt "$WAIT_SEC" ]; do
		# status.json is the agent's file: only a plain file is read (never through a link).
		if [ -f "$STATUS" ] && [ ! -L "$STATUS" ]; then
			rc=0
			out=$("$ADDON/cloudme-test-agent" status --platform merlin 2> /dev/null < /dev/null) || rc=$?
			if [ "$rc" = 0 ]; then
				# The agent wrote this, so only plain characters reach the terminal.
				node=$(printf '%s\n' "$out" | sed -n 's/.*"node_id": *"\([^"]*\)".*/\1/p' | tr -cd 'A-Za-z0-9._-')
				forget_token # single use; never keep it on flash
				echo "cloudme-test: connected as node $node"
				return 0
			fi
			phase=$(printf '%s\n' "$out" | sed -n 's/.*"phase": *"\([a-z_]*\)".*/\1/p')
			case "$phase" in
			token_rejected)
				forget_token
				"$ADDON/cloudme-test.sh" stop < /dev/null || true
				die "the install token was rejected (expired or already used); create a new one in the member center and run this installer again"
				;;
			need_token) die "no install token; run this installer again with --token" ;;
			identity_error) die "the agent cannot use $ADDON; see $RUN/agent.log" ;;
			esac
		fi
		sleep 1
		i=$((i + 1))
	done
	echo "cloudme-test: installed, but the agent has not connected yet (last state: ${phase:-unknown}); it keeps trying. See $RUN/agent.log" >&2
	if [ "$HAS_TOKEN" = 1 ]; then
		echo "cloudme-test: the install token is still stored in $CONF. When the agent has connected, run this installer again without --token," >&2
		echo "cloudme-test: or delete the CMT_TOKEN line from that file." >&2
	fi
	return 0
}

uninstall() {
	if [ -x "$ADDON/cloudme-test.sh" ]; then
		"$ADDON/cloudme-test.sh" stop < /dev/null || die "cannot make sure that the agent has stopped, so nothing was removed; restart the router and run this again"
	fi
	remove_hook
	remove "$ADDON"
	remove "$RUN"
	echo "cloudme-test: removed"
}

main() {
	parse_args "$@"
	[ "$(id -u)" = 0 ] || die "run as root (the router's admin account)"
	check_router
	trap cleanup EXIT
	trap 'exit 129' HUP
	trap 'exit 130' INT
	trap 'exit 143' TERM
	if [ "$ACTION" = uninstall ]; then
		tmp=$(mktemp -d)
		uninstall
		return 0
	fi
	detect_arch
	for c in curl sha256sum awk; do command -v "$c" > /dev/null 2>&1 || die "$c is required"; done
	if [ -z "$EXTRA_CA" ]; then
		find_ca || die "no CA certificate bundle found (looked for $CA_ETC, $CA_ROM and $CA_OPT), so the agent could not verify the center's certificate; install one (with Entware: opkg install ca-bundle; ca-certificates alone does not provide the bundle file) or pass the center's CA with --extra-ca"
	fi
	check_paths
	tmp=$(mktemp -d)
	download_agent
	stage_binary
	stop_agent
	mv -f "$ADDON/cloudme-test-agent.new" "$ADDON/cloudme-test-agent"
	write_supervisor
	keep_ca_copy
	configure
	add_hook
	enable_jffs_scripts
	start_agent
	echo "cloudme-test: installed $VERSION, waiting for the agent to connect..."
	wait_connected
}
{ main "$@"; }
