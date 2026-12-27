#!/bin/sh
# Cloud.me Test agent installer for Linux with systemd. Published as
# https://www.cloud.me/dl/install.sh:
#
#   curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token XXX
#
# It installs the current stable build for this CPU that /dl/agent/stable.txt
# lists (size and sha256 are checked), a dedicated user and a systemd unit, then
# waits until the agent has reached the center. The one-time install token is
# written to /etc/cloudme-test/agent.conf and deleted again once the agent has
# connected (or the center has rejected it); if the agent has not connected when the
# installer stops waiting, the token stays there and the installer says how to
# remove it. Later upgrades are done by the agent itself (signed). Not for machines
# that installed the deb or rpm package: manage those with apt, dnf or yum.
#
# Usage: install.sh [--token T | --token-file FILE] [--base-url URL] [--extra-ca FILE] [--uninstall]
#   --token T        one-time install token from the member center
#   --token-file FILE  the same, from the first line of a file: for a machine with other
#                    users, who can see the arguments of a command while it runs
#   --base-url URL   center and download origin (default: https://www.cloud.me);
#                    for test centers and private deployments only
#   --extra-ca FILE  CA certificate of such a center: trusted for the downloads
#                    here (instead of the system CAs) and installed for the agent
#   --uninstall      stop the agent and delete every file and the user it created
# Exit status: 0 done (also when the agent is installed but has not connected
# yet), 1 failed, 2 bad usage. CMT_INSTALL_WAIT_SEC (default 60) is how many
# seconds to wait for the agent to connect, CMT_INSTALL_STALL_SEC (default 60) after how many
# seconds a download that stands still is given up.
#
# The script is a set of functions and one last call, in braces, so a download that
# stops early (curl | sh) runs nothing: a cut inside the braces is a syntax error.
set -eu
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 022

DEFAULT_BASE=https://www.cloud.me
BASE=$DEFAULT_BASE
TOKEN=""
TOKEN_FILE=""
EXTRA_CA=""
ACTION=install
WAIT_SEC=${CMT_INSTALL_WAIT_SEC:-60}
STALL_SEC=${CMT_INSTALL_STALL_SEC:-60}
# The largest files that are downloaded: the list (4 KB) and the program (about 11 MB).
MAX_LIST=65536
MAX_AGENT=104857600
BINDIR=/usr/local/bin
SERVICE=cloudme-test.service
UNIT=/etc/systemd/system/$SERVICE
# The owner's settings: root:cloudme-test 0750, which the agent reads and can not change.
CONF_DIR=/etc/cloudme-test
CONF=$CONF_DIR/agent.conf
CA_FILE=$CONF_DIR/extra-ca.pem
# What the agent writes: its identity, state and upgrades (the unit's StateDirectory).
STATE_DIR=/var/lib/cloudme-test
RUN_STATUS=/run/cloudme-test/status.json
# The staging directories of configure (one per run) hold the settings with the token.
STAGE_PREFIX=/etc/.cloudme-test-install
tmp=""
stage=""
HAS_TOKEN=0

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
  --uninstall      stop the agent and delete every file and the user it created
EOF
}
cleanup() {
	if [ -n "$tmp" ]; then rm -rf "$tmp"; fi
	if [ -n "$stage" ]; then rm -rf "$stage"; fi
	rm -f "$BINDIR/cloudme-test-agent.new" "$UNIT.new"
	return 0
}

# read_token_file FILE: the token from the first line of a file. The arguments of a command can be
# read by every user of the machine in the process list, a file of mode 0600 can not.
read_token_file() {
	{ [ -f "$1" ] && [ -r "$1" ]; } || bad_usage "--token-file: no such file: $1"
	case "$(ls -ldL -- "$1" 2>/dev/null)" in
	???????r*) echo "cloudme-test: warning: every user of this machine can read $1; delete it when the installation is done" >&2 ;;
	esac
	TOKEN=$(sed -n '1{s/^[[:space:]]*//;s/[[:space:]]*$//;p;}' < "$1")
	[ -n "$TOKEN" ] || bad_usage "--token-file: no token in the first line of $1"
}

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--token)
			[ $# -ge 2 ] || bad_usage "--token needs a value"
			TOKEN=$2; shift 2 ;;
		--token-file)
			[ $# -ge 2 ] || bad_usage "--token-file needs a value"
			TOKEN_FILE=$2; shift 2 ;;
		--base-url)
			[ $# -ge 2 ] || bad_usage "--base-url needs a value"
			BASE=$2; shift 2 ;;
		--extra-ca)
			[ $# -ge 2 ] || bad_usage "--extra-ca needs a value"
			EXTRA_CA=$2; shift 2 ;;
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
	case "$WAIT_SEC" in "" | *[!0-9]*) WAIT_SEC=60 ;; esac
	case "$STALL_SEC" in "" | *[!0-9]*) STALL_SEC=60 ;; esac
	if [ -n "$TOKEN_FILE" ]; then
		[ -z "$TOKEN" ] || bad_usage "--token and --token-file: use one of them"
		read_token_file "$TOKEN_FILE"
	fi
	if [ -n "$TOKEN" ]; then
		# The token goes into agent.conf: one line, no quoting surprises.
		case "$TOKEN" in
		*[[:space:]]* | *[[:cntrl:]]* | *\"* | *\'*) bad_usage "the token has characters that are not allowed" ;;
		esac
	fi
	if [ -n "$EXTRA_CA" ]; then
		{ [ -f "$EXTRA_CA" ] && [ -r "$EXTRA_CA" ]; } || bad_usage "--extra-ca: no such file: $EXTRA_CA"
		grep -q 'BEGIN CERTIFICATE' "$EXTRA_CA" || bad_usage "--extra-ca: no PEM certificate in $EXTRA_CA"
	fi
	DL=$BASE/dl
}

have_systemd() { command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; }

# The deb and the rpm own the same service, user and directories: never both.
# A deb that was removed but not purged (dpkg state "config-files") is not installed.
refuse_if_packaged() {
	if command -v dpkg-query >/dev/null 2>&1; then
		# shellcheck disable=SC2016 # dpkg-query's own format string
		state=$(dpkg-query -W -f='${Status}' cloudme-test-agent 2>/dev/null | awk '{ print $3 }')
		case "$state" in
		"" | not-installed | config-files) ;;
		*) die "the deb package cloudme-test-agent is installed; manage it with apt, not with this script" ;;
		esac
	fi
	if command -v rpm >/dev/null 2>&1 && rpm -q cloudme-test-agent >/dev/null 2>&1; then
		die "the rpm package cloudme-test-agent is installed; manage it with dnf or yum, not with this script"
	fi
}

uninstall() {
	if have_systemd; then systemctl disable --now "$SERVICE" >/dev/null 2>&1 || true; fi
	rm -f "$UNIT" "$UNIT.new" "$BINDIR/cloudme-test-agent" "$BINDIR/cloudme-test-agent.new"
	if have_systemd; then systemctl daemon-reload >/dev/null 2>&1 || true; fi
	# No trailing slash: a link in place of a directory is removed, not followed.
	rm -rf "$CONF_DIR" "$STATE_DIR" /run/cloudme-test
	# A run that was killed (SIGKILL: no cleanup) can leave its staging directory, with the
	# token in it. They are in /etc, so only root made them.
	for d in "$STAGE_PREFIX".*; do
		if [ -d "$d" ] && [ ! -L "$d" ]; then rm -rf -- "$d"; fi
	done
	if getent passwd cloudme-test >/dev/null; then userdel cloudme-test >/dev/null 2>&1 || true; fi
	if getent group cloudme-test >/dev/null; then groupdel cloudme-test >/dev/null 2>&1 || true; fi
	echo "cloudme-test: removed"
}

# Canonical architecture names (proto.Arch) of the server builds.
detect_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	armv7* | armv8l) ARCH=armv7 ;;
	armv6*) ARCH=armv6 ;;
	riscv64) ARCH=riscv64 ;;
	i386 | i686) ARCH=386 ;;
	*) die "unsupported CPU $(uname -m); OpenWrt and Merlin routers have their own installers" ;;
	esac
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
		set --
		if [ -n "$EXTRA_CA" ]; then set -- --cacert "$EXTRA_CA"; fi
		curl -fsS "$@" --proto '=https' --connect-timeout 20 --speed-limit 1000 --speed-time "$STALL_SEC" \
			--retry 3 --retry-max-time 600 --max-filesize "$max" -w '%{http_code}' -o "$file" "$url" </dev/null
	) || return 1
	[ "$code" = 200 ]
}

# download_agent leaves the verified build in $tmp/agent and its version in $VERSION. Every
# field of stable.txt is checked before it is used: the version reaches the terminal (only
# plain characters), the line is split without file name expansion (set -f) and must have
# exactly three fields, the checksum is 64 hex digits and the size a number.
download_agent() {
	tmp=$(mktemp -d)
	fetch "$DL/agent/stable.txt" "$tmp/stable.txt" "$MAX_LIST" || die "download failed: $DL/agent/stable.txt"
	VERSION=$(awk '$1 == "version" { print $2; exit }' "$tmp/stable.txt" | tr -cd 'A-Za-z0-9._-')
	entry=$(awk -v a="$ARCH" '$1 == "linux" && $2 == a { print $3, $4, $5, $6; exit }' "$tmp/stable.txt")
	{ [ -n "$VERSION" ] && [ -n "$entry" ]; } || die "no stable linux build for $ARCH in $DL/agent/stable.txt"
	set -f
	# shellcheck disable=SC2086 # three words: sha256 size url
	set -- $entry
	set +f
	[ $# = 3 ] || die "malformed line for $ARCH in $DL/agent/stable.txt"
	want_sha=$1
	want_size=$2
	url=$3
	case "$want_sha" in *[!0-9a-f]*) die "malformed checksum for $ARCH in $DL/agent/stable.txt" ;; esac
	[ "${#want_sha}" = 64 ] || die "malformed checksum for $ARCH in $DL/agent/stable.txt"
	case "$want_size" in "" | *[!0-9]* | ??????????*) die "malformed size for $ARCH in $DL/agent/stable.txt" ;; esac
	[ "$want_size" -le "$MAX_AGENT" ] || die "malformed size for $ARCH in $DL/agent/stable.txt"
	# Nothing is downloaded from outside <base>/dl/, and from there only a plain file.
	case "$url" in
	*..* | *\?* | *\#*) die "unexpected download URL $url (not a plain file under $DL/)" ;;
	"$DL/"?*) ;;
	*) die "unexpected download URL $url (not under $DL/)" ;;
	esac
	echo "cloudme-test: downloading $VERSION for $ARCH"
	fetch "$url" "$tmp/agent" "$want_size" || die "download failed: $url"
	[ "$(wc -c < "$tmp/agent" | tr -d ' ')" = "$want_size" ] || die "size mismatch for the $ARCH binary"
	[ "$(sha256sum "$tmp/agent" | cut -d' ' -f1)" = "$want_sha" ] || die "checksum mismatch for the $ARCH binary"
}

ensure_user() {
	getent group cloudme-test >/dev/null || groupadd --system cloudme-test
	if ! getent passwd cloudme-test >/dev/null; then
		nologin=$(command -v nologin || echo /bin/false)
		useradd --system --gid cloudme-test --home-dir /var/lib/cloudme-test --no-create-home \
			--shell "$nologin" --comment "Cloud.me Test agent" cloudme-test
	fi
}

# stage_binary puts the build next to its final place and runs it once, so that a
# build that does not run here (wrong CPU, noexec file system) is found before anything
# is stopped or replaced.
stage_binary() {
	install -d -m 0755 "$BINDIR"
	install -m 0755 "$tmp/agent" "$BINDIR/cloudme-test-agent.new"
	if ! "$BINDIR/cloudme-test-agent.new" --version >/dev/null 2>&1 </dev/null; then
		rm -f "$BINDIR/cloudme-test-agent.new"
		die "the downloaded binary does not run on this machine"
	fi
}

stop_service() {
	systemctl stop "$SERVICE" >/dev/null 2>&1 || true
	if systemctl is-active --quiet "$SERVICE"; then
		die "cannot stop the running agent; stop it with: systemctl stop cloudme-test"
	fi
}

# write_unit writes the systemd unit with ExecStart in $BINDIR. The text between
# the CMT_UNIT markers is agent/packaging/linux/cloudme-test.service verbatim
# (checked by agent/packaging/test/check-embedded.sh).
write_unit() {
	sed "s|^ExecStart=/usr/bin/cloudme-test-agent |ExecStart=$BINDIR/cloudme-test-agent |" > "$UNIT.new" <<'CMT_UNIT'
[Unit]
Description=Cloud.me Test measurement agent
Documentation=https://www.cloud.me/docs/
Wants=network-online.target
After=network-online.target time-sync.target
# The agent exits on purpose (75 after an upgrade or a rollback) and is restarted
# by this unit: no start-rate limit may ever keep it down.
StartLimitIntervalSec=0

[Service]
Type=simple
User=cloudme-test
Group=cloudme-test
ExecStart=/usr/bin/cloudme-test-agent run --platform linux
# Any exit restarts the agent; exit 75 means "restart me" after an upgrade or rollback.
# No Environment= here: the agent sets CMT_LAUNCHED itself when it starts an
# upgraded binary, and an inherited one would stop it from doing so.
Restart=always
RestartSec=5
AmbientCapabilities=CAP_NET_RAW
CapabilityBoundingSet=CAP_NET_RAW
NoNewPrivileges=yes
# /var/lib/cloudme-test holds the state and, in bin/, the self-updated binaries
# the agent starts: it must stay a file system that allows exec. /run/cloudme-test
# holds status.json.
StateDirectory=cloudme-test
StateDirectoryMode=0700
RuntimeDirectory=cloudme-test
RuntimeDirectoryMode=0755
# identity.json is in /var/lib/cloudme-test too. /etc/cloudme-test (agent.conf,
# extra-ca.pem) is root's, root:cloudme-test 0750: the agent reads its settings
# there and can change none of them (nor anything else in /etc: ProtectSystem).
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictNamespaces=yes
LockPersonality=yes
SystemCallArchitectures=native
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
CMT_UNIT
	if ! grep -q "^ExecStart=$BINDIR/cloudme-test-agent run " "$UNIT.new"; then
		rm -f "$UNIT.new"
		die "internal error: the unit text has no ExecStart line to adapt"
	fi
	chmod 0644 "$UNIT.new"
	mv -f "$UNIT.new" "$UNIT"
}

# default_conf prints the default settings. The text between the CMT_CONF markers is
# agent/packaging/linux/agent.conf verbatim (checked by check-embedded.sh).
default_conf() {
	cat <<'CMT_CONF'
# Cloud.me Test agent settings (KEY=VALUE). Environment variables with the same
# names override this file. After editing: systemctl restart cloudme-test
#
# One-time install token from the member center ("Contribute a node"):
#CMT_TOKEN=
# Owner limits; the stricter of these and the member-center limits applies.
#CMT_MAX_CONCURRENCY=0
#CMT_TRAFFIC_DAY_MB=0
#CMT_TRAFFIC_MONTH_MB=0
#CMT_ALLOWED_KINDS=http,ping,tcping,dns,trace,mtr,ping_stream,tcping_stream,pollution_probe,doh,dot,doq,tls
#CMT_ACTIVE_HOURS=08:00-23:00
#CMT_TZ_OFFSET=+0800
#CMT_LOG_LEVEL=info
CMT_CONF
}

# /etc/cloudme-test is root's (root:cloudme-test 0750): the agent reads agent.conf and
# extra-ca.pem there and can change nothing in it; what it writes is in $STATE_DIR. The
# files are built in $stage (in /etc, which only root can write, on the same file system)
# and renamed into place, so that no file is ever half written and a link someone put in
# the place of one is replaced, not followed (an existing path that is not a regular file
# is removed first).

check_conf_dir() {
	if [ -L "$CONF_DIR" ]; then
		die "$CONF_DIR is a symbolic link; remove it (or move its contents to a real directory) and run the installer again"
	fi
	if [ -e "$CONF_DIR" ] && [ ! -d "$CONF_DIR" ]; then die "$CONF_DIR exists and is not a directory"; fi
}

# replace_file STAGED DEST renames STAGED over DEST (a path in $CONF_DIR).
replace_file() {
	if [ -L "$2" ] || { [ -e "$2" ] && [ ! -f "$2" ]; }; then rm -rf -- "$2"; fi
	mv -fT -- "$1" "$2"
}

# conf_unset FILE KEY / conf_set FILE KEY VALUE edit a settings file in $stage. The
# agent trims blanks around keys, so those are matched too; the last assignment wins.
conf_unset() {
	grep -v "^[[:space:]]*$2[[:space:]]*=" "$1" > "$1.next" || true
	mv -f "$1.next" "$1"
}
conf_set() {
	conf_unset "$1" "$2"
	printf '%s=%s\n' "$2" "$3" >> "$1"
}

# conf_seed FILE: the current settings if agent.conf is a regular file, else the defaults.
conf_seed() {
	if [ -f "$CONF" ] && [ ! -L "$CONF" ]; then
		cat < "$CONF" > "$1"
		if [ -n "$(tail -c 1 "$1")" ]; then echo >> "$1"; fi
	else
		if [ -e "$CONF" ] || [ -L "$CONF" ]; then
			echo "cloudme-test: $CONF is not a regular file; replacing it with the default settings" >&2
		fi
		default_conf > "$1"
	fi
}

# conf_render FILE WITH_TOKEN writes the settings this run wants to FILE: the seed, the
# center and CA settings, and the install token (1) or no token at all (0).
conf_render() {
	cp "$stage/seed" "$1"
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
	chown root:cloudme-test "$1"
	chmod 0640 "$1"
}

configure() {
	stage=$(mktemp -d "$STAGE_PREFIX.XXXXXX")
	check_conf_dir
	install -d -o root -g cloudme-test -m 0750 "$CONF_DIR"
	conf_seed "$stage/seed"
	conf_render "$stage/install.conf" 1
	conf_render "$stage/final.conf" 0
	if [ -n "$EXTRA_CA" ]; then
		install -o root -g cloudme-test -m 0640 -- "$EXTRA_CA" "$stage/extra-ca.pem"
		replace_file "$stage/extra-ca.pem" "$CA_FILE"
	fi
	# Whether there is a token to forget later: the given one, or one left by an earlier run.
	if grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$stage/install.conf"; then HAS_TOKEN=1; fi
	replace_file "$stage/install.conf" "$CONF"
}

# forget_token removes the install token from agent.conf (it is single-use). The file is
# the one built before the agent started, not a re-read of what is on disk now.
forget_token() {
	[ "$HAS_TOKEN" = 1 ] || return 0
	if ! replace_file "$stage/final.conf" "$CONF"; then
		echo "cloudme-test: warning: could not remove the install token from $CONF" >&2
	fi
}

start_service() {
	# A status file from an earlier instance must not be taken for this one's.
	rm -rf -- "$RUN_STATUS"
	systemctl daemon-reload
	out=$(systemctl enable "$SERVICE" 2>&1) || die "cannot enable the service: $out"
	systemctl start "$SERVICE" || die "cannot start the service; see: systemctl status cloudme-test"
}

# agent_status runs `cloudme-test-agent status` (exit status 0 connected, 3 not
# connected, 4 no usable status file) on a copy of the agent's status file. The agent
# owns the directory of that file and could put a FIFO there (opening it would block),
# a link (root would open what it points to: /dev/zero without end, or a device such as
# /dev/watchdog) or a hard link, at any moment, also between a check and the open. So it
# is read only when it is a plain file with one name, in one open that does not follow a
# link and does not block (dd iflag=nofollow,nonblock), only its first 64 KiB, cut off
# after 3 seconds. The copy is in $tmp, which only root can enter.
agent_status() {
	mkdir -p "$tmp/status"
	rm -f "$tmp/status/status.json"
	if [ -f "$RUN_STATUS" ] && [ ! -L "$RUN_STATUS" ] && [ "$(stat -c %h -- "$RUN_STATUS" 2>/dev/null)" = 1 ]; then
		timeout 3 dd if="$RUN_STATUS" of="$tmp/status/status.json" bs=65536 count=1 iflag=nofollow,nonblock status=none 2>/dev/null || true
	fi
	"$BINDIR/cloudme-test-agent" status --platform linux --run-dir "$tmp/status" 2>/dev/null </dev/null
}

wait_connected() {
	i=0
	while [ "$i" -lt "$WAIT_SEC" ]; do
		rc=0
		out=$(agent_status) || rc=$?
		if [ "$rc" = 0 ]; then
			# The agent wrote this, so only plain characters reach the terminal.
			node=$(printf '%s\n' "$out" | sed -n 's/.*"node_id": *"\([^"]*\)".*/\1/p' | tr -cd 'A-Za-z0-9._-')
			forget_token # single-use; never keep it on disk
			echo "cloudme-test: connected as node $node"
			return 0
		fi
		case "$out" in
		*'"phase": "token_rejected"'*)
			systemctl disable --now "$SERVICE" >/dev/null 2>&1 || true
			replace_file "$stage/final.conf" "$CONF" || true
			die "the install token was rejected (expired or already used); create a new one in the member center and run this installer again"
			;;
		*'"phase": "need_token"'*) die "no install token; run this installer again with --token" ;;
		*'"phase": "identity_error"'*) die "the agent cannot use $STATE_DIR; see: journalctl -u cloudme-test" ;;
		esac
		sleep 1
		i=$((i + 1))
	done
	echo "cloudme-test: installed, but the agent has not connected yet; it keeps trying. See: journalctl -u cloudme-test" >&2
	if [ "$HAS_TOKEN" = 1 ]; then
		echo "cloudme-test: the install token is still stored in $CONF. When the agent has connected, run this installer again without --token," >&2
		echo "cloudme-test: or delete the CMT_TOKEN line from that file." >&2
	fi
	return 0
}

main() {
	parse_args "$@"
	[ "$(id -u)" = 0 ] || die "run as root, for example: sudo sh install.sh --token <token>"
	if [ "$ACTION" = uninstall ]; then
		refuse_if_packaged
		uninstall
		return 0
	fi
	have_systemd || die "systemd is required; use the Docker image instead"
	refuse_if_packaged
	check_conf_dir
	detect_arch
	for c in curl sha256sum awk useradd timeout dd stat; do command -v "$c" >/dev/null 2>&1 || die "$c is required"; done
	trap cleanup EXIT
	trap 'exit 129' HUP
	trap 'exit 130' INT
	trap 'exit 143' TERM
	download_agent
	ensure_user
	stage_binary
	stop_service
	mv -f "$BINDIR/cloudme-test-agent.new" "$BINDIR/cloudme-test-agent"
	write_unit
	configure
	start_service
	echo "cloudme-test: installed $VERSION, waiting for the agent to connect..."
	wait_connected
}
{ main "$@"; }
