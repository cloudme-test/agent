#!/bin/sh
# Cloud.me Test agent installer for macOS 13 or later (Apple silicon and Intel). Published as
# https://www.cloud.me/dl/macos/install.sh:
#
#   curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token XXX
#
# It installs the current stable build for this Mac that /dl/agent/stable-macos.txt lists (size
# and sha256 are checked), a hidden account without a login and a LaunchDaemon, then waits until
# the agent has reached the center. Only this script runs as root: the agent runs as its own
# account from the first start on. The one-time install token is written to
# /Library/cloudme-test/etc/agent.conf and deleted again once the agent has connected (or the
# center has rejected it); if the agent has not connected when the installer stops waiting,
# the token stays there and the installer says how to remove it. Later upgrades are done by
# the agent itself (signed). Running the script again repairs an installation and keeps the
# node's identity and settings.
#
# Usage: install.sh [--token T | --token-file FILE] [--real-line | --no-real-line] [--base-url URL] [--extra-ca FILE] [--uninstall]
#   --token T        one-time install token from the member center
#   --token-file FILE  the same, from the first line of a file: for a Mac with other users,
#                    who can see the arguments of a command while it runs
#   --real-line      the node uses the Mac's own line and public address also while a VPN app is on.
#                    It stays offline where the VPN lets nothing past it (a kill switch, OpenVPN),
#                    and gains nothing with a VPN in the router. Not for a VPN of an employer or a
#                    school: on a Mac that an organisation manages it is refused. Stays on when the
#                    script runs again
#   --no-real-line   turns that off again
#   --base-url URL   center and download origin (default: https://www.cloud.me);
#                    for test centers and private deployments only
#   --extra-ca FILE  CA certificate of such a center: trusted for the downloads here and
#                    installed for the agent
#   --uninstall      stop the agent and delete every file, the account and the group it created
# Exit status: 0 done (also when the agent is installed but has not connected yet), 1 failed,
# 2 bad usage. CMT_INSTALL_WAIT_SEC (default 60, with the real line 90) is how many seconds to wait
# for the agent to connect, CMT_INSTALL_STALL_SEC (default 60) after how many seconds a download
# that brings nothing is given up.
#
# What it makes:
#   /Library/LaunchDaemons/me.cloud.test-agent.plist   the service
#   /Library/cloudme-test/bin      the program (root's)
#   /Library/cloudme-test/etc      the settings (root's; the agent can read them)
#   /Library/cloudme-test/run      status.json (the agent's)
#   /private/var/db/cloudme-test   identity, counters, upgrades (the agent's, for it alone)
#   /private/var/log/cloudme-test  its log, which it keeps small itself
#   the account and the group _cloudmetest
# It changes no setting of the Mac: when the Mac would go to sleep by itself, it says so.
#
# The script is a set of functions and one last call, in braces, so a download that stops
# early (curl | sh) runs nothing: a cut inside the braces is a syntax error.
set -eu
# Only the system's own directories: an administrator's account can write /usr/local/bin.
PATH=/usr/bin:/bin:/usr/sbin:/sbin
LC_ALL=C
export PATH LC_ALL
umask 022

DEFAULT_BASE=https://www.cloud.me
BASE=$DEFAULT_BASE
TOKEN=""
TOKEN_FILE=""
EXTRA_CA=""
ACTION=install
WAIT_SEC=${CMT_INSTALL_WAIT_SEC:-}
STALL_SEC=${CMT_INSTALL_STALL_SEC:-60}
MIN_MACOS=13
MIN_FREE_MB=200
# The largest files that are downloaded: the list and the program (about 11 MB).
MAX_LIST=65536
MAX_AGENT=104857600
ACCOUNT=_cloudmetest
LABEL=me.cloud.test-agent
PLIST=/Library/LaunchDaemons/$LABEL.plist
PREFIX=/Library/cloudme-test
BINDIR=$PREFIX/bin
AGENT=$BINDIR/cloudme-test-agent
# The owner's settings: root:_cloudmetest 0750, which the agent reads and can not change.
CONF_DIR=$PREFIX/etc
CONF=$CONF_DIR/agent.conf
CA_FILE=$CONF_DIR/extra-ca.pem
RUN_DIR=$PREFIX/run
RUN_STATUS=$RUN_DIR/status.json
# What the agent writes: its identity, state and upgrades.
STATE_DIR=/private/var/db/cloudme-test
LOG_DIR=/private/var/log/cloudme-test
LOG=$LOG_DIR/agent.log
# The staging directory (one per run, only root can enter it) holds the settings with the token.
STAGE_PREFIX=$PREFIX/.install
SETTINGS_LOGIN='System Settings > General > Login Items'
# What to do when macOS protects its accounts from us. Terminal asks its user; a session over
# ssh is refused without a question.
ADMIN_HINT="In Terminal on this Mac, answer the question whether Terminal may administer your computer with Allow, and run this again. Over ssh macOS does not ask: use Terminal on the Mac itself, or first turn on System Settings > General > Sharing > Remote Login > Allow full disk access for remote users"
tmp=""
stage=""
HAS_TOKEN=0
EXPOSED=0
# The real line: what this run was asked for ("" nothing, on, off), what was set before, what is now.
LINE_ASKED=""
LINE_BEFORE=""
LINE=""
MANAGED=0
old_uid=""
VERSION=""
ARCH=""
DL=""

# printf, not echo: the sh of macOS expands backslashes in what echo prints.
say() { printf 'cloudme-test: %s\n' "$*"; }
warn() { say "$@" >&2; }
SAID=0
die() { SAID=1; warn "$@"; exit 1; }
bad_usage() {
	warn "$@"
	echo "usage: install.sh [--token T | --token-file FILE] [--real-line | --no-real-line] [--base-url URL] [--extra-ca FILE] [--uninstall]" >&2
	exit 2
}
usage() {
	cat <<'EOT'
usage: install.sh [--token T | --token-file FILE] [--real-line | --no-real-line] [--base-url URL] [--extra-ca FILE] [--uninstall]
  --token T        one-time install token from the member center
  --token-file FILE  the token from a file (other users can see the arguments of a command)
  --real-line      use the Mac's own line also while a VPN app is on
                   (not with a VPN of your employer or school)
  --no-real-line   turn that off again
  --base-url URL   center and download origin (default: https://www.cloud.me);
                   for test centers and private deployments only
  --extra-ca FILE  CA certificate of such a center
  --uninstall      stop the agent and delete every file, the account and the group it created
EOT
}
# put_back DIR: a run ended while the only copy of the node's identity was in its staging directory
# DIR (settle_dirs): the old state directory goes back to its place, as root's, and the next run
# repairs it. PUT_BACK says whether that was so.
put_back() {
	PUT_BACK=0
	if [ ! -d "$1/old-state" ] || [ -L "$1/old-state" ]; then return 0; fi
	if [ -e "$STATE_DIR" ] || [ -L "$STATE_DIR" ]; then return 0; fi
	{ chown root:wheel "$1/old-state" && chmod 0700 "$1/old-state" && mv -- "$1/old-state" "$STATE_DIR"; } || return 1
	PUT_BACK=1
}
cleanup() {
	rc=$?
	PUT_BACK=0
	if [ -n "$stage" ] && put_back "$stage"; then rm -rf -- "$stage"; fi
	if [ -n "$tmp" ]; then rm -rf -- "$tmp"; fi
	rm -f -- "$AGENT.new" "$PLIST.new"
	# No command that fails may end the run without a word.
	if [ "$rc" != 0 ] && [ "$SAID" = 0 ]; then warn "the installer ended early (exit status $rc). Run it again: it repairs what is missing and keeps the node" || true; fi
	if [ "$PUT_BACK" = 1 ]; then warn "the repair of $STATE_DIR was interrupted; the node's identity is kept. Run this installer again" || true; fi
	return 0
}

# read_token_file FILE: the token from the first line of a file. The arguments of a command can be
# read by every user of the Mac in the process list, a file of mode 0600 can not.
read_token_file() {
	{ [ -f "$1" ] && [ -r "$1" ]; } || bad_usage "--token-file: no such file: $1"
	case "$(ls -ldL -- "$1" 2>/dev/null)" in
	????r* | ???????r*) # the group too: every ordinary user of a Mac is in the same one, staff
		warn "warning: other users of this Mac may read $1 (mode 0600 is for you alone); delete it when the installation is done" ;;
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
		--real-line)
			[ "$LINE_ASKED" != off ] || bad_usage "--real-line and --no-real-line: use one of them"
			LINE_ASKED=on; shift ;;
		--no-real-line)
			[ "$LINE_ASKED" != on ] || bad_usage "--real-line and --no-real-line: use one of them"
			LINE_ASKED=off; shift ;;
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
	case "$WAIT_SEC" in *[!0-9]*) WAIT_SEC="" ;; esac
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

check_macos() {
	[ "$(uname -s)" = Darwin ] || die "this installer is for macOS; the one for Linux is $DEFAULT_BASE/dl/install.sh"
	v=$(sw_vers -productVersion 2>/dev/null | tr -cd '0-9.')
	major=${v%%.*}
	[ -n "$major" ] || die "cannot tell the version of macOS (sw_vers)"
	[ "$major" -ge "$MIN_MACOS" ] || die "macOS $v is too old; the agent needs macOS $MIN_MACOS or later"
}

# Canonical architecture names (proto.Arch). uname says x86_64 on Apple silicon too when the
# shell runs under Rosetta; hw.optional.arm64 names the chip itself.
detect_arch() {
	if [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]; then ARCH=arm64; return 0; fi
	case "$(uname -m)" in
	arm64) ARCH=arm64 ;;
	x86_64) ARCH=amd64 ;;
	*) die "unsupported CPU $(uname -m)" ;;
	esac
}

# Room for the program, two upgrades of it and the logs, with some to spare.
check_disk() {
	free=$(df -Pk /Library 2>/dev/null | awk 'NR == 2 { print int($4 / 1024) }')
	case "$free" in "" | *[!0-9]*) return 0 ;; esac
	[ "$free" -ge "$MIN_FREE_MB" ] || die "only $free MB are free on this Mac's disk; the agent needs $MIN_FREE_MB MB"
}

# A link or a file in place of a directory of ours is refused before anything is changed.
check_paths() {
	for d in "$PREFIX" "$BINDIR" "$CONF_DIR" "$RUN_DIR" "$STATE_DIR" "$LOG_DIR"; do
		if [ -L "$d" ]; then die "$d is a symbolic link; remove it (or move its contents to a real directory) and run the installer again"; fi
		if [ -e "$d" ] && [ ! -d "$d" ]; then die "$d exists and is not a directory"; fi
	done
}

# --- the real line ----------------------------------------------------------------------
# line_setting prints CMT_REAL_LINE of the settings there are: 1, the name of an interface, or
# nothing when the option is off (no such line, 0, empty). The last assignment counts.
line_setting() {
	if [ ! -f "$CONF" ] || [ -L "$CONF" ]; then return 0; fi
	sed -n 's/^[[:space:]]*CMT_REAL_LINE[[:space:]]*=[[:space:]]*//p' "$CONF" | tail -n 1 | tr -cd 'A-Za-z0-9._-' | sed 's/^0$//'
}

# managed: an organisation manages this Mac. Its VPN is not the owner's to go around. When macOS
# gives no clear answer the Mac counts as managed.
managed() {
	enrolled=$(profiles status -type enrollment 2>/dev/null </dev/null) || return 0
	case "$enrolled" in *"Enrolled via DEP: No"*"MDM enrollment: No"*) return 1 ;; esac
	return 0
}

# check_line decides what the setting will be, before anything is changed.
check_line() {
	LINE_BEFORE=$(line_setting)
	LINE=$LINE_BEFORE
	case "$LINE_ASKED" in
	on) if [ -z "$LINE" ]; then LINE=1; fi ;;
	off) LINE="" ;;
	esac
	if [ -n "$LINE" ] && managed; then MANAGED=1; fi
	if [ "$LINE_ASKED" = on ] && [ "$MANAGED" = 1 ]; then
		die "--real-line is not possible here: this Mac is managed by an organisation (or macOS does not say clearly that it is not), and going around its VPN is not the owner's choice. Run the installer without --real-line; nothing was changed"
	fi
}

# check_line_known: a program that does not know the setting would ignore it and measure through
# the VPN without a word. Looked for in the file, which has not run yet.
check_line_known() {
	if [ -z "$LINE" ] || LC_ALL=C grep -qaF CMT_REAL_LINE "$tmp/agent"; then return 0; fi
	if [ "$LINE_ASKED" = on ]; then die "--real-line is not possible with version $VERSION of the node, which does not know it; nothing was changed"; fi
	die "the real line is on here, and version $VERSION of the node does not know it: it would measure through a VPN. Nothing was changed. To install it all the same, run the installer with --no-real-line"
}

# line_notice says what the setting is now, when it is on or this run was asked about it.
line_notice() {
	name=""
	case "$LINE" in "" | 1) ;; *) name=" ($LINE)" ;; esac
	if [ -n "$LINE" ] && [ -n "$LINE_BEFORE" ]; then
		say "real line$name: on, as before; turn it off with --no-real-line"
	elif [ -n "$LINE" ]; then
		say "real line: on; turn it off with --no-real-line"
	elif [ -n "$LINE_BEFORE" ]; then
		say "real line: off; the node uses the Mac's network as it is, a VPN included"
	elif [ "$LINE_ASKED" = off ]; then
		say "real line: off, as before"
	fi
	note=$(status_text real_line_note)
	if [ -n "$LINE" ] && [ -n "$note" ]; then say "real line: $note"; fi
	if [ -n "$LINE" ] && [ "$MANAGED" = 1 ]; then
		warn "this Mac is managed by an organisation now: the node does not go around its VPN. Turn the real line off with --no-real-line"
	elif [ "$LINE_ASKED" = on ] && profiles show -all 2>/dev/null </dev/null | grep -q 'com\.apple\.vpn\.managed'; then
		say "A VPN was set up by a profile. If it belongs to your employer or school, do not use --real-line: run this again with --no-real-line."
	fi
	return 0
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
# field of stable-macos.txt is checked before it is used: the version reaches the terminal (only
# plain characters), the line is split without file name expansion (set -f) and must have
# exactly three fields, the checksum is 64 hex digits and the size a number.
download_agent() {
	list=$DL/agent/stable-macos.txt
	fetch "$list" "$tmp/stable.txt" "$MAX_LIST" || die "cannot get $list (is there a macOS version yet, and is this Mac online?); nothing was changed"
	VERSION=$(awk '$1 == "version" { print $2; exit }' "$tmp/stable.txt" | tr -cd 'A-Za-z0-9._-')
	entry=$(awk -v a="$ARCH" '$1 == "macos" && $2 == a { print $3, $4, $5, $6; exit }' "$tmp/stable.txt")
	[ -n "$VERSION" ] || die "no version in $list; nothing was changed"
	[ -n "$entry" ] || die "there is no macOS version for $ARCH to install at the moment ($list); nothing was changed"
	set -f
	# shellcheck disable=SC2086 # three words: sha256 size url
	set -- $entry
	set +f
	[ $# = 3 ] || die "malformed line for $ARCH in $list"
	want_sha=$1
	want_size=$2
	url=$3
	case "$want_sha" in *[!0-9a-f]*) die "malformed checksum for $ARCH in $list" ;; esac
	[ "${#want_sha}" = 64 ] || die "malformed checksum for $ARCH in $list"
	case "$want_size" in "" | *[!0-9]* | ??????????*) die "malformed size for $ARCH in $list" ;; esac
	[ "$want_size" -le "$MAX_AGENT" ] || die "malformed size for $ARCH in $list"
	# Nothing is downloaded from outside <base>/dl/, and from there only a plain file.
	shown=$(printf '%s' "$url" | tr -cd '[:graph:]')
	case "$url" in
	*..* | *\?* | *\#*) die "unexpected download URL $shown (not a plain file under $DL/)" ;;
	"$DL/"?*) ;;
	*) die "unexpected download URL $shown (not under $DL/)" ;;
	esac
	say "downloading $VERSION for $ARCH"
	fetch "$url" "$tmp/agent" "$want_size" || die "download failed: $shown"
	[ "$(wc -c < "$tmp/agent" | tr -d ' ')" = "$want_size" ] || die "size mismatch for the $ARCH program"
	# shasum: macOS has sha256sum only from version 15 on.
	[ "$(shasum -a 256 < "$tmp/agent" | cut -d' ' -f1)" = "$want_sha" ] || die "checksum mismatch for the $ARCH program"
}

# --- the account ------------------------------------------------------------------------
has_user() { dscl . -read "/Users/$ACCOUNT" RecordName >/dev/null 2>&1; }
has_group() { dscl . -read "/Groups/$ACCOUNT" RecordName >/dev/null 2>&1; }
# ds_value PATH KEY: the value under KEY, nothing when there is none (a value with blanks in it
# is printed on a line of its own, and a key of ours like IsHidden with a prefix).
ds_value() {
	dscl . -read "$1" "$2" 2>/dev/null | tr '\n' ' ' | sed -n "s/^\(dsAttrType[A-Za-z]*:\)\{0,1\}$2: *//p" | sed 's/ *$//'
}
ds_make() {
	out=$(dscl . -create "$@" 2>&1) && return 0
	die "macOS did not let the installer make the account $ACCOUNT ($(printf '%s' "$out" | tr '\n' ' ' | tr -cd '[:print:]')). $ADMIN_HINT"
}
# ds_set PATH KEY VALUE writes a value only where another one is: macOS lets nobody without the
# owner's consent change the id or the home directory of an account that exists, not even to
# the value it has.
ds_set() { [ "$(ds_value "$1" "$2")" = "$3" ] || ds_make "$1" "$2" "$3"; }

no_user_with() { [ -z "$(dscacheutil -q user -a uid "$1" 2>/dev/null)" ]; }
no_group_with() { [ -z "$(dscacheutil -q group -a gid "$1" 2>/dev/null)" ]; }
# free_id prints an id that is neither a user's nor a group's. macOS keeps 450 to 499 for the
# accounts of added services (sysadminctl -roleAccount).
free_id() {
	n=499
	while [ "$n" -ge 450 ]; do
		if no_user_with "$n" && no_group_with "$n"; then
			echo "$n"
			return 0
		fi
		n=$((n - 1))
	done
	return 1
}

# ensure_account makes the account and the group, or completes what an interrupted run left. Both
# have the same number: the one that is there already gives it, if it is free for the other. The
# account comes first: it is what macOS may refuse, and then no group is left behind.
ensure_account() {
	uid=$(ds_value "/Users/$ACCOUNT" UniqueID | tr -cd '0-9')
	gid=$(ds_value "/Groups/$ACCOUNT" PrimaryGroupID | tr -cd '0-9')
	if [ -z "$uid" ] && [ -n "$gid" ] && no_user_with "$gid"; then uid=$gid; fi
	if [ -z "$gid" ] && [ -n "$uid" ] && no_group_with "$uid"; then gid=$uid; fi
	if [ -z "$uid" ] || [ -z "$gid" ]; then
		id=$(free_id) || die "no free id between 450 and 499 for the account $ACCOUNT"
		if [ -z "$gid" ]; then gid=$id; fi
		if [ -z "$uid" ]; then uid=$id; fi
	fi
	g=/Groups/$ACCOUNT
	u=/Users/$ACCOUNT
	has_user || ds_make "$u"
	ds_set "$u" UniqueID "$uid"
	ds_set "$u" PrimaryGroupID "$gid"
	ds_set "$u" RealName "Cloud.me Test agent"
	ds_set "$u" NFSHomeDirectory /var/empty
	ds_set "$u" UserShell /usr/bin/false
	ds_set "$u" IsHidden 1
	ds_set "$u" Password '*'
	has_group || ds_make "$g"
	ds_set "$g" PrimaryGroupID "$gid"
	ds_set "$g" RealName "Cloud.me Test agent"
	ds_set "$g" Password '*'
	# The directory service answers for a new account after a moment.
	i=0
	until [ "$(id -u "$ACCOUNT" 2>/dev/null)" = "$uid" ] && [ "$(id -g "$ACCOUNT" 2>/dev/null)" = "$gid" ]; do
		i=$((i + 1))
		[ "$i" -le 20 ] || die "the account $ACCOUNT was made, but macOS does not know it yet; run the installer again"
		sleep 0.5
	done
}

# as_agent runs a command with the rights of the agent's account.
as_agent() { sudo -n -u "$ACCOUNT" -- "$@" </dev/null; }

# check_identity: the state directory belongs to a number, not to a name. When the account was
# deleted by hand and macOS has given its number to another one, that account could read the
# node's key. Such a key is not used again: the node has to be a new one, with a new token.
check_identity() {
	owner=$(owner_of "$STATE_DIR")
	case "$owner" in "" | 0 | "$(ds_value "/Users/$ACCOUNT" UniqueID | tr -cd '0-9')") return 0 ;; esac
	if no_user_with "$owner"; then return 0; fi
	EXPOSED=1
	[ -n "$TOKEN" ] || die "another account of this Mac (number $owner) has got the number of the deleted account $ACCOUNT and could read this node's key, so the key can not be used again. Remove the node under \"My nodes\" in the member center, get a new install token and run this installer again with --token; nothing was changed"
}

# make_dirs makes what is root's, and the staging directory. What earlier runs that were killed
# have left of theirs goes: it can hold a token. Only a node's identity in it is put back first.
make_dirs() {
	install -d -o root -g wheel -m 0755 "$PREFIX" "$BINDIR"
	install -d -o root -g "$ACCOUNT" -m 0750 "$CONF_DIR"
	for d in "$STAGE_PREFIX".*; do
		if [ ! -d "$d" ] || [ -L "$d" ]; then continue; fi
		put_back "$d" || die "cannot move $d/old-state, which holds the node's identity, back to $STATE_DIR"
		rm -rf -- "$d"
	done
	stage=$(mktemp -d "$STAGE_PREFIX.XXXXXX")
}

# not_ours DIR: something in DIR, or DIR itself, does not belong to the agent's account: it was
# deleted by hand and has another number now, or somebody ran the agent as root.
not_ours() { [ -d "$1" ] && [ -n "$(find -x "$1" ! -user "$uid" 2>/dev/null | head -n 1)" ]; }

# keep_file NAME copies a file of the old state directory ($old, which nobody but root
# can change any more) into the new one: a plain file with one name and of a sensible size.
keep_file() {
	f=$old/$1
	if [ -L "$f" ] || [ ! -f "$f" ]; then return 0; fi
	# shellcheck disable=SC2012 # one known name: the number of its links and its size
	ls -ldn -- "$f" | awk '{ exit !($2 == 1 && $5 <= 65536) }' || return 0
	install -o "$ACCOUNT" -g "$ACCOUNT" -m 0600 -- "$f" "$stage/new-state/$1"
}

# settle_dirs gives the agent its directories, after the service has stopped. Files that are not
# its account's are never given to it where they lie: whoever could write there may have put a
# second name (a hard link) of a file of root's there, and chown would give that file away. So the
# directory is moved to where only root can reach it, the node's identity, its counters and what it
# knows about release keys are copied into a new one, and everything else goes: also bin/, whose
# programs nobody has checked now. The agent runs the one this installer has just put in place and
# upgrades itself again. A run that ends in between puts the directory back (put_back), but never one
# with a key that another account could read: that one has another name.
settle_dirs() {
	if not_ours "$STATE_DIR"; then
		old=$stage/old-state
		if [ "$EXPOSED" = 1 ]; then old=$stage/exposed-state; fi
		mv -- "$STATE_DIR" "$old"
		chown root:wheel "$old"
		chmod 0700 "$old"
		mkdir -m 0700 "$stage/new-state"
		# What the node has learnt about release keys, a withdrawn one above all. It gives no trust:
		# the agent checks it again from its built-in key at every start.
		keep_file release-chain.json
		if [ "$EXPOSED" = 0 ]; then
			keep_file identity.json
			keep_file traffic.json
			say "files in $STATE_DIR did not belong to the agent's account; repaired"
		else
			say "another account could read this node's key; this Mac becomes a new node"
		fi
		chown "$ACCOUNT:$ACCOUNT" "$stage/new-state"
		mv -- "$stage/new-state" "$STATE_DIR"
	fi
	if not_ours "$RUN_DIR"; then mv -- "$RUN_DIR" "$stage/old-run"; fi
	if not_ours "$LOG_DIR"; then mv -- "$LOG_DIR" "$stage/old-log"; fi
	install -d -o "$ACCOUNT" -g "$ACCOUNT" -m 0700 "$STATE_DIR"
	install -d -o "$ACCOUNT" -g "$ACCOUNT" -m 0755 "$RUN_DIR" "$LOG_DIR"
}
# owner_of PATH: the number of its owner (one lstat, nothing followed).
owner_of() {
	l=$(ls -ldn -- "$1" 2>/dev/null) || return 0
	printf '%s\n' "$l" | awk '{ print $3; exit }'
}

# --- the program and the service --------------------------------------------------------
# stage_binary puts the build next to its final place and runs it once, as the agent's account,
# so that a build that does not run here is found before anything is stopped or replaced.
stage_binary() {
	rm -f -- "$AGENT.new"
	install -o root -g wheel -m 0755 "$tmp/agent" "$AGENT.new"
	if ! as_agent "$AGENT.new" --version >/dev/null 2>&1; then
		rm -f -- "$AGENT.new"
		die "the downloaded program does not run on this Mac"
	fi
}

service_loaded() { launchctl print "system/$LABEL" >/dev/null 2>&1; }
# agent_pids: what runs under the agent's account.
agent_pids() { if has_user; then pgrep -U "$ACCOUNT" 2>/dev/null || true; fi; }

# stop_service returns only when launchd has forgotten the service and no process of the
# account is left: a service that is still going away can not be started again.
stop_service() {
	if service_loaded; then launchctl bootout "system/$LABEL" >/dev/null 2>&1 || true; fi
	i=0
	while service_loaded || [ -n "$(agent_pids)" ]; do
		i=$((i + 1))
		if [ "$i" -gt 60 ]; then return 1; fi
		# launchd kills a service that does not stop after 20 seconds; what it did not start is ended here.
		if [ "$i" -gt 50 ] && ! service_loaded; then pkill -KILL -U "$ACCOUNT" 2>/dev/null || true; fi
		sleep 0.5
	done
	return 0
}

# write_plist: the text between the CMT_PLIST markers is
# agent/packaging/macos/me.cloud.test-agent.plist verbatim (checked by
# agent/packaging/test/check-embedded.sh).
write_plist() {
	rm -f -- "$PLIST.new"
	cat > "$PLIST.new" <<'CMT_PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!--
  LaunchDaemon of the Cloud.me Test agent: started at boot, before anybody logs in, as
  its own account, never as root. Any exit restarts it (exit 75 means "restart me" after an
  upgrade or a rollback); launchd leaves at least 10 seconds between two starts.
  There is no EnvironmentVariables here: the agent sets CMT_LAUNCHED itself when it starts an
  upgraded program, and an inherited one would stop it from doing so. There is no
  StandardErrorPath either: the agent writes its log itself and keeps it small, while a file
  that launchd opens grows without a bound.
-->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>me.cloud.test-agent</string>
	<key>ProgramArguments</key>
	<array>
		<string>/Library/cloudme-test/bin/cloudme-test-agent</string>
		<string>run</string>
		<string>--platform</string>
		<string>macos</string>
		<string>--log-file</string>
		<string>/private/var/log/cloudme-test/agent.log</string>
	</array>
	<key>UserName</key>
	<string>_cloudmetest</string>
	<key>GroupName</key>
	<string>_cloudmetest</string>
	<key>WorkingDirectory</key>
	<string>/</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<!-- The timers of a measurement are not put off or bundled with others to save energy. -->
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>LegacyTimers</key>
	<true/>
	<key>SoftResourceLimits</key>
	<dict>
		<key>NumberOfFiles</key>
		<integer>65536</integer>
	</dict>
</dict>
</plist>
CMT_PLIST
	chown root:wheel "$PLIST.new"
	chmod 0644 "$PLIST.new"
	mv -f "$PLIST.new" "$PLIST"
}

# --- the settings -----------------------------------------------------------------------
# default_conf prints the default settings. The text between the CMT_CONF markers is
# agent/packaging/macos/agent.conf verbatim (checked by check-embedded.sh).
default_conf() {
	cat <<'CMT_CONF'
# Cloud.me Test agent settings (KEY=VALUE). Environment variables with the same
# names override this file. After editing: sudo launchctl kickstart -k system/me.cloud.test-agent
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
# 1: measure over the Mac's own line also while a VPN app is on (install.sh --real-line sets it).
# Not with a VPN of your employer or school.
#CMT_REAL_LINE=1
CMT_CONF
}

# The settings directory is root's: the agent reads agent.conf and extra-ca.pem there and can
# change nothing in it. The files are built in $stage (in $PREFIX, which only root can write, on
# the same file system) and renamed into place, so that no file is ever half written and a link
# in the place of one is replaced, not followed.

# replace_file STAGED DEST renames STAGED over DEST (a path in $CONF_DIR).
replace_file() {
	if [ -L "$2" ] || { [ -e "$2" ] && [ ! -f "$2" ]; }; then rm -rf -- "$2"; fi
	mv -f -- "$1" "$2"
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
			warn "$CONF is not a regular file; replacing it with the default settings"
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
	if [ "$LINE" != "$LINE_BEFORE" ]; then
		if [ -n "$LINE" ]; then conf_set "$1" CMT_REAL_LINE "$LINE"; else conf_unset "$1" CMT_REAL_LINE; fi
	fi
	if [ "$2" = 1 ]; then
		if [ -n "$TOKEN" ]; then conf_set "$1" CMT_TOKEN "$TOKEN"; fi
	else
		conf_unset "$1" CMT_TOKEN
	fi
	chown "root:$ACCOUNT" "$1"
	chmod 0640 "$1"
}

configure() {
	conf_seed "$stage/seed"
	conf_render "$stage/install.conf" 1
	conf_render "$stage/final.conf" 0
	if [ -n "$EXTRA_CA" ]; then
		install -o root -g "$ACCOUNT" -m 0640 -- "$EXTRA_CA" "$stage/extra-ca.pem"
		replace_file "$stage/extra-ca.pem" "$CA_FILE"
	elif [ -f "$CA_FILE" ] && [ ! -L "$CA_FILE" ]; then
		# The group may have another number than when the file was put here (the directory is root's).
		chown "root:$ACCOUNT" "$CA_FILE"
		chmod 0640 "$CA_FILE"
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
		warn "warning: could not remove the install token from $CONF"
	fi
}

# --- start and wait ---------------------------------------------------------------------
start_service() {
	# A status file from an earlier instance must not be taken for this one's.
	rm -rf -- "$RUN_STATUS"
	# Somebody may have turned the service off with launchctl disable.
	if launchctl print-disabled system 2>/dev/null | grep -Eq "\"$LABEL\" => (true|disabled)"; then
		launchctl enable "system/$LABEL" || true
	fi
	i=0
	until out=$(launchctl bootstrap system "$PLIST" 2>&1); do
		i=$((i + 1))
		[ "$i" -lt 5 ] || die "macOS does not start the service ($(printf '%s' "$out" | tr -cd '[:print:]')). If cloudme-test-agent is turned off under $SETTINGS_LOGIN, turn it on and run the installer again"
		sleep 1
	done
}

# agent_status runs `cloudme-test-agent status` (exit status 0 connected, 3 not connected, 4 no
# usable status file). The status file lies in a directory of the agent's, so it is read with
# the agent's rights, never with root's: a link there leads to nothing the agent could not read.
agent_status() { as_agent "$AGENT" status --platform macos --run-dir "$RUN_DIR" 2>/dev/null; }

# status_text KEY: the text under KEY in $out, for the terminal: the agent wrote it, so only plain
# characters of a sensible number. The status has one key on each line.
status_text() {
	printf '%s\n' "$out" | sed -n "s/^ *\"$1\": *\"\(.*\)\",\{0,1\}\$/\1/p" | sed 's/\\"/"/g' | tr -cd '[:print:]' | cut -c1-300
}

wait_connected() {
	# A node needs up to a minute to see that a VPN lets nothing past it.
	if [ -z "$WAIT_SEC" ]; then
		WAIT_SEC=60
		if [ -n "$LINE" ]; then WAIT_SEC=90; fi
	fi
	i=0
	out=""
	while [ "$i" -lt "$WAIT_SEC" ]; do
		rc=0
		out=$(agent_status) || rc=$?
		if [ "$rc" = 0 ]; then
			# The agent wrote this, so only plain characters reach the terminal.
			node=$(printf '%s\n' "$out" | sed -n 's/.*"node_id": *"\([^"]*\)".*/\1/p' | tr -cd 'A-Za-z0-9._-')
			forget_token # single-use; never keep it on disk
			say "connected as node $node"
			return 0
		fi
		case "$out" in
		*'"phase": "token_rejected"'*)
			# Without the plist nothing starts at the next boot either.
			stop_service || true
			rm -f -- "$PLIST"
			replace_file "$stage/final.conf" "$CONF" || true
			die "the install token was rejected (expired or already used); create a new one in the member center and run this installer again"
			;;
		*'"phase": "need_token"'*) die "no install token; run this installer again with --token" ;;
		*'"phase": "config_error"'*)
			# The agent waits for the settings to be corrected; waiting longer here does not help.
			why=$(status_text last_error)
			die "installed, but the agent cannot use its settings: ${why:-see $LOG}. Correct $CONF (sudo nano $CONF); the agent notices it by itself"
			;;
		*'"phase": "identity_error"'*) die "the agent cannot use $STATE_DIR; see: $LOG" ;;
		esac
		sleep 1
		i=$((i + 1))
	done
	case "$out" in
	*'"phase": "no_real_line"'*)
		why=$(status_text real_line)
		say "installed. The node stays offline for now, because it may only use the real line: ${why:-unavailable}"
		say "It connects by itself when the VPN lets it out or is off. To use the VPN's way instead, run this again with --no-real-line"
		;;
	*)
		warn "installed, but the agent has not connected yet; it keeps trying. See: $LOG"
		if [ -n "$LINE" ]; then warn "If a VPN app is on, it may let nothing past it: turn it off for the installation, or run this again with --no-real-line"; fi
		;;
	esac
	if [ -z "$(agent_pids)" ]; then
		warn "the service is not running. If cloudme-test-agent is turned off under $SETTINGS_LOGIN, turn it on"
	fi
	if [ "$HAS_TOKEN" = 1 ]; then
		if [ -n "$LINE" ]; then warn "the install token is good for 24 hours after it was made; a new node has to connect once in that time"; fi
		warn "the install token is still stored in $CONF. When the agent has connected, run this installer again without --token,"
		warn "or delete the CMT_TOKEN line from that file."
	fi
	return 0
}

# switched_off: the owner turned the agent off in the settings of macOS. launchd starts it all
# the same when this script asks for it, but not after the next restart of the Mac.
switched_off() {
	sfltool dumpbtm </dev/null 2>/dev/null | awk -v plist="$PLIST" '
		$1 == "Disposition:" { d = $0 }
		$1 == "URL:" && substr($0, length($0) - length(plist) + 1) == plist { off = d ~ /disallowed/ }
		END { exit !off }'
}
switch_notice() {
	if switched_off; then
		warn "note: cloudme-test-agent is turned off under $SETTINGS_LOGIN. It runs now, but macOS will not start it"
		warn "      after the next restart. Turn it on there; this installer can not do that for you."
	fi
	return 0
}

# sleep_notice: a Mac that sleeps is a node that is offline. The setting is the owner's; it is
# only named. pmset lists the settings for each power source, a desktop Mac has only AC Power.
sleep_notice() {
	min=$(pmset -g custom 2>/dev/null | awk '/^AC Power:/ { ac = 1; next } /^[^ \t]/ { ac = 0 } ac && $1 == "sleep" { print $2; exit }')
	case "$min" in "" | 0 | *[!0-9]*) ;; *)
		say "note: this Mac goes to sleep after $min min without use, and the node is offline while it sleeps."
		if pmset -g custom 2>/dev/null | grep -q '^Battery Power:'; then
			say "      To keep it awake on its power adapter: System Settings > Battery > Options >"
			say "      \"Prevent automatic sleeping on power adapter when the display is off\"."
		else
			say "      To keep it awake: System Settings > Energy (Energy Saver on older versions) >"
			say "      \"Prevent automatic sleeping when the display is off\"."
		fi
		say "      This installer does not change it." ;;
	esac
	case "$(fdesetup status 2>/dev/null)" in
	*"FileVault is On"*)
		say "note: FileVault is on, so after a restart the node comes back only when somebody has logged in once." ;;
	esac
	return 0
}

# --- uninstall --------------------------------------------------------------------------
# account_tmp prints the folder for temporary files and caches that macOS made for the account
# (id $old_uid): /private/var/folders/XX/YYYY, in folders only root can write. macOS makes one for
# every account that runs something. With System Integrity Protection on, nobody can delete the
# folder itself, only what is in it.
account_tmp() {
	[ -n "$old_uid" ] || return 0
	find -x /private/var/folders -mindepth 2 -maxdepth 2 -type d -user "$old_uid" 2>/dev/null || true
}

# left_over prints what is still there of everything the installer or the agent made.
left_over() {
	if service_loaded; then echo "the service system/$LABEL"; fi
	for p in "$PLIST" "$PLIST.new" "$PREFIX" "$STATE_DIR" "$LOG_DIR"; do
		if [ -e "$p" ] || [ -L "$p" ]; then echo "$p"; fi
	done
	account_tmp | while IFS= read -r d; do find -x "$d" ! -type d 2>/dev/null || true; done
	if has_user; then echo "the account $ACCOUNT"; fi
	if has_group; then echo "the group $ACCOUNT"; fi
	return 0
}

uninstall() {
	stop_service || die "cannot stop the agent, so nothing was removed; restart the Mac and run this again"
	# No trailing slash: a link in place of a directory is removed, not followed.
	rm -f -- "$PLIST" "$PLIST.new"
	rm -rf -- "$PREFIX" "$STATE_DIR" "$LOG_DIR" || true
	old_uid=$(ds_value "/Users/$ACCOUNT" UniqueID | tr -cd '0-9')
	account_tmp | while IFS= read -r d; do rm -rf -- "$d" 2>/dev/null || true; done
	# The group goes last, and only after the account: an account that stays keeps a group with a name.
	if has_user; then dscl . -delete "/Users/$ACCOUNT" >/dev/null 2>&1 || true; fi
	if ! has_user && has_group; then dscl . -delete "/Groups/$ACCOUNT" >/dev/null 2>&1 || true; fi
	left=$(left_over)
	if [ -n "$left" ]; then
		warn "the agent is stopped, but not everything could be removed. Still there:"
		printf '%s\n' "$left" | sed 's/^/  /' >&2
		if has_user; then
			warn "the account is hidden, nobody can log in with it and nothing uses it any more; macOS did not let this session delete it."
			warn "$ADMIN_HINT"
		fi
		exit 1
	fi
	say "removed: the service, the program, its settings, identity and logs, the account and the group $ACCOUNT"
	kept=$(account_tmp)
	if [ -n "$kept" ]; then
		say "note: macOS keeps, empty, what it had made for the temporary files of the account, and lets nobody delete it:"
		printf '%s\n' "$kept" | sed 's/^/  /'
	fi
}

main() {
	parse_args "$@"
	[ "$(id -u)" = 0 ] || die "run as root, for example: sudo sh install.sh --token <token>"
	check_macos
	if [ "$ACTION" = uninstall ]; then
		uninstall
		return 0
	fi
	detect_arch
	check_disk
	check_paths
	check_identity
	check_line
	trap cleanup EXIT
	trap 'exit 129' HUP
	trap 'exit 130' INT
	trap 'exit 143' TERM
	tmp=$(mktemp -d)
	download_agent
	check_line_known
	ensure_account
	make_dirs
	stage_binary
	stop_service || die "cannot stop the running agent; restart the Mac and run this installer again"
	mv -f "$AGENT.new" "$AGENT"
	settle_dirs
	write_plist
	configure
	start_service
	say "installed $VERSION, waiting for the agent to connect..."
	wait_connected
	line_notice
	switch_notice
	sleep_notice
}
{ main "$@"; }
