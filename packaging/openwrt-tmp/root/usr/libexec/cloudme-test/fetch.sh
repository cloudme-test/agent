#!/bin/sh
# cloudme-test-agent-tmp: keeps the agent binary in RAM (/tmp) on routers whose
# flash is too small to hold it. Which build is fetched:
#   1. the one the agent names in /etc/cloudme-test/pin (VERSION= and SHA256=; the
#      first of each counts), which it writes after a confirmed upgrade, unless that
#      version is older than the stable one, else
#   2. the openwrt build of this CPU in <dl_base>/agent/stable.json.
# Every build is checked against the release signature before it is used: the signed
# manifest of the stable channel (<dl_base>/agent/stable.json) or, for a pinned version,
# that version's own (<dl_base>/agent/<version>/manifest-stable.json, else
# manifest-beta.json) must name it, with the release key of this package
# (/usr/share/cloudme-test/release-ed25519.pub: the key the agent has built in, one per line;
# the package of a key rotation lists the old key as well)
# and usign, the same signature the agent checks before it upgrades itself (version,
# channel, platform, architecture, sha256 and size). The download must then have
# that size (at most 64 MiB) and sha256, and come from a plain URL under <dl_base>/.
# The release key chain (its format is the package comment of agent/keys/chain.go) decides
# which keys those are: every attempt first fetches <dl_base>/keys/release-chain.json and walks
# it from the keys of this package as keys.Walk does: links, each signed by the old key and the
# new one, the first one only to the key this package commits to
# (/usr/share/cloudme-test/release-ed25519-next.pub), at most 16, never into a fork;
# revocations take keys back, those of this package as well. The keys it leads to sign (a
# release key changed after the package was made, too); a key it revokes does not, although the
# package lists it. What a chain verified in this boot was made of is kept for the rest of the
# boot (in the directory below, which a reboot empties): a later attempt whose fetch fails, or
# that gets an older chain, takes no revocation back. Without any chain verified in this boot
# (none published, no network, no chain document) the keys of this package sign, as before
# v1.5. The agent's copy of the chain is not read (root does not trust what the agent writes),
# and its old_until is not applied (the clock is not trusted at boot).
# The pin file is the agent's: it is only a hint which signed version to look up.
# The architecture is the one of DISTRIB_ARCH, mapped like the installer
# (/dl/openwrt/install.sh) does.
# Everything is kept in /tmp/cloudme-test-pkg, a directory of root's: the binary, the
# sha256 of it and the base and version it came from, what release key chains verified in
# this boot were made of (chain.ok.PID, one file per run that verified one, each holding all
# that run had read and verified, so the records only grow) and the keys the last chain led to
# (chain.pub, for whoever looks). A binary that came from another base than
# the one configured now, or that is not the version the pin file names, is replaced. Each
# run keeps its temporary files in a directory of its own there (w.PID, removed when it
# ends): the init script's fetch and procd's fetcher may run at the same time.
# This script runs as root and writes only there. The agent's own directories
# (/tmp/cloudme-test and /etc/cloudme-test) belong to the agent, which can put a link
# or a FIFO in the place of anything in them at any moment, so nothing is written to
# them, nothing in them is removed, and the one file that is read from them, the pin
# file, is read as the agent's user (never as root), only its first 4 KiB, and given up
# after 3 seconds.
# Usage: fetch.sh check | fetch | loop
#   check  exit 0 if the binary in RAM is the wanted one (no network is used)
#   fetch  fetch it, unless check says it is there
#   loop   fetch until it works (waiting longer after each failure), then start the service
umask 022
DIR=/tmp/cloudme-test-pkg
BIN=$DIR/cloudme-test-agent
PIN=/etc/cloudme-test/pin
BACK=$PIN.back # what the agent has taken back on request (taken_back)
KEY=/usr/share/cloudme-test/release-ed25519.pub
# The release key that comes after the one the agent has built in: the only key a link
# from a key of $KEY may lead to.
NEXT=/usr/share/cloudme-test/release-ed25519-next.pub
AGENT_USER=cloudme-test
# The largest upgrade the agent accepts (proto.MaxUpgradeBytes), and of a manifest.
MAX_BIN=67108864
MAX_MANIFEST=1048576
# The largest release key chain (keys.MaxChainBytes) and how long its download may take in
# all (the agent's chainFetchTimeout). CHAIN is what this attempt made of it: ok
# ($W/chain.pub lists the keys that sign), deny (no key signs: a chain counts in this attempt but
# could not be read here) or failed (the keys of $KEY sign).
MAX_CHAIN=65536
CHAIN_SECS=30
CHAIN=""
# This run's directory for its temporary files (work). MEM: what this process verified of the
# release key chain (the lines of a record), kept for loop's later attempts also when a record
# can not be written. WALKERR: a walk met a local failure.
W=""
MEM=""
WALKERR=""
BASE=$(uci -q get cloudme-test.main.dl_base)
[ -n "$BASE" ] || BASE=https://www.cloud.me/dl
BASE=${BASE%/}
CA=$(uci -q get cloudme-test.main.extra_ca)

log() {
	logger -t cloudme-test "$*" 2>/dev/null
	echo "cloudme-test: $*" >&2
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

# under_base URL: URL is a plain file below the download base (no "..", no escapes, no
# query, no fragment: what is fetched is exactly the file the URL names, as the installers
# require).
under_base() {
	case "$1" in
	*..* | *%* | *\?* | *\#* | *[[:space:]]*) return 1 ;;
	"$BASE"/?*) return 0 ;;
	esac
	return 1
}

valid_sha() { # 64 lower case hex digits
	[ "${#1}" = 64 ] || return 1
	case "$1" in
	*[!0-9a-f]*) return 1 ;;
	esac
}

# release_version V: V is vX.Y.Z (no leading zeros), the only form of a released version.
release_version() {
	case "$1" in
	v*.*.*) ;;
	*) return 1 ;;
	esac
	echo "$1" | awk -F. '{
		sub(/^v/, "", $1)
		if (NF != 3) exit 1
		for (i = 1; i <= 3; i++) if ($i !~ /^(0|[1-9][0-9]*)$/ || length($i) > 9) exit 1
	}'
}

# older A B: the release version A is older than the release version B.
older() {
	printf '%s %s\n' "${1#v}" "${2#v}" | awk '{
		split($1, a, "."); split($2, b, ".")
		for (i = 1; i <= 3; i++) {
			if (a[i] + 0 < b[i] + 0) exit 0
			if (a[i] + 0 > b[i] + 0) exit 1
		}
		exit 1
	}'
}

# get URL FILE MAX: FILE is what URL serves, at most MAX bytes (the shell's file size limit
# counts 512-byte blocks; a longer answer kills the download). Logs and fails otherwise.
get() {
	rm -f "$2"
	if [ -n "$CA" ]; then
		(ulimit -f $(($3 / 512 + 1)) && exec uclient-fetch -q -T 30 --ca-certificate="$CA" -O "$2" "$1")
	else
		(ulimit -f $(($3 / 512 + 1)) && exec uclient-fetch -q -T 30 -O "$2" "$1")
	fi || {
		rm -f "$2"
		log "download of $1 failed"
		return 1
	}
	if [ "$(wc -c < "$2" | tr -d ' ')" -gt "$3" ]; then
		rm -f "$2"
		log "download of $1 failed: more than $3 bytes"
		return 1
	fi
}

# watchdog SECS PID: kills PID after SECS seconds if it is still a child of this script (its
# parent in /proc is this script). A process that ended and whose number went to another one, or
# one whose parent (this script) was ended meanwhile, is left alone. wd is the watchdog's own pid
# (kill it when PID is done).
watchdog() {
	(
		sleep "$1"
		st=$(cat "/proc/$2/stat" 2> /dev/null) || exit 0
		# shellcheck disable=SC2086 # the fields after the command name: state, ppid, ...
		set -- "$2" ${st##*) }
		[ "$3" = "$$" ] && kill -9 "$1"
	) > /dev/null 2>&1 &
	wd=$!
}

# read_as_agent FILE MAX OUT copies at most MAX bytes of FILE, a path in the agent's own
# directories, to OUT. It reads as the agent's user, not as root: the agent can put a link
# to anything in the place of FILE at any moment, also between a check and the open, and
# what root would open through it (a device such as /dev/watchdog, a file of root's) the
# agent's user can not. A FIFO or anything else that blocks is given up after 3 seconds.
# Without the agent's user nothing is read.
read_as_agent() {
	rm -f "$3" "$W/none.pid"
	# The BusyBox of OpenWrt 23.05 and older has no setsid: see read_detached.
	if ! command -v setsid > /dev/null 2>&1; then
		read_detached "$1" "$2" "$3"
		return
	fi
	# -p names a pid file that does not exist: start-stop-daemon looks for no running
	# process (it would otherwise refuse to start dd while one matches) and runs dd at once.
	# setsid: a session of its own, without a controlling terminal, and with no file of this
	# script open but its output (stdin /dev/null, 3 to 9 closed): even a process of the agent's
	# user that could trace it would find no terminal of root's to push input into.
	setsid start-stop-daemon -S -c "$AGENT_USER" -p "$W/none.pid" -x /bin/dd -- \
		if="$1" bs="$2" count=1 < /dev/null > "$3" 2> /dev/null 3>&- 4>&- 5>&- 6>&- 7>&- 8>&- 9>&- &
	reader=$!
	watchdog 3 "$reader"
	rc=0
	wait "$reader" || rc=$?
	kill "$wd" 2> /dev/null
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

# usign_b64 BYTES BASE64 prints BASE64 (standard base64 of exactly BYTES bytes) in the
# form usign reads: the bytes after "Ed" and an 8-byte key number (the same made-up one
# for the key and the signature). The release key and signatures are plain Ed25519.
usign_b64() {
	printf '%s\n' "$2" | awk -v want="$1" '
	BEGIN { B = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/" }
	{
		s = $0
		if (length(s) % 4 != 0 || s !~ /^[A-Za-z0-9+\/]*=?=?$/) exit 1
		n = split("69 100 99 109 116 45 114 101 108 49", pre, " ")
		for (i = 1; i <= n; i++) b[i - 1] = pre[i]
		for (i = 1; i <= length(s); i += 4) {
			v = 0; pad = 0
			for (j = 0; j < 4; j++) {
				c = substr(s, i + j, 1)
				if (c == "=") { pad++; d = 0 } else d = index(B, c) - 1
				v = v * 64 + d
			}
			b[n++] = int(v / 65536) % 256
			if (pad < 2) b[n++] = int(v / 256) % 256
			if (pad < 1) b[n++] = v % 256
		}
		if (n != want + 10) exit 1
		out = ""
		for (i = 0; i < n; i += 3) {
			v = b[i] * 65536 + (i + 1 < n ? b[i + 1] : 0) * 256 + (i + 2 < n ? b[i + 2] : 0)
			out = out substr(B, int(v / 262144) % 64 + 1, 1) substr(B, int(v / 4096) % 64 + 1, 1)
			# Not "out (a) (b)": the awk of BusyBox 1.33 (OpenWrt 21.02) takes a name before
			# "(" for a function call.
			c3 = i + 1 < n ? substr(B, int(v / 64) % 64 + 1, 1) : "="
			c4 = i + 2 < n ? substr(B, v % 64 + 1, 1) : "="
			out = out c3 c4
		}
		print out
		done = 1
		exit 0
	}
	END { if (!done) exit 1 }'
}

# by_key FILE: the release signature $W/release.sig of $W/release.msg is by a key FILE
# lists, one per line; keys is how many of its lines are keys. Only canonical lines count (canon):
# the release key chain names keys by their canonical text, so another spelling of a key would
# escape its revocations (review round 4, N-3).
by_key() {
	keys=0
	while read -r line || [ -n "$line" ]; do
		canon "$line" 44 || continue
		k=$(usign_b64 32 "$line") || continue
		keys=$((keys + 1))
		rm -f "$W/release.pub"
		printf 'untrusted comment: Cloud.me Test release key\n%s\n' "$k" > "$W/release.pub"
		usign -V -q -m "$W/release.msg" -p "$W/release.pub" -x "$W/release.sig" > /dev/null 2>&1 && return 0
	done < "$1"
	return 1
}

# signed VERSION CHANNEL SHA SIZE SIGNATURE: SIGNATURE is the release signature of the
# openwrt build of $ARCH with these fields (proto.UpgradeMessage), by a key the release key
# chain of this attempt leads to (chain) or, without one, by a key of $KEY (one per line:
# during a key rotation the package can carry the old key and the new one).
signed() {
	sg=$(usign_b64 64 "$5") || return 1
	rm -f "$W/release.pub" "$W/release.sig" "$W/release.msg"
	printf 'untrusted comment: Cloud.me Test release signature\n%s\n' "$sg" > "$W/release.sig"
	printf 'cmt-upgrade-v1\n%s\n%s\nopenwrt\n%s\n%s\n%s' "$1" "$2" "$ARCH" "$3" "$4" > "$W/release.msg"
	[ -f "$KEY" ] || { log "no usable release key in $KEY"; return 1; }
	case "$CHAIN" in
	ok)
		by_key "$W/chain.pub"
		return
		;;
	deny) return 1 ;;
	esac
	by_key "$KEY" && return 0
	[ "$keys" -gt 0 ] || log "no usable release key in $KEY"
	return 1
}

# canon TEXT LEN: TEXT is a key (LEN 44: 32 bytes) or a signature (LEN 88: 64 bytes) in
# canonical standard base64 (the unused bits of its last character zero), the only form
# a release key chain has them in (keys.ParseChain): one text for one key.
canon() {
	[ "${#1}" = "$2" ] || return 1
	case "$2:$1" in
	44:*[AEIMQUYcgkosw048]=) set -- "${1%??}" ;;
	88:*[AQgw]==) set -- "${1%???}" ;;
	*) return 1 ;;
	esac
	case "$1" in *[!A-Za-z0-9+/]*) return 1 ;; esac
}

# small KEY: KEY (canon) encodes a point of small order, whatever its sign bit
# (keys.SmallOrderKey). Signatures that such a key verifies need no private key: no link
# may lead to one.
small() {
	case "$1" in
	AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA[AI]A= | AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA[AI]A= | \
		JuiVj8KyJ7BFw/SJ8u+Y8NXfrAXTxjM5sTgCiG1T/[AI]U= | xxdqcD1N2E+6PAt2DRBnDyogU/osOczGTsf9d5KsA[3/]o= | \
		7[Pfv]///////////////////////////////////////[3/]8=) return 0 ;;
	esac
	return 1
}

# fpr KEY: the fingerprint of KEY (canon), the sha256 of its 32 bytes (keys.Fingerprint).
# awk spells the bytes as octal escapes for printf, which writes them (a 0 byte as well). An awk
# that failed, or spelt anything but 32 escapes, fails fpr (printf of nothing would give the digest
# of nothing, a valid fingerprint): the callers take that for a local failure (review round 5, R-2).
fpr() {
	fo=$(printf '%s\n' "$1" | awk '
	BEGIN { B = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/" }
	{
		o = ""
		for (i = 1; i <= 41; i += 4) {
			v = 0
			for (j = 0; j < 4; j++) {
				d = index(B, substr($0, i + j, 1)) - 1
				v = v * 64 + (d < 0 ? 0 : d)
			}
			o = o sprintf("\\%03o\\%03o", int(v / 65536) % 256, int(v / 256) % 256)
			if (i < 41) o = o sprintf("\\%03o", v % 256)
		}
		print o
	}') || return 1
	[ "${#fo}" = 128 ] || return 1
	# shellcheck disable=SC2059 # the format is octal escapes made here from a checked key
	printf "$fo" | sha256sum | cut -d' ' -f1
}

# ok_sig KEY SIG: SIG is KEY's signature of $W/link.msg (KEY canon, SIG checked here), by
# usign as signed() checks a release signature. A key and signature canon let through can not
# fail usign_b64 but by a local failure: that, or files that can not be written, returns 200, which
# the walk takes for a local failure (review round 5, R-2).
ok_sig() {
	canon "$2" 88 || return 1
	ok_k=$(usign_b64 32 "$1") || return 200
	ok_g=$(usign_b64 64 "$2") || return 200
	rm -f "$W/link.pub" "$W/link.sig"
	printf 'untrusted comment: Cloud.me Test release key\n%s\n' "$ok_k" > "$W/link.pub" || return 200
	printf 'untrusted comment: Cloud.me Test key link signature\n%s\n' "$ok_g" > "$W/link.sig" || return 200
	usign -V -q -m "$W/link.msg" -p "$W/link.pub" -x "$W/link.sig" > /dev/null 2>&1
}

# chain_doc FILE prints the links and the revocations of the release key chain document
# FILE as keys.ParseChain reads it, one per line: "L seq from to next old_until sig_old
# sig_new" and "R key by sig" ("-" for an empty next, "!" for a value that can not be
# valid), and fails when FILE is not a chain document: not one JSON object and nothing
# after it (strict JSON, printable ASCII, nested at most 64 deep, at most 4096 tokens, lines of
# at most 1024 characters, strings of at most 256), schema not the number
# 1, links or revoked neither an array nor null, more than 64 entries in either, a member
# twice in any object, a member of the document, a link or a revocation spelt in another
# case than its own (keys.ParseChain's checkMembers), or a member name with an escape for
# anything but printable ASCII in it (whose case Go might fold). Names and strings are
# compared unescaped. An entry of the wrong shape is left out (seq and old_until must be
# integers as JSON writes them, at most 999999 and 9999999999, the others strings or
# null); unknown members are ignored.
chain_doc() {
	# a check that could not be made (tr or wc failed) is a local failure (200), not a document
	# that is no chain
	rm -f "$W/chain.bad"
	tr -d '\t\n\r -~' < "$1" > "$W/chain.bad" || return 200
	nb=$(wc -c < "$W/chain.bad") || return 200
	case "$nb" in "" | *[!0-9\ ]*) return 200 ;; esac
	case "$nb" in *[0-9]*) ;; *) return 200 ;; esac
	[ "$((nb))" = 0 ] || return 1
	awk '
	function fail() { bad = 1; exit 1 }
	# skip(d): the value at token p, of any kind, d deep
	function skip(d,   t) {
		if (d > 64) fail()
		t = tt[p++]
		if (t == "s" || t == "n") return
		if (t == "{") { obj(-1, d); return }
		if (t != "[") fail()
		if (tt[p] == "]") { p++; return }
		while (1) {
			skip(d + 1)
			t = tt[p++]
			if (t == "]") return
			if (t != ",") fail()
		}
	}
	# obj(w, d): the members of the object d deep whose "{" was the token before p: the
	# document (w 0), a link (1), a revocation (2) or anything else (-1). A name twice, a
	# known name in another case, or a name with something else than printable ASCII in it
	# refuses the document.
	function obj(w, d,   t, k, id) {
		id = ++objs
		if (tt[p] == "}") { p++; return }
		while (1) {
			if (tt[p] != "s" || tt[p + 1] != ":") fail()
			k = tv[p]
			if (index(k, "\001") || seen[id SUBSEP k]++ || known[w SUBSEP tolower(k)] && k != tolower(k)) fail()
			p += 2
			if (w == 0 && (k == "links" || k == "revoked")) list(k == "links" ? 1 : 2)
			else {
				if (w == 0 && k == "schema") sch = tt[p] tv[p]
				if (w == 1 && (k == "seq" || k == "old_until")) f[k] = (tt[p] == "n" ? tv[p] : "x")
				if (w == 1 && (k == "from" || k == "to" || k == "next" || k == "sig_old" || k == "sig_new") ||
					w == 2 && (k == "key" || k == "by" || k == "sig")) {
					if (tt[p] == "s") f[k] = tv[p]
					else if ((tt[p] tv[p]) != "nnull") ok = 0
				}
				skip(d + 1)
			}
			t = tt[p++]
			if (t == "}") return
			if (t != ",") fail()
		}
	}
	# list(w): the links (w 1) or the revocations (2) at token p, an array or null
	function list(w,   t, c) {
		if (w == 1) nl = 0
		else nr = 0
		c = 0
		if ((tt[p] tv[p]) == "nnull") p++
		else if (tt[p++] != "[") fail()
		else if (tt[p] == "]") p++
		else while (1) {
			c++
			entry(w)
			t = tt[p++]
			if (t == "]") break
			if (t != ",") fail()
		}
		if (w == 1) cl = c
		else cr = c
	}
	# entry(w): a link (w 1) or a revocation (2) at token p, kept when it has the right shape
	function entry(w,   x) {
		if (tt[p] != "{") { skip(3); return }
		p++
		split("", f)
		ok = 1
		obj(w, 3)
		if (!ok) return
		if (w == 2) { R[++nr] = "R " b(f["key"]) " " b(f["by"]) " " b(f["sig"]); return }
		if (!num(f["seq"], 6) || !num(f["old_until"], 10)) return
		x = f["next"]
		if (x == "") x = "-"
		else if (x !~ "^[0-9a-f]+$") x = "!"
		L[++nl] = "L " f["seq"] " " b(f["from"]) " " b(f["to"]) " " x " " f["old_until"] " " b(f["sig_old"]) " " b(f["sig_new"])
	}
	function num(v, m) { return (v ~ "^(0|[1-9][0-9]*)$") && length(v) <= m }
	# tok(t, v): one more token, at most 4096 in all; with lines of at most 1024 characters and
	# strings of at most 256 that bounds the time a document takes (substr in BusyBox awk takes as
	# long as the line is long). keys.ParseChain has no such bounds; the chains the release tools
	# write (keys.MarshalChain: indented, a key or signature to a line) stay far below them.
	function tok(t, v) {
		if (++N > 4096) fail()
		tt[N] = t
		tv[N] = v
	}
	BEGIN {
		n = split("schema links revoked", a)
		for (i = 1; i <= n; i++) known[0 SUBSEP a[i]] = 1
		n = split("seq from to next old_until sig_old sig_new", a)
		for (i = 1; i <= n; i++) known[1 SUBSEP a[i]] = 1
		n = split("key by sig", a)
		for (i = 1; i <= n; i++) known[2 SUBSEP a[i]] = 1
	}
	function b(v) { return (v ~ "^[A-Za-z0-9+/=]+$") ? v : "!" }
	# the tokens of the line: punctuation, s (a string: tv its text, unescaped; "\001" stands
	# for a character that is not printable ASCII) and n (a number, true, false or null: tv as
	# written)
	{
		n = length($0)
		if (n > 1024) fail()
		i = 1
		while (i <= n) {
			c = substr($0, i, 1)
			if (c == " " || c == "\t" || c == "\r") { i++; continue }
			if (index("{}[]:,", c)) { tok(c, ""); i++; continue }
			if (c == "\"") {
				v = ""
				s = j = i + 1
				while ((c = substr($0, j, 1)) != "\"") {
					if (c == "" || c == "\t" || c == "\r") fail()
					if (c == "\\") {
						v = v substr($0, s, j - s)
						c = substr($0, ++j, 1)
						if (c == "u") {
							h = tolower(substr($0, j + 1, 4))
							if (h !~ "^[0-9a-f][0-9a-f][0-9a-f][0-9a-f]$") fail()
							x = 0
							for (m = 1; m <= 4; m++) x = x * 16 + index("0123456789abcdef", substr(h, m, 1)) - 1
							c = (x >= 32 && x < 127) ? sprintf("%c", x) : "\001"
							j += 4
						} else if (c == "" || !(m = index("\"\\/bfnrt", c))) fail()
						else if (m > 3) c = "\001"
						v = v c
						s = j + 1
					}
					j++
				}
				if (j - i - 1 > 256) fail()
				tok("s", v substr($0, s, j - s))
				i = j + 1
				continue
			}
			j = i
			while (j <= n && index("+-.0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", substr($0, j, 1))) j++
			v = substr($0, i, j - i)
			if (v != "true" && v != "false" && v != "null" && v !~ "^-?(0|[1-9][0-9]*)([.][0-9]+)?([eE][-+]?[0-9]+)?$") fail()
			tok("n", v)
			i = j
		}
	}
	END {
		if (bad || !N) exit 1
		p = 1
		if (tt[p++] != "{") exit 1
		obj(0, 1)
		if (p <= N || sch != "n1" || cl > 64 || cr > 64) exit 1
		for (i = 1; i <= nl; i++) print L[i]
		for (i = 1; i <= nr; i++) print R[i]
	}' "$1"
}

# walk ROOT COMMIT adds to $W/chain.pub the keys that the chain $W/chain.txt (chain_doc,
# the links verified earlier in this boot first, as S lines) makes trusted from the release
# key ROOT, which commits to the key whose fingerprint is COMMIT ("" for none): keys.Walk
# without old_until. From the head, at first ROOT, a link is followed when its from is the
# head, its seq greater than the one followed last (ROOT counts as 1), its to a key not on the
# path yet and not of small order, its next empty or a fingerprint, its to the key of the
# commitment in force (COMMIT, then the next of the link followed last) and both its
# signatures good; at most 16. Two such links that differ are a fork: the walk stops before
# it, unless the first was verified earlier in this boot and the other is new (then the first
# is followed, as keys.Walk prefers what a node stored). A revocation counts when its key is
# on the path, by is that key or a later one, and its signature good. A revoked key hands on
# only along a link that was committed to: else the path ends with it. The head is added
# first, then the keys before it, newest first; never a revoked key, and nothing when the head
# is revoked. A revocation this boot verified before (V, from a record of root's own) counts as
# it is: it only takes trust away, and a check that fails now and then must not bring a key back.
# A link verified before (S) that fails its check now, a fingerprint that can not be worked out,
# a check a signal ended or a chain.txt not read to its end (the E line) is a local failure: it
# sets WALKERR (no key counts in this attempt), as a shorter path could otherwise bring back the
# keys before a revoked head (review round 4, N-2). The links followed (S) and the revocations
# that counted (V) are added to PROOFS.
walk() {
	path=$1 head=$1 cmt=$2 last=1 via=r n=0
	while [ "$n" -lt 16 ]; do
		to1="" t1="" p1="" fork="" ended=""
		while read -r tag seq from to nx ou so sn; do
			case "$tag" in S) pr=0 ;; L) pr=1 ;; E) ended=1; continue ;; *) continue ;; esac
			[ "$from" = "$head" ] || continue
			[ "$seq" -gt "$last" ] || continue
			[ "$nx" != - ] || nx=""
			t="$seq $to $nx $ou"
			[ "$t" != "$t1" ] || continue
			canon "$to" 44 || continue
			! small "$to" || continue
			case " $path " in *" $to "*) continue ;; esac
			[ -z "$nx" ] || valid_sha "$nx" || continue
			if [ -n "$cmt" ]; then
				# a fingerprint that can not be worked out is a local failure; one that differs is no link
				fp=$(fpr "$to")
				if ! valid_sha "$fp"; then
					WALKERR=1
					break
				fi
				[ "$fp" = "$cmt" ] || continue
			fi
			rm -f "$W/link.msg"
			printf 'cmt-key-link-v1\n%s\n%s\n%s\n%s\n%s' "$seq" "$from" "$to" "$nx" "$ou" > "$W/link.msg"
			vr=0
			ok_sig "$from" "$so" || vr=$?
			if [ "$vr" = 0 ]; then ok_sig "$to" "$sn" || vr=$?; fi
			if [ "$vr" != 0 ]; then
				# A link verified before in this boot (S) can not fail its check but by a local
				# failure, nor can a check that a signal ended: they refuse every key, rather than
				# let a shorter path bring back the keys before a revoked head.
				if [ "$pr" = 0 ] || [ "$vr" -gt 128 ]; then
					WALKERR=1
					break
				fi
				continue
			fi
			if [ -n "$t1" ] && [ "$pr" = "$p1" ]; then
				fork=1
				ended=1
				break
			elif [ -n "$t1" ]; then
				log "the release key chain offers another link from $head than the one verified earlier in this boot: not followed"
				continue
			fi
			to1=$to t1=$t nx1=$nx seq1=$seq p1=$pr
			proof="S $seq $from $to ${nx:--} $ou $so $sn"
		done < "$W/chain.txt"
		# chain.txt ends with an E line: a read that did not get there is a local failure
		[ -n "$ended" ] || WALKERR=1
		[ -z "$WALKERR" ] || return 0
		if [ -n "$fork" ]; then
			log "the release key chain forks after $head: not followed any further"
			break
		fi
		[ -n "$to1" ] || break
		PROOFS="$PROOFS$proof
"
		if [ -n "$cmt" ]; then via="${via}1"; else via="${via}0"; fi
		path="$path $to1" head=$to1 cmt=$nx1 last=$seq1 n=$((n + 1))
	done
	rv=" " ended=""
	while read -r tag key by rs _; do
		case "$tag" in R | V) ;; E) ended=1; continue ;; *) continue ;; esac
		case "$rv" in *" $key "*) continue ;; esac
		on="" ok=""
		for k in $path; do
			[ "$k" != "$key" ] || on=1
			[ -z "$on" ] || [ "$k" != "$by" ] || ok=1
		done
		if [ "$tag" = V ]; then
			[ -n "$on" ] || continue
		else
			[ -n "$ok" ] || continue
			rm -f "$W/link.msg"
			printf 'cmt-key-revoke-v1\n%s' "$key" > "$W/link.msg"
			vr=0
			ok_sig "$by" "$rs" || vr=$?
			if [ "$vr" -gt 128 ]; then
				WALKERR=1
				return 0
			fi
			[ "$vr" = 0 ] || continue
		fi
		rv="$rv$key "
		PROOFS="${PROOFS}V $key $by $rs
"
	done < "$W/chain.txt"
	if [ -z "$ended" ]; then
		WALKERR=1
		return 0
	fi
	acc="" prev="" fl=$via
	for k in $path; do
		f=${fl%"${fl#?}"} fl=${fl#?}
		case "$rv" in *" $prev "*) [ "$f" = 1 ] || break ;; esac
		head=$k prev=$k
		case "$rv" in *" $k "*) ;; *) acc="$k $acc" ;; esac
	done
	case "$rv" in *" $head "*)
		log "the release key $head is revoked: the release key chain leads to no key"
		return 0
		;;
	esac
	for k in $acc; do
		grep -qxF -e "$k" "$W/chain.pub" || echo "$k" >> "$W/chain.pub"
	done
	[ "$head" = "$1" ] || log "the release key chain leads from $1 to $head"
}

# get_chain URL FILE: FILE is what URL serves, at most $MAX_CHAIN bytes, fetched within
# $CHAIN_SECS seconds in all (a server that sends a byte now and then would keep
# uclient-fetch's own timeout from running out, and this runs at every boot).
get_chain() {
	rm -f "$2"
	if [ -n "$CA" ]; then
		(ulimit -f $((MAX_CHAIN / 512 + 1)) && exec uclient-fetch -q -T 30 --ca-certificate="$CA" -O "$2" "$1") > /dev/null 2>&1 &
	else
		(ulimit -f $((MAX_CHAIN / 512 + 1)) && exec uclient-fetch -q -T 30 -O "$2" "$1") > /dev/null 2>&1 &
	fi
	gp=$!
	watchdog "$CHAIN_SECS" "$gp"
	grc=0
	wait "$gp" || grc=$?
	kill "$wd" 2> /dev/null
	if [ "$grc" != 0 ] || [ ! -f "$2" ] || [ "$(wc -c < "$2" | tr -d ' ')" -gt "$MAX_CHAIN" ]; then
		rm -f "$2"
		return 1
	fi
}

# chain: the release key chain of this attempt. The package commits to the key after its own
# ($NEXT, which every v1.5 package has). Without that file, with nothing in it (the package was
# tampered with or packed wrong), with no key in it or when its fingerprint can not be worked
# out, the commitment is one no key meets: no link is followed from the package's keys, so the
# chain trusts no new key, but its revocations still count (they only take trust away).
# $BASE/keys/release-chain.json (get_chain), when it is a chain document, comes after what the
# chains verified earlier in this boot were made of ($DIR/chain.ok.*, one file per run); without
# it, that alone counts. Each key of $KEY is walked from (walk), $W/chain.pub lists the keys
# that sign (a copy goes to $DIR/chain.pub): CHAIN=ok. The records read and what this walk
# followed and counted, each line once, become $DIR/chain.ok.$$ (written in $W, then renamed): a
# record only grows, and one that can not be written leaves the others as they were. With no
# chain verified in this boot at all, CHAIN=failed and the keys of $KEY sign, as before v1.5.
# Once a chain document was taken or a record exists, a local failure (a record or the chain
# that can not be read or put together) never falls back to the keys of $KEY, which the chain
# may revoke: CHAIN=deny, no key signs in this attempt. One log line says what became of the
# chain. $DIR is root's (prepare_dir) and a reboot empties it: what is kept lasts for this boot
# only.
chain() {
	CHAIN=failed
	url=$BASE/keys/release-chain.json
	rm -f "$W/chain.json" "$W/chain.new" "$W/chain.txt" "$W/chain.pub" "$W/chain.ok.new" "$W/saved.all" "$DIR/chain.pub"
	nk=""
	[ ! -f "$NEXT" ] || nk=$(head -c 1024 "$NEXT" | tr -d ' \t\r\n')
	nc=none fperr=""
	if [ -z "$nk" ]; then
		log "the package commits to no next release key ($NEXT is missing or empty): no link of the release key chain is followed, its revocations count"
	elif canon "$nk" 44; then
		fp=$(fpr "$nk")
		if valid_sha "$fp"; then nc=$fp; else fperr=1; fi
	fi
	[ "$nc" != none ] || [ -z "$nk" ] || log "cannot work out the fingerprint of $NEXT: nothing is linked from the keys of the package"
	how=adopted lost="" why=""
	if ! get_chain "$url" "$W/chain.json"; then
		how="not fetched"
	else
		drc=0
		chain_doc "$W/chain.json" > "$W/chain.new" || drc=$?
		# a reader a signal ended (exit status above 128) is a local failure, not a bad document
		if [ "$drc" -gt 128 ]; then
			how="fetched" lost=1 why="the chain document could not be read here"
		elif [ "$drc" != 0 ]; then
			how="ignored, it is not a release key chain"
		fi
	fi
	# The records of this boot and what this process verified at its earlier attempts (MEM). The
	# listing must hold this run's own w.$$ (prepare_dir and work made it): else the directory was
	# not read. Its exit status is not looked at: BusyBox ls fails when an entry (another run's
	# w.PID) is gone between reading the directory and its lstat (review round 5, R-3).
	kept=""
	[ -z "$MEM" ] || kept=1
	printf '%s' "$MEM" > "$W/saved.all" || { lost=1 why="the records of this boot could not be read"; }
	names=$(ls -A "$DIR" 2> /dev/null)
	listed=""
	for f in $names; do
		[ "$f" != "w.$$" ] || listed=1
		case "$f" in chain.ok.*) ;; *) continue ;; esac
		case "${f#chain.ok.}" in "" | *[!0-9]*) continue ;; esac
		[ -f "$DIR/$f" ] || continue
		[ ! -L "$DIR/$f" ] || continue
		kept=1
		cat "$DIR/$f" >> "$W/saved.all" || { lost=1 why="the records of this boot could not be read"; }
	done
	[ -n "$listed" ] || { lost=1 why="the records of this boot could not be listed"; }
	if [ -z "$lost" ] && [ "$how" != adopted ] && [ -z "$kept" ]; then
		log "release key chain $url: $how; the release keys of the package count"
		return 1
	fi
	[ "$how" = adopted ] || [ -z "$kept" ] || how="$how; the chain verified earlier in this boot counts"
	# the fingerprint of the committed key is needed now: one that can not be worked out is a
	# local failure
	[ -z "$fperr" ] || { lost=1 why="the fingerprint of $NEXT could not be worked out"; }
	# chain.txt: the records and the document, each line once (the records grow with every process
	# of a boot that took a chain), checked to hold every line of both before it counts (awk does
	# not report a write that fell short: review rounds 5 and 6), then an E line at the end that
	# every walk must read to
	if [ "${how%%;*}" = adopted ]; then set -- "$W/saved.all" "$W/chain.new"; else set -- "$W/saved.all"; fi
	if [ -z "$lost" ]; then
		if ! awk '!seen[$0]++' "$@" > "$W/chain.txt" ||
			! awk -v f="$W/chain.txt" 'FILENAME == f { s[$0] = 1; next } !($0 in s) { b = 1 } END { exit b ? 1 : 0 }' \
				"$W/chain.txt" "$@"; then
			lost=1 why="the chain could not be put together here"
		fi
	fi
	if [ -z "$lost" ]; then
		echo E >> "$W/chain.txt" || { lost=1 why="the chain could not be put together here"; }
	fi
	if [ -z "$lost" ]; then
		: > "$W/chain.pub" || { lost=1 why="the chain could not be put together here"; }
	fi
	if [ -n "$lost" ]; then
		CHAIN=deny
		log "release key chain $url: $how, but $why: no release key counts in this attempt"
		return 1
	fi
	PROOFS="" WALKERR=""
	roots=0
	if [ -f "$KEY" ]; then
		while read -r line || [ -n "$line" ]; do
			canon "$line" 44 || continue
			roots=$((roots + 1))
			walk "$line" "$nc"
			[ -z "$WALKERR" ] || break
		done < "$KEY"
	fi
	if [ -n "$WALKERR" ]; then
		CHAIN=deny
		log "release key chain $url: $how, but a local failure kept it from being checked here: no release key counts in this attempt"
		return 1
	fi
	if [ "$roots" = 0 ]; then
		log "release key chain $url: no key of $KEY to walk it from; the release keys of the package count"
		return 1
	fi
	CHAIN=ok
	# what this process verified, for loop's later attempts (also when no record can be written)
	MEM="$MEM$PROOFS"
	if m=$(printf '%s' "$MEM" | awk '!seen[$0]++') && [ -n "$m" ]; then
		MEM="$m
"
	fi
	# This run's record: the records read and what this walk verified, each line once, written in
	# $W and renamed into place only when it holds all of them (a write that fell short must not
	# replace a whole record: review round 4, N-1).
	if printf '%s' "$PROOFS" | awk '!seen[$0]++' "$W/saved.all" - > "$W/chain.ok.new" &&
		printf '%s' "$PROOFS" | awk -v f="$W/chain.ok.new" 'FILENAME == f { s[$0] = 1; next } !($0 in s) { b = 1 } END { exit b ? 1 : 0 }' \
			"$W/chain.ok.new" "$W/saved.all" - &&
		mv -f "$W/chain.ok.new" "$DIR/chain.ok.$$"; then
		:
	else
		log "release key chain $url: what it was made of can not be kept for this boot; the records kept so far stand"
	fi
	cp "$W/chain.pub" "$W/chain.keys" 2> /dev/null && mv -f "$W/chain.keys" "$DIR/chain.pub" 2> /dev/null
	log "release key chain $url: $how, $(grep -c . "$W/chain.pub") release keys"
}

# work: W, this run's own directory for its temporary files in $DIR (which dir_ok or prepare_dir
# checked), made once and removed when the run ends (EXIT). A run that a signal ends leaves it
# (a trap would only run after a sleep or a download in progress, keeping procd waiting): the
# next run removes the directories of runs that are gone.
work() {
	[ -z "$W" ] || return 0
	for d in "$DIR"/w.*; do
		p=${d##*/w.}
		case "$p" in "" | *[!0-9]*) continue ;; esac
		[ -d "$d" ] || continue
		[ ! -L "$d" ] || continue
		kill -0 "$p" 2> /dev/null || rm -rf -- "$d"
	done
	rm -rf -- "$DIR/w.$$"
	mkdir -m 0700 -- "$DIR/w.$$" || return 1
	W=$DIR/w.$$
	trap 'rm -rf -- "$W"' EXIT
}

# entry FILE: the openwrt build of $ARCH in the signed manifest FILE, checked. Sets
# E_VERSION, E_CHANNEL, E_SHA, E_SIZE and E_URL, or fails (and says why).
entry() {
	sel="@.artifacts[@.platform=\"openwrt\" && @.arch=\"$ARCH\"]"
	E_VERSION=$(jsonfilter -i "$1" -e '@.version' 2> /dev/null)
	E_CHANNEL=$(jsonfilter -i "$1" -e '@.channel' 2> /dev/null)
	E_SHA=$(jsonfilter -i "$1" -e "$sel.sha256" 2> /dev/null)
	E_SIZE=$(jsonfilter -i "$1" -e "$sel.size" 2> /dev/null)
	E_URL=$(jsonfilter -i "$1" -e "$sel.url" 2> /dev/null)
	sig=$(jsonfilter -i "$1" -e "$sel.signature" 2> /dev/null)
	if [ -z "$E_SHA" ]; then
		log "no openwrt $ARCH build in $2"
		return 1
	fi
	case "$E_CHANNEL" in stable | beta) ;; *) log "bad channel in $2"; return 1 ;; esac
	release_version "$E_VERSION" || { log "bad version in $2"; return 1; }
	valid_sha "$E_SHA" || { log "bad sha256 for openwrt $ARCH in $2"; return 1; }
	case "$E_SIZE" in "" | *[!0-9]* | 0*) log "bad size for openwrt $ARCH in $2"; return 1 ;; esac
	if [ "${#E_SIZE}" -gt 9 ] || [ "$E_SIZE" -gt "$MAX_BIN" ]; then
		log "the openwrt $ARCH build in $2 is larger than $MAX_BIN bytes"
		return 1
	fi
	under_base "$E_URL" || { log "refusing download URL $E_URL (not a plain file under $BASE/)"; return 1; }
	signed "$E_VERSION" "$E_CHANNEL" "$E_SHA" "$E_SIZE" "$sig" || { log "bad release signature for openwrt $ARCH $E_VERSION in $2"; return 1; }
}

pinned() { # FIELD: the first FIELD= line of $PINTXT, the way the agent reads it
	printf '%s\n' "$PINTXT" | sed -n "s/^[[:space:]]*$1=//p" | head -n 1 | tr -d ' \t\r'
}

# load_pin sets PIN_VERSION and PIN_SHA from the pin file, or to nothing when there is
# none or it does not name a release version and a sha256.
load_pin() {
	PIN_VERSION="" PIN_SHA="" PINTXT=""
	[ -e "$PIN" ] || [ -L "$PIN" ] || return 0
	if [ -L "$PIN" ] || [ ! -f "$PIN" ]; then
		log "ignoring $PIN: it is not a regular file"
		return 0
	fi
	if ! read_as_agent "$PIN" 4096 "$W/pin"; then
		log "ignoring $PIN: it can not be read as $AGENT_USER"
		return 0
	fi
	PINTXT=$(head -c 4096 "$W/pin" | tr -d '\000')
	rm -f "$W/pin"
	v=$(pinned VERSION)
	sha=$(pinned SHA256)
	if release_version "$v" && valid_sha "$sha"; then
		PIN_VERSION=$v
		PIN_SHA=$sha
	else
		log "ignoring $PIN: it does not name a release version and its sha256"
	fi
}

# back_field NAME: the first NAME= line of $BACKTXT.
back_field() {
	printf '%s\n' "$BACKTXT" | sed -n "s/^$1=//p" | head -n 1 | tr -d '\r'
}

# taken_back VERSION: the center has had the agent go back from VERSION, within the 7 days in
# which it accepts that. A version is taken back because it is bad, and stable.json may go on
# naming it for a while: without this the next start of the router would bring it back. After
# the 7 days, or once stable.json names another version, the stable one counts again.
taken_back() {
	[ -f "$BACK" ] && [ ! -L "$BACK" ] || return 1
	if ! read_as_agent "$BACK" 4096 "$W/back"; then
		log "ignoring $BACK: it can not be read as $AGENT_USER"
		return 1
	fi
	BACKTXT=$(head -c 4096 "$W/back" | tr -d '\000')
	rm -f "$W/back"
	until=$(back_field UNTIL)
	case "$until" in "" | *[!0-9]* | 0* | ???????????*) return 1 ;; esac
	left=$((until - $(date +%s)))
	[ "$left" -gt 0 ] && [ "$left" -le 604800 ] || return 1
	case " $(back_field TAKEN) " in *" $1 "*) return 0 ;; esac
	return 1
}

# want sets VERSION, SHA, SIZE and URL: the build that should be in RAM, as a signed
# manifest names it.
want() {
	VERSION="" SHA="" SIZE="" URL=""
	# shellcheck source=/dev/null
	. /etc/openwrt_release
	# shellcheck disable=SC2154 # DISTRIB_ARCH comes from /etc/openwrt_release
	ARCH=$(agent_arch "$DISTRIB_ARCH") || { log "unsupported architecture $DISTRIB_ARCH"; return 1; }
	get "$BASE/agent/stable.json" "$W/stable.json" "$MAX_MANIFEST" || return 1
	entry "$W/stable.json" "$BASE/agent/stable.json" || return 1
	[ "$E_CHANNEL" = stable ] || { log "$BASE/agent/stable.json is not the stable channel"; return 1; }
	VERSION=$E_VERSION SHA=$E_SHA SIZE=$E_SIZE URL=$E_URL
	load_pin
	[ -n "$PIN_VERSION" ] && [ "$PIN_VERSION" != "$VERSION" ] || return 0
	if older "$PIN_VERSION" "$VERSION"; then
		if ! taken_back "$VERSION"; then
			log "ignoring $PIN: it names $PIN_VERSION, older than the stable $VERSION"
			return 0
		fi
		log "the stable $VERSION was taken back here: starting $PIN_VERSION"
	fi
	for ch in stable beta; do
		m="$BASE/agent/$PIN_VERSION/manifest-$ch.json"
		get "$m" "$W/pin.json" "$MAX_MANIFEST" || continue
		entry "$W/pin.json" "$m" || continue
		if [ "$E_VERSION" = "$PIN_VERSION" ] && [ "$E_CHANNEL" = "$ch" ] && [ "$E_SHA" = "$PIN_SHA" ]; then
			VERSION=$E_VERSION SHA=$E_SHA SIZE=$E_SIZE URL=$E_URL
			return 0
		fi
		log "$m does not name the build $PIN names"
	done
	log "ignoring $PIN: no signed manifest names $PIN_VERSION for openwrt $ARCH; using the stable $VERSION"
}

# $DIR must be a real directory that belongs to whoever runs this script (root) and
# so can not be written by the agent. /tmp is sticky: once the directory is root's,
# nobody else can rename or remove it.
dir_ok() {
	[ ! -L "$DIR" ] || return 1
	[ -d "$DIR" ] || return 1
	# shellcheck disable=SC3067 # busybox test knows -O (owned by the effective user)
	[ -O "$DIR" ]
}

# prepare_dir makes $DIR such a directory. A link, or anything that is not a
# directory, is unlinked (rm does not follow it) and made again; mkdir without -p
# fails when something is there again by then, instead of accepting it. A directory
# that is somebody else's is neither entered nor removed: what is in it is not
# trusted, and removing a tree somebody else can change is a race. It stays for the
# owner of the router to remove.
prepare_dir() {
	dir_ok && return 0
	if [ -d "$DIR" ] && [ ! -L "$DIR" ]; then
		log "$DIR belongs to someone else, remove it by hand"
		return 1
	fi
	rm -f -- "$DIR"
	mkdir -m 0755 -- "$DIR" && dir_ok
}

# check: the binary in RAM is the wanted one, as far as that can be known without
# the network. It is intact (its sha256 is the recorded one), it was fetched from
# the configured base, and when the agent has pinned a version it is that build.
check() {
	dir_ok || return 1
	if [ ! -x "$BIN" ] || [ ! -s "$DIR/sha256" ] || [ ! -s "$DIR/source" ]; then
		return 1
	fi
	have=$(sha256sum "$BIN" | cut -d' ' -f1)
	[ "$have" = "$(cat "$DIR/sha256")" ] || return 1
	read -r from_base from_version < "$DIR/source"
	[ "$from_base" = "$BASE" ] || return 1
	work || return 1
	load_pin
	if [ -n "$PIN_VERSION" ]; then
		[ "$PIN_SHA" = "$have" ] && [ "$PIN_VERSION" = "$from_version" ] || return 1
	fi
	return 0
}

fetch() {
	prepare_dir || { log "cannot prepare $DIR"; return 1; }
	work || { log "cannot make a directory in $DIR"; return 1; }
	# The release key chain first; without one the package's keys sign.
	chain || :
	want || return 1
	tmp=$W/bin.part
	get "$URL" "$tmp" "$SIZE" || return 1
	if [ "$(wc -c < "$tmp" | tr -d ' ')" != "$SIZE" ]; then
		rm -f "$tmp"
		log "size mismatch for $URL"
		return 1
	fi
	if [ "$(sha256sum "$tmp" | cut -d' ' -f1)" != "$SHA" ]; then
		rm -f "$tmp"
		log "sha256 mismatch for $URL"
		return 1
	fi
	# The records go first: if anything stops half way, check finds them missing or wrong.
	rm -f "$DIR/sha256" "$DIR/source"
	chmod 0755 "$tmp" && mv -f "$tmp" "$BIN" && echo "$BASE $VERSION" > "$DIR/source" && echo "$SHA" > "$DIR/sha256"
}

case "$BASE" in
https://?*) ;;
*)
	log "dl_base must be an https URL, not $BASE"
	exit 1
	;;
esac

case "$1" in
check) check ;;
fetch) check || fetch ;;
loop)
	delay=10
	until check || fetch; do
		sleep "$delay"
		[ "$delay" -lt 600 ] && delay=$((delay * 2))
	done
	# exec runs no EXIT trap
	[ -z "$W" ] || rm -rf -- "$W"
	trap - EXIT
	exec /etc/init.d/cloudme-test start
	;;
*)
	echo "usage: $0 check|fetch|loop" >&2
	exit 2
	;;
esac
