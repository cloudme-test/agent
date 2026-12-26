#!/usr/bin/env bash
# Runs the RAM variant's downloader (fetch.sh) against stub uci, uclient-fetch, logger,
# jsonfilter (jq), usign (signify-openbsd: the same key and signature files) and
# start-stop-daemon (setpriv): what it fetches, which release signatures and pins it
# accepts, what it refuses, when it counts a fetched binary as stale, and that it never
# writes, removes or follows anything in the directories of the agent (/tmp/cloudme-test
# and /etc/cloudme-test, which the agent can change at any moment) and reads the pin file
# only as the agent's user (here nobody), bounded in size and time. Section 12: the release key
# chain with throwaway keys; section 13: the shared vectors of agent/keys (in-fetch-chain.sh,
# the runner the OpenWrt root file systems and QEMU guests use too).
# The absolute paths in the script are redirected into a temporary directory (sed on a
# copy); the logic under test is the shipped file.
# Usage: check-fetch.sh   (cwd = agent/packaging)
set -euo pipefail
# The PARTIAL check of in-fetch-chain.sh is for troubleshooting by hand, never for a gate
[ -z "${CMT_FETCH_CHAIN_NO_USIGN:-}" ] || { echo "FAIL CMT_FETCH_CHAIN_NO_USIGN is set: the PARTIAL check is for troubleshooting by hand, never for a gate"; exit 1; }
src="$(cd "$(dirname "$0")/.." && pwd)/openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh"
[ -f "$src" ] || { echo "FAIL no $src"; exit 1; }
t="$(mktemp -d)"
trap 'rm -rf "$t"' EXIT
chmod 0755 "$t"   # the agent's user (nobody here) reads the pin file below it
fail=0
bad() { echo "FAIL $*"; fail=1; }
BASE=https://dl.example.com/dl
MIRROR=https://mirror.example.net/dl
RUN="$t/tmp/cloudme-test"    # the agent's runtime directory
ETC="$t/etc/cloudme-test"    # the agent's configuration directory
DIR="$t/tmp/cloudme-test-pkg" # the binary directory of the script
PINF="$ETC/pin"
TMO=20

mkdir -p "$t/bin" "$t/k" "$t/www/agent" "$t/www2/agent"
# The copy under test: every /tmp/cloudme-test... and /etc/cloudme-test path points into $t,
# so a path that is not in the constants is redirected too. Each substitution must have happened.
sed -e "s#^\(\t*\)\. /etc/openwrt_release#\1. $t/openwrt_release#" \
    -e "s#exec /etc/init.d/cloudme-test start#exec $t/init-stub start#" \
    -e "s#^KEY=.*#KEY=$t/release.pub#" -e "s#^NEXT=.*#NEXT=$t/next.pub#" -e "s#^CHAIN_SECS=.*#CHAIN_SECS=2#" -e "s#^AGENT_USER=.*#AGENT_USER=nobody#" \
    -e "s#/tmp/cloudme-test#$t/tmp/cloudme-test#g" -e "s#/etc/cloudme-test#$t/etc/cloudme-test#g" "$src" > "$t/fetch.sh"
for want in "^PIN=$PINF\$" "\. $t/openwrt_release\$" "exec $t/init-stub start\$" "^KEY=$t/release.pub\$" "^AGENT_USER=nobody\$"; do
  grep -q "$want" "$t/fetch.sh" || { echo "FAIL fetch.sh no longer has a line that matches $want"; exit 1; }
done
# the binary directory is not inside a directory of the agent
grep -q "^DIR=$DIR\$" "$t/fetch.sh" || bad "fetch.sh keeps its files in '$(sed -n 's/^DIR=//p' "$t/fetch.sh")', not in $DIR (outside the agent's directories)"
# the package ships the release key the agent has built in
grep -qxF "$(tr -d '[:space:]' < "$(dirname "$0")/../../keys/release-ed25519.pub")" "$(dirname "$src")/../../share/cloudme-test/release-ed25519.pub" \
  || bad "the RAM package's release-ed25519.pub does not list the key of agent/keys/release-ed25519.pub"

cat > "$t/bin/uci" <<'EOF'
#!/bin/sh
# uci -q get cloudme-test.main.<option>: the value is the content of $CMT_T/uci.<option>
[ -f "$CMT_T/uci.${3##*.}" ] && cat "$CMT_T/uci.${3##*.}"
EOF
cat > "$t/bin/uclient-fetch" <<'EOF'
#!/bin/sh
# uclient-fetch -q -T N [--ca-certificate=FILE] -O FILE URL: serves $CMT_T/www (the default
# base) and $CMT_T/www2 (the mirror); anything else is unreachable. Every URL is recorded.
# When $CMT_T/swap.sh exists it runs first: it is the agent changing its directories
# in the middle of a download. When $CMT_T/chain-hang exists, the release key chain does
# not come (a server that never finishes). While $CMT_T/hold exists, the first download other than
# the chain to make the directory $CMT_T/held waits (a run held while another one goes on; the
# chain's download has a time limit in fetch.sh, the manifest's has none).
out=""
while [ $# -gt 0 ]; do
	case "$1" in
	-T) shift ;;
	-O) out=$2; shift ;;
	--ca-certificate=*) echo "ca $1" >> "$CMT_T/requests" ;;
	-q) ;;
	*) url=$1 ;;
	esac
	shift
done
echo "$url" >> "$CMT_T/requests"
[ -f "$CMT_T/swap.sh" ] && sh "$CMT_T/swap.sh"
case "$url" in
*/keys/release-chain.json) [ ! -f "$CMT_T/chain-hang" ] || sleep 30 ;;
*) if [ -f "$CMT_T/hold" ] && mkdir "$CMT_T/held" 2>/dev/null; then
	while [ -f "$CMT_T/hold" ]; do sleep 0.1; done
   fi ;;
esac
case "$url" in
https://dl.example.com/dl/*) f="$CMT_T/www/${url#https://dl.example.com/dl/}" ;;
https://mirror.example.net/dl/*) f="$CMT_T/www2/${url#https://mirror.example.net/dl/}" ;;
*) exit 1 ;;
esac
[ -f "$f" ] && cp "$f" "$out"
EOF
cat > "$t/bin/logger" <<'EOF'
#!/bin/sh
echo "$@" >> "$CMT_T/log"
EOF
cat > "$t/bin/jsonfilter" <<'EOF'
#!/bin/sh
# jsonfilter -i FILE -e EXPR for the expressions fetch.sh and in-fetch-chain.sh use: paths
# (@.a.b, @.a[3], [*] for every element) and @.artifacts[@.platform="P" && @.arch="A"].KEY; jq
# stands in for the real one: a string as it is, anything else as JSON, null as nothing, and
# no match (or only null) fails.
[ "$1" = -i ] && [ "$3" = -e ] || { echo "jsonfilter stub: unsupported call: $*" >&2; exit 2; }
e=$(printf '%s' "$4" | sed -e 's/^@\.artifacts\[@\.platform="\([^"]*\)" && @\.arch="\([^"]*\)"\]\.\(.*\)$/.artifacts[] | select(.platform == "\1" and .arch == "\2") | .\3/' \
	-e 's/^@\./\./' -e 's/\[\*\]/[]/g')
out=$(jq -r "$e | select(. != null) | if type == \"string\" then . else tojson end" "$2" 2>/dev/null) || exit 1
[ -n "$(jq "$e | select(. != null) | 1" "$2" 2>/dev/null)" ] || exit 1
printf '%s\n' "$out"
EOF
cat > "$t/bin/usign" <<'EOF'
#!/bin/sh
# usign -V -q -m MSG -p PUB -x SIG: signify reads the same files; MSG is noted in $CMT_T/usign.log
[ "$1 $2 $3 $5 $7" = "-V -q -m -p -x" ] || { echo "usign stub: unsupported call: $*" >&2; exit 2; }
echo "$4" >> "$CMT_T/usign.log"
# with $CMT_T/usign-revoke-fail it fails on a revocation (a check that fails now and then)
if [ -f "$CMT_T/usign-revoke-fail" ] && [ "$(head -c 17 "$4")" = cmt-key-revoke-v1 ]; then exit 1; fi
# with $CMT_T/usign-fail-text it fails on a message that holds the text in that file
if [ -s "$CMT_T/usign-fail-text" ] && grep -qF -f "$CMT_T/usign-fail-text" "$4"; then exit 1; fi
exec signify-openbsd -V -q -m "$4" -p "$6" -x "$8"
EOF
cat > "$t/bin/start-stop-daemon" <<'EOF'
#!/bin/sh
# start-stop-daemon -S -c USER -p PIDFILE -x PROGRAM -- ARGS: runs PROGRAM as USER (the pid
# file must not exist). $CMT_T/ssd-swap.sh, when there, runs first: the agent putting
# something else in the place of the file between fetch.sh's check and the read.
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
[ ! -e "$pidf" ] || { echo "start-stop-daemon stub: the pid file $pidf exists" >&2; exit 1; }
echo "$u $prog $*" >> "$CMT_T/ssd.log"
# how the reader was started: its stdin, its session, its open files
echo "stdin=$(readlink /proc/$$/fd/0) sid=$(cut -d' ' -f6 /proc/$$/stat) pid=$$ fds=$(ls /proc/$$/fd | sort -n | tr '\n' ' ')" >> "$CMT_T/ssd.env"
[ -f "$CMT_T/ssd-swap.sh" ] && sh "$CMT_T/ssd-swap.sh"
exec setpriv --reuid="$u" --regid="$(id -g "$u")" --clear-groups "$prog" "$@"
EOF
cat > "$t/init-stub" <<'EOF'
#!/bin/sh
echo "$@" > "$CMT_T/init.called"
EOF
real_sha256sum="$(command -v sha256sum)"
cat > "$t/bin/sha256sum" <<EOF
#!/bin/sh
# sha256sum: the real one, except that with \$CMT_T/sha256-fail it fails on its standard input
# (what fetch.sh's fpr sums; the downloads, named on the command line, are summed as ever)
if [ \$# = 0 ] && [ -f "\$CMT_T/sha256-fail" ]; then exit 1; fi
exec "$real_sha256sum" "\$@"
EOF
real_mv="$(command -v mv)"
cat > "$t/bin/mv" <<EOF
#!/bin/sh
# mv: the real one, except that with \$CMT_T/mv-fail a rename onto a chain.ok.* record fails
for last; do :; done
case "\$last" in */chain.ok.*) [ ! -f "\$CMT_T/mv-fail" ] || exit 1 ;; esac
exec "$real_mv" "\$@"
EOF
real_cat="$(command -v cat)"
cat > "$t/bin/cat" <<EOF
#!/bin/sh
# cat: the real one, except that with \$CMT_T/cat-fail reading a chain.ok.* record fails
for a; do case "\$a" in */chain.ok.*) [ ! -f "\$CMT_T/cat-fail" ] || exit 1 ;; esac; done
exec "$real_cat" "\$@"
EOF
real_awk="$(command -v awk)"
cat > "$t/bin/awk" <<EOF
#!/bin/sh
# awk: the real one, except that (the program is looked for among all the arguments: usign_b64
# gives -v want=N first)
# - with \$CMT_T/awk-short a dedupe ('!seen[\$0]++') of standard input ('-' last), and with
#   \$CMT_T/awk-short-any any dedupe, writes only its first line and still exits 0 (a write that
#   fell short);
# - with \$CMT_T/awk-killed the reader of chain documents (its program has 'function skip'), and
#   with \$CMT_T/awk-fpr-killed fpr's (it has '%03o'), is killed;
# - with \$CMT_T/awk-b64-fail-text usign_b64's (it has '69 100 99 109') is killed when what it reads
#   is the text of that file.
for last; do :; done
case "\$*" in *'!seen[\$0]++'*)
	if [ -f "\$CMT_T/awk-short-any" ] || { [ -f "\$CMT_T/awk-short" ] && [ "\$last" = - ]; }; then
		"$real_awk" "\$@" | head -n 1
		exit 0
	fi ;;
esac
if [ -f "\$CMT_T/awk-killed" ]; then
	case "\$*" in *'function skip'*) kill -9 \$\$ ;; esac
fi
if [ -f "\$CMT_T/awk-fpr-killed" ]; then
	case "\$*" in *'%03o'*) kill -9 \$\$ ;; esac
fi
if [ -s "\$CMT_T/awk-b64-fail-text" ]; then
	case "\$*" in *'69 100 99 109'*)
		in=\$(cat)
		[ "\$in" != "\$(cat "\$CMT_T/awk-b64-fail-text")" ] || kill -9 \$\$
		printf '%s\n' "\$in" | "$real_awk" "\$@"
		exit ;;
	esac
fi
exec "$real_awk" "\$@"
EOF
real_ls="$(command -v ls)"
cat > "$t/bin/ls" <<EOF
#!/bin/sh
# ls: the real one, except that with \$CMT_T/ls-fail it lists nothing and fails (a directory that can
# not be read), and with \$CMT_T/ls-vanish it lists everything but fails as BusyBox ls does when an
# entry is gone between reading the directory and its lstat (another run's w.PID)
[ ! -f "\$CMT_T/ls-fail" ] || exit 2
if [ -f "\$CMT_T/ls-vanish" ]; then
	"$real_ls" "\$@"
	echo "ls: w.99999: No such file or directory" >&2
	exit 1
fi
exec "$real_ls" "\$@"
EOF
real_tr="$(command -v tr)"
cat > "$t/bin/tr" <<EOF
#!/bin/sh
# tr: the real one, except that with \$CMT_T/tr-killed the check of a chain document's characters
# (tr -d with tab, newline, return and space to tilde) is killed
if [ -f "\$CMT_T/tr-killed" ] && [ "\$1 \$2" = "-d \\t\\n\\r -~" ]; then kill -9 \$\$; fi
exec "$real_tr" "\$@"
EOF
chmod +x "$t"/bin/* "$t/init-stub"

# The release key: a throwaway signify key. fetch.sh gets the 32 bytes of the public key
# (the form of agent/keys/release-ed25519.pub); signatures are the 64 bytes of a signify
# signature (the form of the manifests' signature fields). A second key signs what must be refused.
signify-openbsd -G -n -c "check-fetch release" -p "$t/k/release.pub" -s "$t/k/release.sec"
signify-openbsd -G -n -c "check-fetch other" -p "$t/k/other.pub" -s "$t/k/other.sec"
sed -n 2p "$t/k/release.pub" | base64 -d | tail -c 32 | base64 -w0 > "$t/release.pub"; echo >> "$t/release.pub"
sig() { # version channel arch sha size [secret key]: the release signature (proto.UpgradeMessage)
  printf 'cmt-upgrade-v1\n%s\n%s\nopenwrt\n%s\n%s\n%s' "$1" "$2" "$3" "$4" "$5" > "$t/k/msg"
  signify-openbsd -S -s "${6:-$t/k/release.sec}" -m "$t/k/msg" -x "$t/k/msg.sig"
  sed -n 2p "$t/k/msg.sig" | base64 -d | tail -c 64 | base64 -w0
}
art() { # arch sha size url signature [platform]: one artifact
  jq -nc --arg p "${6:-openwrt}" --arg a "$1" --arg s "$2" --argjson z "$3" --arg u "$4" --arg g "$5" \
    '{platform: $p, arch: $a, url: $u, sha256: $s, size: $z, signature: $g}'
}
good() { # arch sha size url version channel: an artifact with its right signature
  art "$1" "$2" "$3" "$4" "$(sig "$5" "$6" "$1" "$2" "$3")"
}
manifest() { # file version channel artifact...
  local f=$1 v=$2 c=$3; shift 3
  mkdir -p "$(dirname "$f")"
  printf '%s\n' "$@" | jq -s --arg v "$v" --arg c "$c" \
    '{schema: 1, version: $v, channel: $c, commit: "0000000000000000000000000000000000000000", artifacts: .}' > "$f"
}

sum() { sha256sum "$1" | cut -d' ' -f1; }
size() { wc -c < "$1" | tr -d ' '; }
ver_bin() { # dir version text: a build of that version
  mkdir -p "$1/agent/$2"; printf '%s\n' "$3" > "$1/agent/$2/bin-mipsle"
}
ver_bin "$t/www" v1.0.0 "agent build one"
ver_bin "$t/www" v1.2.0 "agent build two, a little longer"
ver_bin "$t/www" v1.3.0 "agent build three, a beta"
ver_bin "$t/www" v0.9.0 "agent build zero, an old one"
ver_bin "$t/www" v1.10.0 "agent build ten"
ver_bin "$t/www2" v1.0.0 "agent build from the mirror"
sha1="$(sum "$t/www/agent/v1.0.0/bin-mipsle")"; size1="$(size "$t/www/agent/v1.0.0/bin-mipsle")"
sha2="$(sum "$t/www/agent/v1.2.0/bin-mipsle")"; size2="$(size "$t/www/agent/v1.2.0/bin-mipsle")"
sha3="$(sum "$t/www/agent/v1.3.0/bin-mipsle")"; size3="$(size "$t/www/agent/v1.3.0/bin-mipsle")"
sha0="$(sum "$t/www/agent/v0.9.0/bin-mipsle")"; size0="$(size "$t/www/agent/v0.9.0/bin-mipsle")"
sha10="$(sum "$t/www/agent/v1.10.0/bin-mipsle")"; size10="$(size "$t/www/agent/v1.10.0/bin-mipsle")"
shaM="$(sum "$t/www2/agent/v1.0.0/bin-mipsle")"; sizeM="$(size "$t/www2/agent/v1.0.0/bin-mipsle")"
url1="$BASE/agent/v1.0.0/bin-mipsle"
# stable FILE [artifact for mipsle_softfloat]: the signed stable manifest of v1.0.0 (an amd64 build too)
stable() {
  manifest "$1" v1.0.0 stable "$(good amd64 "$(printf x | sha256sum | cut -d' ' -f1)" 7 "$BASE/agent/v1.0.0/bin-amd64" v1.0.0 stable)" \
    "${2:-$(good mipsle_softfloat "$sha1" "$size1" "$url1" v1.0.0 stable)}"
}
stable "$t/www/agent/stable.json"
manifest "$t/www2/agent/stable.json" v1.0.0 stable "$(good mipsle_softfloat "$shaM" "$sizeM" "$MIRROR/agent/v1.0.0/bin-mipsle" v1.0.0 stable)"
manifest "$t/www/agent/v1.2.0/manifest-stable.json" v1.2.0 stable "$(good mipsle_softfloat "$sha2" "$size2" "$BASE/agent/v1.2.0/bin-mipsle" v1.2.0 stable)"
manifest "$t/www/agent/v1.3.0/manifest-beta.json" v1.3.0 beta "$(good mipsle_softfloat "$sha3" "$size3" "$BASE/agent/v1.3.0/bin-mipsle" v1.3.0 beta)"
manifest "$t/www/agent/v0.9.0/manifest-stable.json" v0.9.0 stable "$(good mipsle_softfloat "$sha0" "$size0" "$BASE/agent/v0.9.0/bin-mipsle" v0.9.0 stable)"
manifest "$t/www/agent/v1.10.0/manifest-stable.json" v1.10.0 stable "$(good mipsle_softfloat "$sha10" "$size10" "$BASE/agent/v1.10.0/bin-mipsle" v1.10.0 stable)"
cp "$t/www/agent/stable.json" "$t/stable.good"

run() { PATH="$t/bin:$PATH" CMT_T="$t" timeout "$TMO" sh "${FETCH:-$t/fetch.sh}" "$@" 2>"$t/err"; }
# reset: nothing fetched, an empty agent directory (and a "victim" that must never change)
reset() {
  rm -rf "${t:?}/tmp" "${t:?}/etc" "${t:?}/victim" "$t/init.called" "$t"/uci.* "$t/swap.sh" "$t/ssd-swap.sh" "$t/real-pin" "$t/ssd.log" "$t/ssd.env"
  mkdir -p "$RUN" "$ETC" "$t/victim"; echo keep > "$t/victim/keep"
  : > "$t/requests"; : > "$t/log"
  printf "DISTRIB_ARCH='mipsel_24kc'\n" > "$t/openwrt_release"
  echo "$BASE" > "$t/uci.dl_base"
  cp "$t/stable.good" "$t/www/agent/stable.json"
}
requested() { grep -c "$1" "$t/requests" || true; }
is() { # description, actual, expected (a failure shows what the last run printed to stderr)
  [ "$2" = "$3" ] || { bad "$1: got '$2', want '$3'"; sed 's/^/     stderr: /' "$t/err"; }
}
status() { run "$@" && echo 0 || echo $?; }
pin() { printf '%s\n' "$@" > "$PINF"; }
logged() { grep -qF -- "$2" "$t/log" || bad "$1: no log line with '$2': $(cat "$t/log")"; }
victim_untouched() { # description: nothing but the sentinel is in the victim directory
  { [ "$(find "$t/victim" -mindepth 1 -printf '%f ')" = "keep " ] && [ "$(cat "$t/victim/keep")" = keep ]; } \
    || bad "$1: the victim directory changed: $(find "$t/victim" -mindepth 1 -printf '%f ')"
}
snap() { find "$RUN" "$ETC" -printf '%p %y %m %s %T@ %l\n' | sort; }
BIN1="agent build one"; BIN2="agent build two, a little longer"

# 1 and 2: first fetch from the signed stable manifest (it names mipsle_softfloat for mipsel_24kc)
reset
is "check before any fetch" "$(status check)" 1
is "first fetch" "$(status fetch)" 0
is "fetched binary" "$(cat "$DIR/cloudme-test-agent")" "$BIN1"
[ -x "$DIR/cloudme-test-agent" ] || bad "fetched binary is not executable"
is "recorded sha256" "$(cat "$DIR/sha256")" "$sha1"
is "recorded source" "$(cat "$DIR/source")" "$BASE v1.0.0"
is "the release key chain first" "$(sed -n 1p "$t/requests")" "$BASE/keys/release-chain.json"
is "the manifest" "$(sed -n 2p "$t/requests")" "$BASE/agent/stable.json"
is "mode of the binary directory" "$(stat -c %a "$DIR")" 755
is "check after fetch" "$(status check)" 0
: > "$t/requests"
is "second fetch" "$(status fetch)" 0
is "second fetch makes no request" "$(wc -c < "$t/requests" | tr -d ' ')" 0
[ ! -e "$DIR/cloudme-test-agent.part" ] || bad "partial download left behind"

# 3: a binary fetched from another base is stale, and the new base is recorded
echo "$MIRROR/" > "$t/uci.dl_base"
is "check after dl_base changed" "$(status check)" 1
is "fetch from the other base" "$(status fetch)" 0
is "binary from the mirror" "$(cat "$DIR/cloudme-test-agent")" "agent build from the mirror"
is "mirror source" "$(cat "$DIR/source")" "$MIRROR v1.0.0"
is "check on the mirror" "$(status check)" 0
echo "$BASE" > "$t/uci.dl_base"
is "check back on the first base" "$(status check)" 1
# without a dl_base option the download base is the public one
rm -f "$t/uci.dl_base"; : > "$t/requests"
is "default base has no stub" "$(status fetch)" 1
is "default base: the release key chain" "$(sed -n 1p "$t/requests")" "https://www.cloud.me/dl/keys/release-chain.json"
is "default base" "$(sed -n 2p "$t/requests")" "https://www.cloud.me/dl/agent/stable.json"

# 4: a pin of a newer version wins, through that version's own signed manifest; the first
# line of each field counts; the URL in the pin file is not used
reset
pin "VERSION=v1.2.0" "SHA256=$sha2" "URL=https://evil.example.org/x" "VERSION=v9.9.9" "SHA256=$sha1"
is "fetch with a pin" "$(status fetch)" 0
is "pinned binary" "$(cat "$DIR/cloudme-test-agent")" "$BIN2"
is "the pinned version's manifest" "$(requested "$BASE/agent/v1.2.0/manifest-stable.json")" 1
is "nothing requested from the pin's URL" "$(requested evil.example.org)" 0
is "source of the pinned build" "$(cat "$DIR/source")" "$BASE v1.2.0"
is "check with the pin" "$(status check)" 0
is "the pin is read as the agent's user" "$(cut -d' ' -f1-2 "$t/ssd.log" | sort -u)" "nobody /bin/dd"
# a pin for another build replaces what was fetched
pin "VERSION=v1.0.0" "SHA256=$sha1"
is "check after the pin names another build" "$(status check)" 1
is "fetch after the pin names the stable build" "$(status fetch)" 0
is "the stable build" "$(cat "$DIR/cloudme-test-agent")" "$BIN1"
# a version only on the beta channel is found through its manifest-beta.json
reset; pin "VERSION=v1.3.0" "SHA256=$sha3"
is "fetch with a pin of a beta" "$(status fetch)" 0
is "the beta build" "$(cat "$DIR/cloudme-test-agent")" "agent build three, a beta"
# versions are compared as numbers: v1.10.0 is newer than v1.9.0
reset
manifest "$t/www/agent/stable.json" v1.9.0 stable "$(good mipsle_softfloat "$sha1" "$size1" "$url1" v1.9.0 stable)"
pin "VERSION=v1.10.0" "SHA256=$sha10"
is "fetch with a pin of v1.10.0 over a stable v1.9.0" "$(status fetch)" 0
is "v1.10.0 is newer than v1.9.0" "$(cat "$DIR/cloudme-test-agent")" "agent build ten"

# 5: a pin that is not used: the stable build instead, and a log line
want_stable() { # description: the stable build was fetched, and the pin was ignored with a log line
  is "$1: the stable build" "$(cat "$DIR/cloudme-test-agent" 2>/dev/null)" "$BIN1"
  grep -q "ignoring $PINF" "$t/log" || bad "$1: no log line about the ignored pin: $(cat "$t/log")"
}
reset; pin "VERSION=v0.9.0" "SHA256=$sha0"
is "fetch with a pin of an older version" "$(status fetch)" 0
want_stable "an older version than the stable one (a downgrade)"
logged "an older pin" "names v0.9.0, older than the stable v1.0.0"
is "no manifest of the older version is requested" "$(requested v0.9.0)" 0
# The center has had the agent go back from the version stable.json names: the older pin counts,
# through that version's own signed manifest, for the 7 days the agent accepts it, and only as
# long as stable.json names that very version.
back() { printf '%s\n' "VERSION=v1.0.0" "FROM=v0.9.0" "$@" > "$PINF.back"; }
in_days() { echo $(($(date +%s) + $1 * 86400)); }
old_manifest() {
  mkdir -p "$t/www/agent/v0.9.0"
  manifest "$t/www/agent/v0.9.0/manifest-stable.json" v0.9.0 stable \
    "$(good mipsle_softfloat "$sha0" "$size0" "$BASE/agent/v0.9.0/bin-mipsle" v0.9.0 stable)"
}
reset; old_manifest; pin "VERSION=v0.9.0" "SHA256=$sha0"; back "UNTIL=$(in_days 6)" "TAKEN=v0.8.0 v1.0.0"
is "fetch after the stable version was taken back" "$(status fetch)" 0
is "the version it went back to" "$(cat "$DIR/cloudme-test-agent" 2>/dev/null)" "$(cat "$t/www/agent/v0.9.0/bin-mipsle")"
is "its source" "$(cat "$DIR/source")" "$BASE v0.9.0"
is "check after going back" "$(status check)" 0
logged "going back" "the stable v1.0.0 was taken back here: starting v0.9.0"
for what in "UNTIL=$(in_days -1)|TAKEN=v1.0.0" "UNTIL=$(in_days 8)|TAKEN=v1.0.0" "UNTIL=|TAKEN=v1.0.0" "UNTIL=99999999999|TAKEN=v1.0.0" \
  "UNTIL=1x|TAKEN=v1.0.0" "UNTIL=$(in_days 6)|TAKEN=" "UNTIL=$(in_days 6)|TAKEN=v1.0.01 xv1.0.0 v1.1.0" "TAKEN=v1.0.0"; do
  reset; old_manifest; pin "VERSION=v0.9.0" "SHA256=$sha0"
  IFS='|' read -r b1 b2 <<<"$what"; back "$b1" "$b2"
  is "fetch with an older pin and '$what'" "$(status fetch)" 0
  want_stable "an older pin and '$what'"
done
reset; old_manifest; pin "VERSION=v0.9.0" "SHA256=$sha0"; back "UNTIL=$(in_days 6)" "TAKEN=v1.0.0"
mv "$PINF.back" "$t/victim/back"; ln -s "$t/victim/back" "$PINF.back"
is "fetch with a link in place of the record" "$(status fetch)" 0
want_stable "a link in place of the record of what was taken back"
reset; pin "VERSION=v1.2.0" "SHA256=$sha1"
is "fetch with a pin whose sha256 is not the signed one" "$(status fetch)" 0
want_stable "a pin whose sha256 is not the signed one"
reset; pin "VERSION=v1.5.0" "SHA256=$sha2"
is "fetch with a pin of a version without a manifest" "$(status fetch)" 0
want_stable "a pin of a version without a signed manifest"
for v in v2 1.2.0 v1.2.0-rc.1 v01.2.0 "v1.2.0;x" "v1.2.0/../x" "v1.2.0.1"; do
  reset; pin "VERSION=$v" "SHA256=$sha2"
  is "fetch with the pin version '$v'" "$(status fetch)" 0
  is "the pin version '$v' is not used" "$(cat "$DIR/cloudme-test-agent" 2>/dev/null)" "$BIN1"
done
reset; pin "VERSION=v1.2.0" "SHA256=nothex"
is "fetch with a pin without a hash" "$(status fetch)" 0
want_stable "a pin without a hash"
# a pinned version whose manifest names another file than the agent got: the signed one is fetched
reset; pin "VERSION=v1.2.0" "SHA256=$sha2"
manifest "$t/www/agent/v1.2.0/manifest-stable.json" v1.2.0 stable \
  "$(good mipsle_softfloat "$sha2" "$size2" "$BASE/agent/v1.2.0/bin-mipsle" v1.2.0 stable)"
is "fetch with a pin of a signed version" "$(status fetch)" 0
is "the build of the pinned version" "$(cat "$DIR/cloudme-test-agent")" "$BIN2"

# 6: what is refused, and what is left behind
gone() { # description: no binary, no partial download, no records
  { [ ! -e "$DIR/cloudme-test-agent" ] && [ ! -e "$DIR/cloudme-test-agent.part" ] && [ ! -e "$DIR/sha256" ]; } \
    || bad "$1: something was left behind"
}
reset
printf 'tampered\n' > "$t/www/agent/v1.0.0/bin-mipsle.bad"
stable "$t/www/agent/stable.json" "$(good mipsle_softfloat "$sha1" "$size1" "$BASE/agent/v1.0.0/bin-mipsle.bad" v1.0.0 stable)"
is "wrong sha256" "$(status fetch)" 1; gone "wrong sha256"
stable "$t/www/agent/stable.json" "$(good mipsle_softfloat "$sha1" 9999 "$url1" v1.0.0 stable)"
is "wrong size" "$(status fetch)" 1; gone "wrong size"
# signatures: by another key, over other fields, of another architecture, none, malformed
: > "$t/requests"
for a in "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.0 stable mipsle_softfloat "$sha1" "$size1" "$t/k/other.sec")")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.0 beta mipsle_softfloat "$sha1" "$size1")")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.1 stable mipsle_softfloat "$sha1" "$size1")")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.0 stable mips_softfloat "$sha1" "$size1")")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.0 stable mipsle_softfloat "$sha2" "$size1")")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.0 stable mipsle_softfloat "$sha1" "$((size1 + 1))")")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "bm90IGEgc2lnbmF0dXJl")" \
         "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.0 stable mipsle_softfloat "$sha1" "$size1")" linux)"; do
  stable "$t/www/agent/stable.json" "$a"; : > "$t/log"
  is "a bad signature ($a)" "$(status fetch)" 1; gone "a bad signature"
done
# (and the release key chain, asked for first at every attempt: none is published here)
is "nothing but the manifest and the key chain is fetched when the signature is bad" \
  "$(grep -vc 'stable.json$\|keys/release-chain.json$' "$t/requests" || true)" 0
grep -q "bad release signature\|no openwrt mipsle_softfloat build" "$t/log" || bad "no log line about the bad signature: $(cat "$t/log")"
# the release key is missing or broken
reset; mv "$t/release.pub" "$t/release.pub.keep"
is "no release key" "$(status fetch)" 1; gone "no release key"
logged "no release key" "no usable release key"
echo "c2hvcnQ=" > "$t/release.pub"
is "a release key of the wrong length" "$(status fetch)" 1; gone "a release key of the wrong length"
# a key rotation: the package lists the old key and the new one, one per line; a signature by
# either is accepted (the last line need not end with a newline), by neither is not
other="$(sed -n 2p "$t/k/other.pub" | base64 -d | tail -c 32 | base64 -w0)"
{ echo "$other"; cat "$t/release.pub.keep"; } > "$t/release.pub"
is "the release key on the second line" "$(status fetch)" 0
reset; { cat "$t/release.pub.keep"; printf '%s' "$other"; } > "$t/release.pub"
is "the release key on the first line" "$(status fetch)" 0
reset; printf '%s' "$(cat "$t/release.pub.keep")" > "$t/release.pub"
is "a key file without a final newline" "$(status fetch)" 0
reset; echo "$other" > "$t/release.pub"
is "only another key" "$(status fetch)" 1; gone "only another key"
mv "$t/release.pub.keep" "$t/release.pub"
# URLs: outside the base, .., an escape, a query, a fragment (signed: the signature does not cover the URL)
for u in "https://evil.example.org/agent/v1.0.0/bin-mipsle" "$BASE/agent/../../bin-mipsle" "$BASE/agent/%2e%2e/%2e%2e/bin-mipsle" \
         "$BASE/agent/v1.0.0/bin-mipsle?x=1" "$BASE/agent/v1.0.0/bin-mipsle#x" "$BASE/agent/v1.0.0/bin mipsle"; do
  reset; stable "$t/www/agent/stable.json" "$(good mipsle_softfloat "$sha1" "$size1" "$u" v1.0.0 stable)"
  is "URL $u" "$(status fetch)" 1
  is "no request for $u" "$(grep -cvF -e "$BASE/agent/stable.json" -e "$BASE/keys/release-chain.json" "$t/requests" || true)" 0
  logged "URL $u" "refusing download URL $u"
done
# fields: a channel that is not stable in stable.json, a bad sha256, a bad or too large size, a bad version
reset
manifest "$t/www/agent/stable.json" v1.0.0 beta "$(good mipsle_softfloat "$sha1" "$size1" "$url1" v1.0.0 beta)"
is "stable.json of the beta channel" "$(status fetch)" 1; gone "stable.json of the beta channel"
stable "$t/www/agent/stable.json" "$(good mipsle_softfloat "NOTAHASH" "$size1" "$url1" v1.0.0 stable)"
is "bad sha256 in the manifest" "$(status fetch)" 1
stable "$t/www/agent/stable.json" "$(good mipsle_softfloat "$sha1" 67108865 "$url1" v1.0.0 stable)"
: > "$t/requests"
is "a build larger than 64 MiB" "$(status fetch)" 1
is "nothing larger than 64 MiB is downloaded" "$(requested bin-mipsle)" 0
stable "$t/www/agent/stable.json" "$(good mipsle_softfloat "$sha1" 0 "$url1" v1.0.0 stable)"
is "size 0" "$(status fetch)" 1
manifest "$t/www/agent/stable.json" "v1.0.0'" stable "$(good mipsle_softfloat "$sha1" "$size1" "$url1" "v1.0.0'" stable)"
is "a bad version" "$(status fetch)" 1
# two entries for the architecture
stable "$t/www/agent/stable.json" "$(good mipsle_softfloat "$sha1" "$size1" "$url1" v1.0.0 stable)"
jq '.artifacts += [.artifacts[1]]' "$t/www/agent/stable.json" > "$t/two.json" && mv "$t/two.json" "$t/www/agent/stable.json"
is "two entries for the architecture" "$(status fetch)" 1
# a manifest that is not JSON, and one larger than 1 MiB (not read to the end)
echo "not json" > "$t/www/agent/stable.json"
is "a manifest that is not JSON" "$(status fetch)" 1
{ cat "$t/stable.good"; head -c 1100000 /dev/zero | tr '\0' ' '; } > "$t/www/agent/stable.json"
is "a manifest larger than 1 MiB" "$(status fetch)" 1
logged "a manifest larger than 1 MiB" "download of $BASE/agent/stable.json failed"
cp "$t/stable.good" "$t/www/agent/stable.json"
# a pinned version whose own manifest is signed by another key
reset; pin "VERSION=v1.2.0" "SHA256=$sha2"
manifest "$t/www/agent/v1.2.0/manifest-stable.json" v1.2.0 stable \
  "$(art mipsle_softfloat "$sha2" "$size2" "$BASE/agent/v1.2.0/bin-mipsle" "$(sig v1.2.0 stable mipsle_softfloat "$sha2" "$size2" "$t/k/other.sec")")"
is "fetch with a pin whose manifest has a bad signature" "$(status fetch)" 0
want_stable "a pin whose manifest has a bad signature"
manifest "$t/www/agent/v1.2.0/manifest-stable.json" v1.2.0 stable "$(good mipsle_softfloat "$sha2" "$size2" "$BASE/agent/v1.2.0/bin-mipsle" v1.2.0 stable)"
# a pinned version whose manifest is that of another version
reset; pin "VERSION=v1.2.0" "SHA256=$sha2"
cp "$t/www/agent/v1.2.0/manifest-stable.json" "$t/m12"; cp "$t/www/agent/v1.10.0/manifest-stable.json" "$t/www/agent/v1.2.0/manifest-stable.json"
is "fetch with a pin whose manifest is of another version" "$(status fetch)" 0
want_stable "a pin whose manifest is of another version"
mv "$t/m12" "$t/www/agent/v1.2.0/manifest-stable.json"
# architectures
reset
printf "DISTRIB_ARCH='arm_xscale'\n" > "$t/openwrt_release"
is "unsupported architecture" "$(status fetch)" 1
# 32-bit x86: the 386 build needs SSE2, which only i386_pentium4 routers have (not x86/legacy, geode)
for da in i386_pentium-mmx i486_generic i686_generic; do
  printf "DISTRIB_ARCH='%s'\n" "$da" > "$t/openwrt_release"; : > "$t/log"
  is "$da is unsupported" "$(status fetch)" 1
  logged "$da" "unsupported architecture $da"
done
printf "DISTRIB_ARCH='i386_pentium4'\n" > "$t/openwrt_release"; : > "$t/log"
is "i386_pentium4: no 386 entry in this manifest" "$(status fetch)" 1
logged "i386_pentium4 is looked up as 386" "no openwrt 386 build"
printf "DISTRIB_ARCH='mips_24kc'\n" > "$t/openwrt_release"
is "no build for the architecture in the manifest" "$(status fetch)" 1
rm -f "$t/www/agent/stable.json"
printf "DISTRIB_ARCH='mipsel_24kc'\n" > "$t/openwrt_release"
is "no stable.json" "$(status fetch)" 1
cp "$t/stable.good" "$t/www/agent/stable.json"
echo "http://dl.example.com/dl" > "$t/uci.dl_base"
: > "$t/requests"
is "dl_base without https" "$(status fetch)" 1
is "nothing requested without https" "$(wc -c < "$t/requests" | tr -d ' ')" 0

# 7: extra_ca is passed on to the downloader
reset
echo "/etc/cloudme-test/ca.pem" > "$t/uci.extra_ca"
is "fetch with extra_ca" "$(status fetch)" 0
grep -q '^ca --ca-certificate=/etc/cloudme-test/ca.pem$' "$t/requests" || bad "extra_ca was not handed to uclient-fetch"

# 8: nothing is written to, removed from or followed in the directories of the agent. They
# hold links to a victim directory in place of everything the script could touch (a pkg
# directory, every file name the script uses, the state directory), and the agent swaps
# them again in the middle of every download.
plant() {
  local f
  for f in pkg bin; do ln -s "$t/victim" "$RUN/$f"; done
  for f in cloudme-test-agent cloudme-test-agent.part sha256 source stable.json pin.json pin; do ln -s "$t/victim/$f" "$RUN/$f"; done
  ln -s "$t/victim" "$ETC/state"; ln -s "$t/victim/identity.json" "$ETC/identity.json"
}
for mode in stable pin; do
  reset
  [ "$mode" = pin ] && pin "VERSION=v1.2.0" "SHA256=$sha2"
  plant; before="$(snap)"
  is "$mode: fetch with links planted in the agent's directories" "$(status fetch)" 0
  is "$mode: the binary" "$(cat "$DIR/cloudme-test-agent")" "$([ "$mode" = pin ] && echo "$BIN2" || echo "$BIN1")"
  is "$mode: check" "$(status check)" 0
  is "$mode: second fetch" "$(status fetch)" 0
  [ "$(snap)" = "$before" ] || { bad "$mode: fetch.sh changed the agent's directories"; diff <(echo "$before") <(snap) | sed 's/^/     /' || true; }
  victim_untouched "$mode: links planted in the agent's directories"
  # the agent swaps its directories for links while the download runs
  reset
  [ "$mode" = pin ] && pin "VERSION=v1.2.0" "SHA256=$sha2"
  cat > "$t/swap.sh" <<EOF
for f in pkg bin; do rm -rf "$RUN/\$f"; ln -s "$t/victim" "$RUN/\$f"; done
for f in cloudme-test-agent cloudme-test-agent.part sha256 source stable.json pin.json; do rm -rf "$RUN/\$f"; ln -s "$t/victim/\$f" "$RUN/\$f"; done
rm -rf "$ETC/state"; ln -s "$t/victim" "$ETC/state"
EOF
  is "$mode: fetch while the agent swaps its directories" "$(status fetch)" 0
  is "$mode: the binary after the swaps" "$(cat "$DIR/cloudme-test-agent")" "$([ "$mode" = pin ] && echo "$BIN2" || echo "$BIN1")"
  is "$mode: recorded sha256 after the swaps" "$(cat "$DIR/sha256")" "$([ "$mode" = pin ] && echo "$sha2" || echo "$sha1")"
  victim_untouched "$mode: the agent swapping its directories during the download"
done
# the agent's directories need not exist, and fetch does not make them
reset; rm -rf "$RUN" "$ETC"
is "fetch without the agent's directories" "$(status fetch)" 0
{ [ ! -e "$RUN" ] && [ ! -e "$ETC" ]; } || bad "fetch.sh made a directory of the agent"

# 9: what is in the place of the binary directory is never followed or entered
reset
ln -s "$t/victim" "$DIR"
is "fetch through a planted link" "$(status fetch)" 0
{ [ ! -L "$DIR" ] && [ -d "$DIR" ]; } || bad "the planted link was kept"
is "mode of the new directory" "$(stat -c %a "$DIR")" 755
victim_untouched "a link in place of the binary directory"
reset
ln -s "$t/victim/missing" "$DIR"
is "fetch through a dangling link" "$(status fetch)" 0
victim_untouched "a dangling link in place of the binary directory"
reset
echo "not a directory" > "$DIR"
is "fetch over a file" "$(status fetch)" 0
{ [ ! -L "$DIR" ] && [ -d "$DIR" ]; } || bad "the file was kept"
reset
mkdir -p "$DIR"
for f in sha256 source cloudme-test-agent.part stable.json release.msg release.pub release.sig; do ln -s "$t/victim/target" "$DIR/$f"; done
is "fetch over planted links" "$(status fetch)" 0
[ ! -e "$t/victim/target" ] || bad "a file was written through a planted link"
{ [ -f "$DIR/sha256" ] && [ ! -L "$DIR/sha256" ] && [ -f "$DIR/source" ] && [ ! -L "$DIR/source" ]; } || bad "the records are not regular files"
# a directory of somebody else is neither entered nor removed
if [ "$(id -u)" = 0 ]; then
  reset
  mkdir -p "$DIR/inner"; echo precious > "$DIR/inner/file"; echo planted > "$DIR/cloudme-test-agent"
  chown -R 377:377 "$DIR"
  is "fetch with a directory of somebody else" "$(status fetch)" 1
  is "check with a directory of somebody else" "$(status check)" 1
  [ "$(cat "$DIR/inner/file" 2>/dev/null)" = precious ] && [ "$(cat "$DIR/cloudme-test-agent" 2>/dev/null)" = planted ] \
    || bad "a directory of somebody else was changed"
  logged "a directory of somebody else" "belongs to someone else"
  is "no request is made then" "$(wc -c < "$t/requests" | tr -d ' ')" 0
else
  echo "check-fetch: skipped the directory of somebody else (chown needs root)"
fi

# 10: the pin file is read only when it is a regular file, as the agent's user, only its
# first 4 KiB, and for at most 3 seconds
valid_pin() { printf 'VERSION=v1.2.0\nSHA256=%s\n' "$sha2"; }
TMO=12   # a regression that blocks on a FIFO hangs here, and fails after 12 seconds
reset; valid_pin > "$t/real-pin"; ln -s "$t/real-pin" "$PINF"
is "fetch with a pin that is a link" "$(status fetch)" 0
want_stable "a pin that is a link"
reset; ln -s "$t/missing-pin" "$PINF"
is "fetch with a pin that is a dangling link" "$(status fetch)" 0
reset; mkfifo "$PINF"
is "fetch with a pin that is a FIFO" "$(status fetch)" 0
want_stable "a pin that is a FIFO"
is "check with a pin that is a FIFO" "$(status check)" 0
is "loop with a pin that is a FIFO" "$(status loop)" 0
reset; mkdir "$PINF"
is "fetch with a pin that is a directory" "$(status fetch)" 0
want_stable "a pin that is a directory"
# the agent puts something else in the place of the pin between the check and the read: a
# FIFO (the read is given up after 3 seconds), a link to a file only root can read, a link to
# a device (nothing is read as root through it)
valid_pin > "$t/root-only-pin"; chmod 0600 "$t/root-only-pin"
for how in "mkfifo $PINF" "ln -s $t/root-only-pin $PINF" "ln -s /dev/zero $PINF"; do
  reset; valid_pin > "$PINF"
  printf 'rm -f %s && %s\n' "$PINF" "$how" > "$t/ssd-swap.sh"
  start=$(date +%s)
  is "fetch with the pin swapped for '$how' after the check" "$(status fetch)" 0
  want_stable "the pin swapped for '$how' after the check"
  [ $(($(date +%s) - start)) -le 9 ] || bad "the pin swapped for '$how': fetch took $(($(date +%s) - start)) s"
done
[ "$(id -u)" != 0 ] || [ -n "$(sed -n 2p "$t/root-only-pin")" ] || bad "the root-only pin changed"
rm -f "$t/ssd-swap.sh"
TMO=20
# the first 4 KiB are read: a valid pin followed by a megabyte is read, one that starts after 8 KiB is not
reset; { valid_pin; head -c 1048576 /dev/zero | tr '\0' y; echo; } > "$PINF"
is "fetch with a pin followed by a megabyte" "$(status fetch)" 0
is "the pin before the megabyte is used" "$(cat "$DIR/cloudme-test-agent")" "$BIN2"
reset; { head -c 8192 /dev/zero | tr '\0' y; echo; valid_pin; } > "$PINF"
is "fetch with a pin that starts after 8 KiB" "$(status fetch)" 0
is "the pin after 8 KiB is not read" "$(cat "$DIR/cloudme-test-agent")" "$BIN1"
# the reader runs in a session of its own (no controlling terminal), with stdin /dev/null and
# none of the other files of the script open (here fd 5, which the caller of fetch.sh has open)
reset; valid_pin > "$PINF"; rm -f "$t/ssd.env"
exec 5>"$t/fd5"
is "fetch with fd 5 open" "$(status fetch)" 0
exec 5>&-
env="$(head -n 1 "$t/ssd.env")"
case "$env" in "stdin=/dev/null "*) ;; *) bad "the reader's stdin is not /dev/null: $env" ;; esac
sid="$(sed -n 's/.* sid=\([0-9]*\) .*/\1/p' <<< "$env")"; rpid="$(sed -n 's/.* pid=\([0-9]*\) .*/\1/p' <<< "$env")"
{ [ -n "$sid" ] && [ "$sid" = "$rpid" ]; } || bad "the reader is not in a session of its own: $env"
case " $(sed -n 's/.* fds=//p' <<< "$env") " in *" 5 "*) bad "the reader has fd 5 of its caller open: $env" ;; esac
# the two lines of a pin come from one reading of the file
reset; valid_pin > "$PINF"
is "fetch with a plain pin" "$(status fetch)" 0
is "the plain pin is used" "$(cat "$DIR/cloudme-test-agent")" "$BIN2"
victim_untouched "reading the pin"
[ ! -e "$DIR/pin" ] || bad "the copy of the pin file was left in $DIR"

# Without setsid (OpenWrt 23.05 and older) the pin is read by a detached dd (start-stop-daemon
# -b) as the agent's user, into a file of that user in a directory of root's that the user can
# only pass through (0711), gone afterwards; the swaps of the pin end as above, a FIFO after 3 s.
sed 's/command -v setsid /command -v cmt-test-no-setsid /' "$t/fetch.sh" > "$t/fetch-nosetsid.sh"
grep -q 'command -v cmt-test-no-setsid ' "$t/fetch-nosetsid.sh" || bad "fetch.sh no longer looks for setsid"
FETCH="$t/fetch-nosetsid.sh"
reset; valid_pin > "$PINF"
is "fetch with a pin, without setsid" "$(status fetch)" 0
is "the pin is used, without setsid" "$(cat "$DIR/cloudme-test-agent")" "$BIN2"
grep -qE "^detached nobody /bin/dd if=$PINF of=$t/tmp/cloudme-test-read\.[A-Za-z0-9]+/out bs=4096 count=1 dir=711 owner=0 out=nobody\$" "$t/ssd.log" \
  || bad "without setsid the pin is not read by a detached dd as nobody: $(cat "$t/ssd.log")"
[ -z "$(ls -d "$t"/tmp/cloudme-test-read.* 2>/dev/null)" ] || bad "without setsid: the reader's directory was left behind"
victim_untouched "reading the pin without setsid"
for how in "mkfifo $PINF" "ln -s $t/root-only-pin $PINF" "ln -s /dev/zero $PINF"; do
  reset; valid_pin > "$PINF"
  printf 'rm -f %s && %s\n' "$PINF" "$how" > "$t/ssd-swap.sh"
  start=$(date +%s)
  is "fetch with the pin swapped for '$how', without setsid" "$(status fetch)" 0
  want_stable "the pin swapped for '$how', without setsid"
  [ $(($(date +%s) - start)) -le 9 ] || bad "the pin swapped for '$how', without setsid: fetch took $(($(date +%s) - start)) s"
  if grep -las -- "if=$PINF" /proc/[0-9]*/cmdline >/dev/null; then bad "the pin swapped for '$how', without setsid: a reader is left"; fi
  [ -z "$(ls -d "$t"/tmp/cloudme-test-read.* 2>/dev/null)" ] || bad "the pin swapped for '$how', without setsid: the reader's directory was left behind"
done
rm -f "$t/ssd-swap.sh"
FETCH=""

# 11: loop starts the service once the binary is there; a bad argument is a usage error
reset
is "loop" "$(status loop)" 0
is "loop starts the service" "$(cat "$t/init.called")" "start"
is "binary after loop" "$(cat "$DIR/cloudme-test-agent")" "$BIN1"
is "usage" "$(status bogus)" 2

# 12: the release key chain. At every attempt fetch.sh first asks <base>/keys/release-chain.json
# (at most 64 KiB and CHAIN_SECS seconds, 2 here) and walks it from the package's keys: the first
# link only to the key the package commits to (its release-ed25519-next.pub, here k2's), later
# ones along the next of the link before, at most 16, never into a fork; revocations take keys
# back, the package's own as well. A chain so verified decides which keys sign. What it was made
# of stays in /tmp/cloudme-test-pkg/chain.ok for the rest of the boot: a later attempt whose
# fetch fails, or that gets an older chain, takes no revocation back. Without a chain verified in
# this boot the package's keys sign, as before v1.5. Throwaway signify keys: release (the
# package's), k2 (committed to), k3, x (a key nobody committed to) and c1 to c17.
grep -q "^NEXT=$t/next.pub\$" "$t/fetch.sh" || bad "fetch.sh has no line NEXT=... (the committed next release key) to point at a test file"
grep -q "^CHAIN_SECS=2\$" "$t/fetch.sh" || bad "fetch.sh has no line CHAIN_SECS=... (how long the chain may take) to shorten"
for k in k2 k3 x; do signify-openbsd -G -n -c "check-fetch $k" -p "$t/k/$k.pub" -s "$t/k/$k.sec"; done
kpub() { sed -n 2p "$t/k/$1.pub" | base64 -d | tail -c 32 | base64 -w0; }
kfp() { sed -n 2p "$t/k/$1.pub" | base64 -d | tail -c 32 | sha256sum | cut -d' ' -f1; }
ksign() { # key file: the 64 bytes of that key's signature of the file, in base64
  signify-openbsd -S -s "$t/k/$1.sec" -m "$2" -x "$2.sig" && sed -n 2p "$2.sig" | base64 -d | tail -c 64 | base64 -w0
}
mklink() { # seq from to next old_until: a link signed by both keys (next: the name of a key, or "")
  local nx=""
  [ -z "$4" ] || nx="$(kfp "$4")"
  printf 'cmt-key-link-v1\n%s\n%s\n%s\n%s\n%s' "$1" "$(kpub "$2")" "$(kpub "$3")" "$nx" "$5" > "$t/k/link.msg"
  jq -nc --argjson s "$1" --arg f "$(kpub "$2")" --arg to "$(kpub "$3")" --arg n "$nx" --argjson u "$5" \
    --arg so "$(ksign "$2" "$t/k/link.msg")" --arg sn "$(ksign "$3" "$t/k/link.msg")" \
    '{seq: $s, from: $f, to: $to, next: $n, old_until: $u, sig_old: $so, sig_new: $sn}'
}
mkrevoke() { # key by: the revocation of key, signed by by
  printf 'cmt-key-revoke-v1\n%s' "$(kpub "$1")" > "$t/k/revoke.msg"
  jq -nc --arg k "$(kpub "$1")" --arg b "$(kpub "$2")" --arg s "$(ksign "$2" "$t/k/revoke.msg")" '{key: $k, by: $b, sig: $s}'
}
serve_chain() { # links revoked (JSON arrays): the chain document of the default base
  mkdir -p "$t/www/keys"
  jq -n --argjson l "$1" --argjson r "${2:-[]}" '{schema: 1, links: $l, revoked: $r}' > "$t/www/keys/release-chain.json"
}
signed_by() { # key: the stable manifest of v1.0.0, its mipsle build signed by that key
  stable "$t/www/agent/stable.json" "$(art mipsle_softfloat "$sha1" "$size1" "$url1" "$(sig v1.0.0 stable mipsle_softfloat "$sha1" "$size1" "$t/k/$1.sec")")"
}
cp "$t/release.pub" "$t/release.pub.pkg"
creset() { # reset; the package lists its key and commits to k2; no chain is served
  reset
  rm -rf "$t/www/keys"
  cp "$t/release.pub.pkg" "$t/release.pub"
  { kpub k2; echo; } > "$t/next.pub"
}
chainreq() { requested 'keys/release-chain.json$'; }
CHURL="$BASE/keys/release-chain.json"
# again: the next attempt of the same boot has to fetch again. The requests noted so far are
# dropped: the uclient-fetch stub appends to that file under fetch.sh's ulimit -f of the download,
# which for the tiny test binaries is one block (512 bytes), so a long file would kill the stub
# (File size limit exceeded) when the binary is fetched.
again() { rm -f "$DIR/cloudme-test-agent"; : > "$t/requests"; }
found() { cat "$DIR/chain.pub" 2>/dev/null || true; } # the keys the chain led to, one per line
PKG="$(cat "$t/release.pub.pkg")"
L12="$(mklink 2 release k2 k3 1800000000)"   # committed to by the package; commits to k3
L23="$(mklink 3 k2 k3 "" 1800000000)"         # committed to by L12; commits to nothing
L12b="$(mklink 2 release k2 k3 1900000000)"  # from the package's key to k2 as well, but another link
L1x="$(mklink 2 release x "" 1800000000)"    # to a key the package did not commit to

# no chain published (404): the package's key, as before v1.5, after the one request
creset
is "chain: none published, a manifest of the package's key" "$(status fetch)" 0
is "chain: none published, asked for once" "$(chainreq)" 1
logged "chain: none published" "$CHURL: not fetched; the release keys of the package count"
is "chain: none published, nothing kept for the boot" "$(find "$DIR" -maxdepth 1 -name 'chain.ok*' | wc -l | tr -d ' ')" 0
# a chain that leads on from the package's key: its manifest still counts
creset; serve_chain "[$L12]"
is "chain: a manifest signed by the package's key, the chain leading on" "$(status fetch)" 0
is "chain: asked for although the package's key made the signature" "$(chainreq)" 1
logged "chain: adopted" "$CHURL: adopted, 2 release keys"
# signed by k2: the link from the package's key, committed to, leads there
creset; serve_chain "[$L12]"; signed_by k2
is "chain: a manifest signed by k2, the package linked to k2" "$(status fetch)" 0
is "chain: the binary of the manifest signed by k2" "$(cat "$DIR/cloudme-test-agent")" "$BIN1"
is "chain: asked for once" "$(chainreq)" 1
is "chain: the keys it led to (the head first)" "$(found)" "$(kpub k2; echo; echo "$PKG")"
logged "chain: k2" "the release key chain leads from $PKG to $(kpub k2)"
is "chain: check after a fetch through the chain" "$(status check)" 0
# signed by k3: two links, the second as the first committed (the order in the file does not matter)
creset; serve_chain "[$L23,$L12]"; signed_by k3
is "chain: a manifest signed by k3, two links on" "$(status fetch)" 0
is "chain: the keys of two links" "$(found)" "$(kpub k3; echo; kpub k2; echo; echo "$PKG")"
# no chain to fetch (404): k2 is nobody's
creset; signed_by k2
is "chain: no chain to fetch" "$(status fetch)" 1; gone "chain: no chain to fetch"
logged "chain: no chain to fetch" "$CHURL: not fetched; the release keys of the package count"
logged "chain: no chain to fetch" "bad release signature for openwrt mipsle_softfloat v1.0.0"
is "chain: nothing but the manifest and the chain is fetched without a chain" "$(grep -vc 'stable.json$\|keys/release-chain.json$' "$t/requests" || true)" 0
# a link to a key the package did not commit to (whoever holds the package's key can make one): refused
creset; serve_chain "[$L1x]"; signed_by x
is "chain: a link to a key the package did not commit to" "$(status fetch)" 1; gone "chain: a link to a key the package did not commit to"
is "chain: a link not committed to leads nowhere" "$(found)" "$PKG"
# without a next file, or with an empty one (review round 2; a v1.5 package always has one), no
# link is followed: the chain trusts no new key, x stays nobody's and the package's key signs; but
# a revocation of the package's key still counts
for how in missing empty; do
  for signer in x release; do
    creset; serve_chain "[$L1x]"; signed_by "$signer"
    if [ "$how" = missing ]; then rm -f "$t/next.pub"; else : > "$t/next.pub"; fi
    is "chain: next file $how, a link to x, a manifest of $signer" "$(status fetch)" "$([ "$signer" = x ] && echo 1 || echo 0)"
    is "chain: next file $how, the chain asked for" "$(chainreq)" 1
    logged "chain: next file $how" "the package commits to no next release key"
    is "chain: next file $how, a link to x: the package's key only" "$(found)" "$PKG"
  done
  creset; serve_chain "[$L1x]" "[$(mkrevoke release release)]"
  if [ "$how" = missing ]; then rm -f "$t/next.pub"; else : > "$t/next.pub"; fi
  is "chain: next file $how, the package's key revoked, its manifest" "$(status fetch)" 1
  logged "chain: next file $how, the package's key revoked" "is revoked: the release key chain leads to no key"
done
# the fingerprint of the committed key can not be worked out (sha256sum fails on what fpr gives
# it): a local failure while a chain counts (review round 4, N-2): no key at all in this attempt
for to in x k2 release; do
  creset; serve_chain "[$([ "$to" = x ] && echo "$L1x" || echo "$L12")]"; signed_by "$to"; : > "$t/sha256-fail"
  is "chain: no fingerprint of the committed key, a manifest of $to" "$(status fetch)" 1
  is "chain: no fingerprint of the committed key, a manifest of $to: no key found" "$(found)" ""
  logged "chain: no fingerprint of the committed key" "cannot work out the fingerprint of $t/next.pub"
  logged "chain: no fingerprint of the committed key" "no release key counts in this attempt"
  rm -f "$t/sha256-fail"
done
# a next file that is not a key commits to no key at all
creset; serve_chain "[$L12]"; signed_by k2; echo "not a key" > "$t/next.pub"
is "chain: a next file that is not a key" "$(status fetch)" 1
# the head revoked: the chain leads to no key at all
creset; serve_chain "[$L12]" "[$(mkrevoke k2 k2)]"; signed_by k2
is "chain: k2 revoked by itself" "$(status fetch)" 1; gone "chain: k2 revoked by itself"
logged "chain: k2 revoked by itself" "is revoked: the release key chain leads to no key"
is "chain: k2 revoked: no key found" "$(found)" ""
# the package's key revoked (by itself) in the chain: its manifest is refused although the package
# lists it; k2, committed to, still counts
R11="$(mkrevoke release release)"
creset; serve_chain "[$L12]" "[$R11]"
is "chain: the package's key revoked, its manifest" "$(status fetch)" 1; gone "chain: the package's key revoked, its manifest"
is "chain: the package's key revoked: k2 only" "$(found)" "$(kpub k2)"
creset; serve_chain "[$L12]" "[$R11]"; signed_by k2
is "chain: k2 after the package's key was revoked" "$(status fetch)" 0
# revoked with no link on: no key at all
creset; serve_chain "[]" "[$R11]"
is "chain: the package's key revoked, no link on" "$(status fetch)" 1; gone "chain: the package's key revoked, no link on"
logged "chain: the package's key revoked, no link on" "is revoked: the release key chain leads to no key"
logged "chain: the package's key revoked, no link on" "$CHURL: adopted, 0 release keys"
# a chain whose link and revocation do not verify (sig_old and the revocation's sig of another
# text): neither counts, the package's key signs as before and k2 is nobody's
Lbad="$(jq -c --argjson o "$L1x" '.sig_old = $o.sig_old' <<< "$L12")"
Rbad="$(jq -c --argjson o "$(mkrevoke k2 release)" '.sig = $o.sig' <<< "$R11")"
creset; serve_chain "[$Lbad]" "[$Rbad]"
is "chain: signatures that do not verify, a manifest of the package's key" "$(status fetch)" 0
is "chain: signatures that do not verify: the package's key only" "$(found)" "$PKG"
creset; serve_chain "[$Lbad]" "[$Rbad]"; signed_by k2
is "chain: signatures that do not verify, a manifest of k2" "$(status fetch)" 1
# what a chain verified in this boot revoked stays revoked for the rest of the boot: the next
# attempt finds no chain, an older one, or no chain document; a reboot (an empty /tmp) forgets it
creset; serve_chain "[$L12]" "[$R11]"; signed_by k2
is "boot: k2 after the package's key was revoked" "$(status fetch)" 0
again; cp "$t/stable.good" "$t/www/agent/stable.json"; rm -rf "$t/www/keys"
is "boot: no chain at the next attempt, a manifest of the revoked key" "$(status fetch)" 1
logged "boot: no chain at the next attempt" "$CHURL: not fetched; the chain verified earlier in this boot counts, 1 release keys"
serve_chain "[$L12]"
is "boot: an older chain at the next attempt, the revoked key" "$(status fetch)" 1
echo "not json" > "$t/www/keys/release-chain.json"
is "boot: no chain document at the next attempt, the revoked key" "$(status fetch)" 1
logged "boot: no chain document" "$CHURL: ignored, it is not a release key chain; the chain verified earlier in this boot counts"
rm -rf "$DIR" "$t/www/keys"; : > "$t/requests"
is "reboot: no chain, the package's key once more" "$(status fetch)" 0
# a link verified in this boot wins over another one offered later (keys.Walk: what is stored first)
creset; serve_chain "[$L12]"; signed_by k2
is "boot: k2 through L12" "$(status fetch)" 0
again; serve_chain "[$L12b]"
is "boot: another link to k2 offered at the next attempt" "$(status fetch)" 0
logged "boot: another link to k2" "the release key chain offers another link from $PKG than the one verified earlier in this boot"
# a chain server that does not finish: given up after CHAIN_SECS, the package's key as before
creset; serve_chain "[$L12]"; : > "$t/chain-hang"
start=$(date +%s)
is "chain: a server that does not finish" "$(status fetch)" 0
[ $(($(date +%s) - start)) -le 8 ] || bad "chain: a server that does not finish: fetch took $(($(date +%s) - start)) s"
logged "chain: a server that does not finish" "$CHURL: not fetched; the release keys of the package count"
rm -f "$t/chain-hang"
# a fork: two different links from the package's key to k2
creset; serve_chain "[$L12,$L12b]"; signed_by k2
is "chain: a fork" "$(status fetch)" 1; gone "chain: a fork"
logged "chain: a fork" "the release key chain forks after $PKG"
# the same link twice is no fork
creset; serve_chain "[$L12,$L12]"; signed_by k2
is "chain: the same link twice" "$(status fetch)" 0
# 17 links, each committed to (the package to c1, each link to the key after it): the first 16
# are followed
for i in $(seq 1 17); do signify-openbsd -G -n -c "check-fetch c$i" -p "$t/k/c$i.pub" -s "$t/k/c$i.sec"; done
long="" prev=release
for i in $(seq 1 17); do
  nxk=""
  [ "$i" = 17 ] || nxk="c$((i + 1))"
  long="$long${long:+,}$(mklink $((i + 1)) "$prev" "c$i" "$nxk" 1800000000)"
  prev="c$i"
done
creset; { kpub c1; echo; } > "$t/next.pub"; serve_chain "[$long]"; signed_by c16
is "chain: the 16th link is followed" "$(status fetch)" 0
is "chain: 16 links: 17 keys" "$(found | wc -l | tr -d ' ')" 17
creset; { kpub c1; echo; } > "$t/next.pub"; serve_chain "[$long]"; signed_by c17
is "chain: the 17th link is not followed" "$(status fetch)" 1
# at most 64 KiB: a chain of 65536 bytes is read, one of 65537 is not (padded with lines of 64
# bytes: a line may not be longer than 1024 characters)
spaces() { awk -v n="$1" 'BEGIN { while (n > 64) { printf "%63s\n", ""; n -= 64 } if (n > 0) printf "%" n "s", "" }'; }
creset; serve_chain "[$L12]"; signed_by k2
pad=$((65536 - $(wc -c < "$t/www/keys/release-chain.json")))
spaces "$pad" >> "$t/www/keys/release-chain.json"
is "chain: a chain of 64 KiB" "$(status fetch)" 0
creset; serve_chain "[$L12]"; signed_by k2
spaces "$((pad + 1))" >> "$t/www/keys/release-chain.json"
is "chain: a chain of 64 KiB and a byte" "$(status fetch)" 1; gone "chain: a chain of 64 KiB and a byte"
logged "chain: a chain of 64 KiB and a byte" "$CHURL: not fetched; the release keys of the package count"
# documents keys.ParseChain refuses as a whole (review S2): a member twice in any object, or a member
# of the document, a link or a revocation in another case; names and values compare after JSON
# unescaping, as Go's decoder sees them
serve_raw() { mkdir -p "$t/www/keys"; printf '%s\n' "$1" > "$t/www/keys/release-chain.json"; }
bs="$(printf '\134')" # a backslash: the escapes below are written into the documents as such
for d in '{"schema":1,"links":['"${L12%?}"',"Seq":2}],"revoked":[]}' \
         '{"schema":1,"links":['"$L12"'],"revoked":['"${R11%?}"',"By":"x"}]}' \
         '{"schema":1,"Revoked":[],"links":['"$L12"']}' \
         '{"schema":1,"links":['"${L12%?}"',"note":{"a":1,"b":[{"c":1,"c":2}]}}],"revoked":[]}' \
         '{"schema":1,"links":['"$L12"'],"links":[],"revoked":[]}' \
         '{"schema":1,"links":['"$L12"'],"'"$bs"'u006cinks":[],"revoked":[]}'; do
  creset; serve_raw "$d"; signed_by k2
  is "chain: refused as a whole: $d" "$(status fetch)" 1
  logged "chain: refused as a whole: $d" "$CHURL: ignored, it is not a release key chain; the release keys of the package count"
done
# at most 4096 tokens (review round 2): a document of 3000 or so is read, one of 10000 (an unknown
# member of 5000 numbers, one a line) is not
creset; serve_raw '{"schema":1,"pad":['"$(printf '0,\n%.0s' $(seq 1 1499))"'0],"links":['"$L12"'],"revoked":[]}'; signed_by k2
is "chain: a document of about 3000 tokens" "$(status fetch)" 0
creset; serve_raw '{"schema":1,"pad":['"$(printf '0,\n%.0s' $(seq 1 4999))"'0],"links":['"$L12"'],"revoked":[]}'; signed_by k2
is "chain: a document of about 10000 tokens" "$(status fetch)" 1
logged "chain: a document of about 10000 tokens" "$CHURL: ignored, it is not a release key chain"
# a string of more than 256 characters, a line of more than 1024 (review round 3: BusyBox awk's
# substr is as slow as the line is long): refused; the release tools write short lines
creset; serve_raw '{"schema":1,"comment":"'"$(printf 'x%.0s' $(seq 1 300))"'","links":['"$L12"'],"revoked":[]}'; signed_by k2
is "chain: a string of 300 characters" "$(status fetch)" 1
logged "chain: a string of 300 characters" "$CHURL: ignored, it is not a release key chain"
creset; serve_raw '{"schema":1,"links":['"$L12"'],"revoked":[],"pad":['"$(printf '0,%.0s' $(seq 1 400))"'0]}'; signed_by k2
is "chain: a line of more than 1024 characters" "$(status fetch)" 1
logged "chain: a line of more than 1024 characters" "$CHURL: ignored, it is not a release key chain"
# ...while an escape that spells a name or a key character is read as what it stands for
k2pub="$(kpub k2)"
c1="${k2pub:0:1}"
L12e="$(printf '%s' "$L12" | sed 's#"to":"'"$c1"'#"to":"\\u00'"$(printf '%02x' "'$c1")"'#')"
[ "$L12e" != "$L12" ] || bad "chain: no escape made in the link to k2"
for d in '{"schema":1,"'"$bs"'u006cinks":['"$L12"'],"revoked":[]}' '{"schema":1,"links":['"$L12e"'],"revoked":[]}'; do
  creset; serve_raw "$d"; signed_by k2
  is "chain: escapes: $d" "$(status fetch)" 0
done
# not a chain document
creset; signed_by k2; mkdir -p "$t/www/keys"; echo "not json" > "$t/www/keys/release-chain.json"
is "chain: not a chain document" "$(status fetch)" 1; gone "chain: not a chain document"
logged "chain: not a chain document" "$CHURL: ignored, it is not a release key chain; the release keys of the package count"
# once per attempt: a pin whose two manifests x signed (nobody linked to x) asks for the chain once,
# and the stable build is used
creset; serve_chain "[$L12]"; pin "VERSION=v1.2.0" "SHA256=$sha2"
cp "$t/www/agent/v1.2.0/manifest-stable.json" "$t/m12"
for ch in stable beta; do
  manifest "$t/www/agent/v1.2.0/manifest-$ch.json" v1.2.0 "$ch" \
    "$(art mipsle_softfloat "$sha2" "$size2" "$BASE/agent/v1.2.0/bin-mipsle" "$(sig v1.2.0 "$ch" mipsle_softfloat "$sha2" "$size2" "$t/k/x.sec")")"
done
is "chain: a pin whose manifests x signed" "$(status fetch)" 0
want_stable "chain: a pin whose manifests x signed"
is "chain: asked for once in an attempt" "$(chainreq)" 1
mv "$t/m12" "$t/www/agent/v1.2.0/manifest-stable.json"; rm -f "$t/www/agent/v1.2.0/manifest-beta.json"
# every attempt asks again: a chain published after a failed attempt counts at the next
creset; signed_by k2
is "chain: an attempt before the chain is published" "$(status fetch)" 1
serve_chain "[$L12]"
is "chain: the next attempt, the chain published" "$(status fetch)" 0
is "chain: asked for at each attempt" "$(chainreq)" 2
# the walk starts from every key of the package (here its second line)
creset; { echo "$other"; echo "$PKG"; } > "$t/release.pub"; serve_chain "[$L12]"; signed_by k2
is "chain: from the second key of the package" "$(status fetch)" 0
# links planted in the binary directory in place of the chain's files are not followed, and nothing
# in the agent's directories is touched
creset; serve_chain "[$L12]"; signed_by k2
mkdir -p "$DIR"
for f in chain.json chain.new chain.txt chain.pub chain.ok chain.ok.new link.msg link.pub link.sig; do ln -s "$t/victim/$f" "$DIR/$f"; done
plant; before="$(snap)"
is "chain: over planted links" "$(status fetch)" 0
[ ! -L "$DIR/chain.pub" ] || bad "chain: the planted link chain.pub was kept"
[ "$(snap)" = "$before" ] || bad "chain: fetch.sh changed the agent's directories"
victim_untouched "chain: links planted in place of the chain's files"
# I-1 (review round 3): once a chain was verified in this boot, a local failure never lets the
# package's keys sign again, and what the boot verified only grows. For each failure: attempt 1
# verifies a chain that revokes the package's key (k2, committed to, signs); attempt 2 of the same
# boot finds no chain and fails at renaming its record (mv), reading the records (cat) or checking
# the revocation once more (usign); the package's key is refused there and at attempt 3, and every
# record still holds the revocation.
for what in mv cat usign; do
  flag="$what-fail"
  [ "$what" != usign ] || flag=usign-revoke-fail
  creset; serve_chain "[$L12]" "[$R11]"; signed_by k2
  is "records ($what): the chain revokes the package's key, k2 signs" "$(status fetch)" 0
  again; cp "$t/stable.good" "$t/www/agent/stable.json"; rm -rf "$t/www/keys"; : > "$t/$flag"
  is "records ($what fails): the revoked key at the next attempt" "$(status fetch)" 1
  rm -f "$t/$flag"
  is "records ($what failed): the revoked key at the attempt after" "$(status fetch)" 1
  is "records ($what): every record keeps the revocation" "$(grep -L -F -e " $PKG $PKG " "$DIR"/chain.ok.* 2>/dev/null | wc -l | tr -d ' ')" 0
  [ -n "$(find "$DIR" -maxdepth 1 -name 'chain.ok.*')" ] || bad "records ($what): no record at all"
done
# Review round 4. N-1: a record is never replaced by one that fell short (awk writing only part
# of it and still exiting 0): attempt 1 verifies a chain that revokes the package's key; attempt 2
# of the same boot, no chain, writes its record short; the package's key stays refused, nothing
# short is kept, the log says so.
creset; serve_chain "[$L12]" "[$R11]"; signed_by k2
is "N-1: the chain revokes the package's key, k2 signs" "$(status fetch)" 0
again; cp "$t/stable.good" "$t/www/agent/stable.json"; rm -rf "$t/www/keys"; : > "$t/awk-short"
is "N-1: a record written short, the revoked key" "$(status fetch)" 1
rm -f "$t/awk-short"
is "N-1: no record without the revocation" "$(grep -L -F -e " $PKG $PKG " "$DIR"/chain.ok.* 2>/dev/null | wc -l | tr -d ' ')" 0
logged "N-1: a record written short" "can not be kept for this boot"
is "N-1: the revoked key at the attempt after" "$(status fetch)" 1
# N-2: a stored link that no longer verifies, or a fingerprint that can not be worked out, is a
# local failure: no key at all, not the keys before the revoked head. Attempt 1 verifies the
# package's key -> k2 -> k3 with k3 revoked (nothing counts); attempt 2, no chain, the check of
# k2 -> k3 fails once (usign) or sha256sum fails: still nothing, not k2 or the package's key.
L23c="$(mklink 3 k2 k3 "" 1800000000)"
for what in usign sha256; do
  creset; serve_chain "[$L12,$L23c]" "[$(mkrevoke k3 k3)]"
  is "N-2 ($what): the head k3 revoked, the package's key" "$(status fetch)" 1
  is "N-2 ($what): the head k3 revoked, no key found" "$(found)" ""
  rm -rf "$t/www/keys"
  if [ "$what" = usign ]; then kpub k3 > "$t/usign-fail-text"; else : > "$t/sha256-fail"; fi
  is "N-2 ($what fails): the package's key at the next attempt" "$(status fetch)" 1
  logged "N-2 ($what fails)" "no release key counts in this attempt"
  signed_by k2
  is "N-2 ($what fails): k2 at the next attempt" "$(status fetch)" 1
  rm -f "$t/usign-fail-text" "$t/sha256-fail"
done
# N-3: only canonical lines of the package's key file are keys: the package's key written with
# other unused bits is no key (the chain's revocation of the canonical key would not match it)
b64=ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/
c42="${PKG:42:1}"; rest="${b64%%"$c42"*}"; NONC="${PKG:0:42}${b64:$((${#rest} + 1)):1}="
{ [ "$NONC" != "$PKG" ] && [ "${#NONC}" = 44 ]; } || bad "N-3: no other spelling of the package's key made"
creset; echo "$NONC" > "$t/release.pub"; serve_chain "[]" "[$R11]"
is "N-3: the package's key spelt otherwise, revoked in the chain" "$(status fetch)" 1
creset; echo "$NONC" > "$t/release.pub"
is "N-3: the package's key spelt otherwise, no chain" "$(status fetch)" 1
logged "N-3: the package's key spelt otherwise" "no usable release key"
# (b) hardened: the reader of the chain document ended by a signal (awk exit status above 128) is
# a local failure: no key at all in this attempt (loop tries again)
creset; serve_chain "[$L12]"; : > "$t/awk-killed"
is "awk killed: the package's key" "$(status fetch)" 1
logged "awk killed" "no release key counts in this attempt"
! grep -q "verified earlier in this boot" "$t/log" || bad "R-4: awk killed in the first attempt of a boot: the log speaks of a chain verified earlier: $(cat "$t/log")"
rm -f "$t/awk-killed"
# the records of this boot can not be listed (ls fails): a local failure, no key at all
creset; : > "$t/ls-fail"
is "records not listed: the package's key" "$(status fetch)" 1
logged "records not listed" "no release key counts in this attempt"
! grep -q "verified earlier in this boot" "$t/log" || bad "R-4: records not listed in the first attempt of a boot: the log speaks of a chain verified earlier: $(cat "$t/log")"
rm -f "$t/ls-fail"
# Review round 5. R-3: ls that lists everything but exits 1 (another run's w.PID gone between
# reading the directory and its lstat) is no failure: the list holds this run's own w.PID
creset; : > "$t/ls-vanish"
is "R-3: ls exits 1 with the whole list, the package's key" "$(status fetch)" 0
! grep -q "no release key counts in this attempt" "$t/log" || bad "R-3: ls exiting 1 with the whole list was taken for a failure: $(cat "$t/log")"
rm -f "$t/ls-vanish"
# Round 6: chain.txt holds every line of the records once, however many records hold it (records
# grow with every process of a boot that took a chain, as procd respawns its fetcher): with the
# record of attempt 1 copied five times, the chain.txt of attempt 2 (a copy of fetch.sh hands it
# over) has as many lines as that one record, and its E line.
creset; serve_chain "[$L12]" "[$R11]"; signed_by k2
is "round 6: the chain revokes the package's key, k2 signs" "$(status fetch)" 0
rec="$(find "$DIR" -maxdepth 1 -name 'chain.ok.*' | head -n 1)"
for i in 1 2 3 4 5; do cp "$rec" "$DIR/chain.ok.9000$i"; done
# shellcheck disable=SC2016 # $W and $CMT_T are fetch.sh's, written into the copy as they are
sed 's#^\(\t*\)echo E >> "$W/chain.txt" || #\1echo E >> "$W/chain.txt" \&\& cp "$W/chain.txt" "$CMT_T/chain.txt.seen" || #' "$t/fetch.sh" > "$t/fetch-seen.sh"
# shellcheck disable=SC2016 # the text of the copy
grep -q 'cp "$W/chain.txt" "$CMT_T/chain.txt.seen"' "$t/fetch-seen.sh" || bad "round 6: fetch.sh no longer appends the E line to chain.txt in one place"
again; cp "$t/stable.good" "$t/www/agent/stable.json"; rm -rf "$t/www/keys" "$t/chain.txt.seen"
is "round 6: six records alike, the revoked key" "$(FETCH="$t/fetch-seen.sh" status fetch)" 1
is "round 6: chain.txt does not grow with the records" "$(wc -l < "$t/chain.txt.seen" 2>/dev/null | tr -d ' ')" "$(($(wc -l < "$rec") + 1))"
rm -f "$t/chain.txt.seen" "$DIR"/chain.ok.9000?
# R-1: a dedupe that falls short anywhere (also of the records read) loses no revocation: attempt 1
# verifies a chain that revokes the package's key; attempt 2, no chain, every dedupe writes only its
# first line; the package's key stays refused and no record without the revocation is kept
creset; serve_chain "[$L12]" "[$R11]"; signed_by k2
is "R-1: the chain revokes the package's key, k2 signs" "$(status fetch)" 0
again; cp "$t/stable.good" "$t/www/agent/stable.json"; rm -rf "$t/www/keys"; : > "$t/awk-short-any"
is "R-1: every dedupe short, the revoked key" "$(status fetch)" 1
rm -f "$t/awk-short-any"
is "R-1: no record without the revocation" "$(grep -L -F -e " $PKG $PKG " "$DIR"/chain.ok.* 2>/dev/null | wc -l | tr -d ' ')" 0
is "R-1: the revoked key at the attempt after" "$(status fetch)" 1
# R-2: fpr's awk ended by a signal (printf "" would make sha256sum give the digest of nothing, a
# valid fingerprint) and usign_b64 failing in ok_sig are local failures: with the package's key ->
# k2 -> k3 and k3 revoked kept for the boot, no key at a later attempt whose fpr is killed; and a
# revocation of the package's key whose signature can not be turned into usign's form refuses
# every key rather than let the package's key sign
creset; serve_chain "[$L12,$L23c]" "[$(mkrevoke k3 k3)]"
is "R-2 (fpr): the head k3 revoked, the package's key" "$(status fetch)" 1
rm -rf "$t/www/keys"; : > "$t/awk-fpr-killed"
is "R-2 (fpr killed): the package's key at the next attempt" "$(status fetch)" 1
logged "R-2 (fpr killed)" "no release key counts in this attempt"
signed_by k2
is "R-2 (fpr killed): k2 at the next attempt" "$(status fetch)" 1
rm -f "$t/awk-fpr-killed"
creset; serve_chain "[$L12]" "[$R11]"; jq -r .sig <<< "$R11" > "$t/awk-b64-fail-text"
is "R-2 (usign_b64): the revocation of the package's key not readable, its manifest" "$(status fetch)" 1
logged "R-2 (usign_b64)" "no release key counts in this attempt"
rm -f "$t/awk-b64-fail-text"
# the check of a chain document's characters ended by a signal (tr killed) is a local failure, not
# a document that is no chain: no key at all
creset; serve_chain "[$L12]"; : > "$t/tr-killed"
is "tr killed: the package's key" "$(status fetch)" 1
logged "tr killed" "no release key counts in this attempt"
rm -f "$t/tr-killed"
# loop keeps what it verified in memory too: its record never written (mv fails at every
# attempt), the chain gone after the first attempt, the package's key stays refused at the
# attempts after it (loop goes on; it is ended here), never "the release keys of the package"
creset; serve_chain "[$L12]" "[$R11]"; : > "$t/mv-fail"
cat > "$t/swap.sh" <<EOF
n=\$(cat "$t/swap.n" 2>/dev/null || echo 0); n=\$((n + 1)); echo "\$n" > "$t/swap.n"
[ "\$n" -lt 2 ] || rm -f "$t/www/keys/release-chain.json"
EOF
rm -f "$t/swap.n"
sed 's/^\tdelay=10$/\tdelay=0/' "$t/fetch.sh" > "$t/fetch-fastloop.sh"
grep -q "^	delay=0\$" "$t/fetch-fastloop.sh" || bad "loop: fetch.sh no longer starts loop with delay=10"
PATH="$t/bin:$PATH" CMT_T="$t" timeout 8 sh "$t/fetch-fastloop.sh" loop 2>"$t/err" || true
[ ! -e "$t/init.called" ] || bad "loop: the package's key, revoked by the chain of the first attempt, was taken at a later attempt"
[ "$(grep -c "release-chain.json: not fetched; the chain verified earlier in this boot counts" "$t/log" || true)" -ge 1 ] \
  || bad "loop: no later attempt went by what this process verified: $(cat "$t/log")"
! grep -q "release-chain.json: not fetched; the release keys of the package count" "$t/log" \
  || bad "loop: a later attempt fell back to the package's keys"
rm -f "$t/mv-fail" "$t/swap.sh" "$t/swap.n"
# 7: the watchdog of a download or a read kills only a child of fetch.sh: a process that ended and
# whose number went to another one, or whose parent is gone, is left alone (watchdog, taken out of
# fetch.sh)
wfn="$(sed -n '/^watchdog() {$/,/^}$/p' "$t/fetch.sh")"
wd=""
if [ -z "$wfn" ]; then
  bad "watchdog: fetch.sh has no function watchdog"
else
  eval "$wfn"
  sleep 30 & own=$!
  watchdog 1 "$own"
  rc=0; wait "$own" || rc=$?
  is "watchdog: a child of its own killed (SIGKILL)" "$rc" 137
  wait "$wd" 2>/dev/null || true
  # The other process is the child of another shell that waits for it, so its parent is not this
  # script even where this script is process 1 (an orphan would then be handed to it: remote-cmd's
  # bash -c execs a lone command).
  rm -f "$t/foreign.pid"
  sh -c 'sleep 30 > /dev/null 2>&1 & echo $! > "$1"; wait' sh "$t/foreign.pid" > /dev/null 2>&1 & holder=$!
  n=0
  until [ -s "$t/foreign.pid" ] || [ "$n" -ge 100 ]; do sleep 0.1; n=$((n + 1)); done
  foreign="$(cat "$t/foreign.pid")"
  watchdog 1 "$foreign"; wait "$wd" 2>/dev/null || true
  kill -0 "$foreign" 2>/dev/null || bad "watchdog: a process that is not a child was killed"
  kill "$foreign" 2>/dev/null || true
  wait "$holder" 2>/dev/null || true
fi
# every run keeps its temporary files in a directory of its own in the binary directory (review
# round 2: the init script's fetch and procd's fetcher may run at once), gone when it ends. Two
# runs at once: the first takes the chain, then is held in its download of the manifest (which,
# unlike the chain's, has no time limit) until the second has run through; a lock directory says
# when it is held, nothing is timed. This shows that the two runs keep their files apart and leave
# nothing behind and that both still fetch the binary; it does not show every interleaving.
creset; serve_chain "[$L12]"; : > "$t/usign.log"
is "work: a run through the chain" "$(status fetch)" 0
is "work: every file usign checks is in a directory of the run" "$(grep -vc "^$DIR/w\.[0-9]*/[a-z]*\.msg\$" "$t/usign.log" || true)" 0
is "work: nothing of the run left" "$(find "$DIR" -maxdepth 1 -name 'w.*' | wc -l | tr -d ' ')" 0
creset; serve_chain "[$L12]"; : > "$t/usign.log"; rm -rf "$t/held"; : > "$t/hold"
(status fetch > "$t/first.status") &
first=$!
n=0
until [ -d "$t/held" ] || [ "$n" -ge 300 ]; do sleep 0.1; n=$((n + 1)); done
[ -d "$t/held" ] || bad "two runs: the first run never got to its first download"
is "two runs: the second" "$(status fetch)" 0
rm -f "$t/hold"
wait "$first" || true
is "two runs: the first" "$(cat "$t/first.status")" 0
is "two runs: the binary" "$(cat "$DIR/cloudme-test-agent")" "$BIN1"
is "two runs: two directories for their files" "$(sed -n "s#^$DIR/\(w\.[0-9]*\)/.*#\1#p" "$t/usign.log" | sort -u | wc -l | tr -d ' ')" 2
is "two runs: nothing of them left" "$(find "$DIR" -maxdepth 1 -name 'w.*' | wc -l | tr -d ' ')" 0
rm -rf "$t/held"
cp "$t/release.pub.pkg" "$t/release.pub"; rm -rf "$t/next.pub" "$t/www/keys" "$t/chain-hang"

# 13: the shared vectors of the release key chain (agent/keys/testdata/chain-vectors.json) with the
# runner the OpenWrt root file systems and QEMU guests use (in-fetch-chain.sh), on the stubs above
# (usign: signify; jsonfilter: jq)
vec="$(cd "$(dirname "$0")/../.." && pwd)/keys/testdata/chain-vectors.json"
here="$(cd "$(dirname "$0")" && pwd)"
if ! PATH="$t/bin:$PATH" sh "$here/in-fetch-chain.sh" "$src" "$vec" > "$t/vectors.out" 2>&1 ||
  ! sh "$here/fetch-chain-verdict.sh" "$t/vectors.out" > /dev/null; then
  bad "the shared vectors of the release key chain (in-fetch-chain.sh):"
  sed 's/^/     /' "$t/vectors.out"
fi
# The gates take only the full check: the verdict fails on PARTIAL, SKIP or FAIL lines and without
# the OK line; the gates' entry points refuse CMT_FETCH_CHAIN_NO_USIGN, in the environment or among
# the arguments; the runner refuses it with the CI's variables set.
verdict() { printf '%s\n' "$@" > "$t/verdict.in"; sh "$here/fetch-chain-verdict.sh" "$t/verdict.in" > /dev/null && echo pass || echo fail; }
is "gate: the OK line" "$(verdict 'in-fetch-chain: OK (OpenWrt 24.10.8: 53 vectors, 19 keys)')" pass
is "gate: PARTIAL" "$(verdict 'SKIP OpenWrt 25.12.6: ******** NO USIGN: x ********' 'in-fetch-chain: PARTIAL, NO USIGN (OpenWrt 25.12.6: x)')" fail
is "gate: PARTIAL alone" "$(verdict 'in-fetch-chain: PARTIAL, NO USIGN (OpenWrt 25.12.6: x)')" fail
is "gate: a SKIP line beside the OK line" "$(verdict 'SKIP OpenWrt 25.12.6: x' 'in-fetch-chain: OK (x)')" fail
is "gate: a FAIL line beside the OK line" "$(verdict 'FAIL this host: x' 'in-fetch-chain: OK (x)')" fail
is "gate: no OK line" "$(verdict 'owrt-harness: something else')" fail
for s in host-fetch-owrt.sh openwrt-fetch-all.sh; do
  is "gate: $s refuses CMT_FETCH_CHAIN_NO_USIGN=1" "$(CMT_FETCH_CHAIN_NO_USIGN=1 bash "$here/$s" "$t/nodist" 1 24.10 > "$t/gate.out" 2>&1 && echo 0 || echo $?)" 2
done
is "gate: host-fetch-owrt.sh refuses it as an argument" "$(bash "$here/host-fetch-owrt.sh" CMT_FETCH_CHAIN_NO_USIGN=1 > "$t/gate.out" 2>&1 && echo 0 || echo $?)" 2
is "gate: the Makefile target passes no CMT_FETCH_CHAIN_NO_USIGN" "$(grep -c 'CMT_FETCH_CHAIN_NO_USIGN' "$here/../Makefile" || true)" 0
for v in CMT_CI_HOST=ci-host CMT_PKG_RUN_ID=1 CMT_PKG_IMAGE=x; do
  is "gate: the runner refuses CMT_FETCH_CHAIN_NO_USIGN=1 with $v" "$(env "$v" CMT_FETCH_CHAIN_NO_USIGN=1 sh "$here/in-fetch-chain.sh" "$src" "$vec" > "$t/gate.out" 2>&1 && echo 0 || echo $?)" 1
  grep -q "troubleshooting by hand" "$t/gate.out" || bad "gate: the runner with $v does not say why it refuses: $(cat "$t/gate.out")"
done

[ "$fail" = 0 ] && echo "check-fetch: OK"
exit "$fail"
