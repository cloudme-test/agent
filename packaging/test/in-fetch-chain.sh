#!/bin/sh
# The release key chain walk of the RAM variant's downloader (fetch.sh) against the shared
# vectors of agent/keys (testdata/chain-vectors.json, made for keys.Walk), with whatever sh,
# BusyBox, usign and jsonfilter are on the PATH: an OpenWrt release's own in its root file
# system (host-fetch-owrt.sh) or in a QEMU guest (openwrt-fetch-all.sh), the stubs of
# check-fetch.sh on the CI host.
# For each vector the package lists the vector's root key and commits to its root_next_key,
# <base>/keys/release-chain.json is the vector's document as the vectors file has it (byte for
# byte apart from indentation, so 2.0 stays 2.0), and the stable manifest is signed by no key.
# fetch.sh must fail, ask for the chain once, and the keys it found in the chain ($DIR/chain.pub)
# must be expect.accepted_untrusted_clock in that order (fetch.sh never applies old_until); for a
# document keys.ParseChain refuses there must be none and a log line, and a fork
# (expect.conflict) must be logged. A vector whose root commits to nothing (root_next empty)
# stands for a package without release-ed25519-next.pub: fetch.sh follows no link then, only
# revocations count, so it must find the root alone, or nothing when the vector does not accept
# the root (in these vectors: the root revoked by itself), and no fork. fpr and small of fetch.sh
# are checked against the fingerprints and the small-order encodings the vectors list; a chain
# verified in a boot counts for the rest of that boot and not after it.
# Without usign (the package depends on it, a bare root file system may lack it) this fails,
# unless CMT_FETCH_CHAIN_NO_USIGN=1: then what needs no signature check still runs (documents
# refused or taken, fpr, small, canon) and a SKIP line says loudly what did not. That PARTIAL
# check is for troubleshooting by hand only: with CMT_CI_HOST, CMT_PKG_RUN_ID or CMT_PKG_IMAGE
# set it is refused, and the gates' entry points neither pass the variable nor accept PARTIAL
# (fetch-chain-verdict.sh). fetch.sh's chain download is given 5 s here. uci, uclient-fetch and
# logger are stubbed here; the absolute paths of fetch.sh point into a temporary directory (sed
# on a copy). Each vector is read out of the vectors file once.
# Usage: [CMT_FETCH_CHAIN_NO_USIGN=1] in-fetch-chain.sh FETCH_SH VECTORS_JSON
set -u
[ $# = 2 ] || { echo "usage: in-fetch-chain.sh FETCH_SH VECTORS_JSON" >&2; exit 2; }
src=$1
V=$2
rel="this host"
if [ -f /etc/openwrt_release ]; then
	# shellcheck source=/dev/null
	rel="OpenWrt $(. /etc/openwrt_release && echo "$DISTRIB_RELEASE")"
fi
fail=0
bad() {
	echo "FAIL $rel: $*"
	fail=1
}
# PARTIAL is for troubleshooting by hand, never under CI.
if [ -n "${CMT_FETCH_CHAIN_NO_USIGN:-}" ] && [ -n "${CMT_CI_HOST:-}${CMT_PKG_RUN_ID:-}${CMT_PKG_IMAGE:-}" ]; then
	bad "CMT_FETCH_CHAIN_NO_USIGN is set under CI: the PARTIAL check is for troubleshooting by hand, never for a gate"
	exit 1
fi
# The package depends on usign; without it no signature can be checked here.
nousign=""
if ! command -v usign > /dev/null 2>&1; then
	if [ "${CMT_FETCH_CHAIN_NO_USIGN:-}" != 1 ]; then
		bad "no usign here: the signatures of the chain can not be checked (CMT_FETCH_CHAIN_NO_USIGN=1 runs the rest)"
		exit 1
	fi
	nousign=1
	echo "SKIP $rel: ******** NO USIGN: the signatures and the key sets of the chain were NOT checked, only the documents, fpr, small and canon (CMT_FETCH_CHAIN_NO_USIGN=1) ********"
fi
for b in jsonfilter awk sha256sum tr sed; do
	command -v "$b" > /dev/null 2>&1 || { bad "no $b"; exit 1; }
done
W=$(mktemp -d) || exit 1
trap 'rm -rf "$W"' EXIT
mkdir -p "$W/bin" "$W/www/agent" "$W/www/keys"
CMT_W=$W
export CMT_W
cat > "$W/bin/uci" << 'EOF'
#!/bin/sh
# uci -q get cloudme-test.main.OPTION: dl_base is the test base, nothing else is set
[ "$3" != cloudme-test.main.dl_base ] || echo https://dl.example.com/dl
EOF
cat > "$W/bin/uclient-fetch" << 'EOF'
#!/bin/sh
# uclient-fetch [-q] [-T N] -O FILE URL: the files of $CMT_W/www under https://dl.example.com/dl/;
# every URL is noted in $CMT_W/requests
out="" url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-T) shift ;;
	-O) out=$2; shift ;;
	-*) ;;
	*) url=$1 ;;
	esac
	shift
done
echo "$url" >> "$CMT_W/requests"
case "$url" in
https://dl.example.com/dl/*) f="$CMT_W/www/${url#https://dl.example.com/dl/}" ;;
*) exit 1 ;;
esac
[ -f "$f" ] && cp "$f" "$out"
EOF
cat > "$W/bin/logger" << 'EOF'
#!/bin/sh
echo "$*" >> "$CMT_W/log"
EOF
chmod 0755 "$W/bin/uci" "$W/bin/uclient-fetch" "$W/bin/logger"
PATH="$W/bin:$PATH"
export PATH

# The copy under test: the release keys, the committed next key, the binary directory, the
# agent's directories and /etc/openwrt_release point into $W.
sed -e "s#\\. /etc/openwrt_release#. $W/openwrt_release#" -e "s#^KEY=.*#KEY=$W/release.pub#" \
	-e "s#^NEXT=.*#NEXT=$W/next.pub#" -e "s#^CHAIN_SECS=.*#CHAIN_SECS=5#" -e "s#/tmp/cloudme-test#$W/tmp/cloudme-test#g" \
	-e "s#/etc/cloudme-test#$W/etc/cloudme-test#g" "$src" > "$W/fetch.sh"
for want in "^KEY=$W/release.pub\$" "^NEXT=$W/next.pub\$" "^CHAIN_SECS=5\$" "^DIR=$W/tmp/cloudme-test-pkg\$" \
	"^PIN=$W/etc/cloudme-test/pin\$" "\\. $W/openwrt_release\$"; do
	grep -q "$want" "$W/fetch.sh" || bad "fetch.sh has no line that matches $want"
done
[ "$fail" = 0 ] || exit 1
DIR=$W/tmp/cloudme-test-pkg
printf "DISTRIB_ARCH='x86_64'\n" > "$W/openwrt_release"
# The stable manifest: one amd64 build, its signature 64 zero bytes (no key's).
Z=0000000000000000000000000000000000000000000000000000000000000000
S=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==
printf '{"schema":1,"version":"v1.0.0","channel":"stable","artifacts":[{"platform":"openwrt","arch":"amd64","url":"https://dl.example.com/dl/agent/v1.0.0/bin","sha256":"%s","size":1,"signature":"%s"}]}\n' \
	"$Z" "$S" > "$W/www/agent/stable.json"

jf() { jsonfilter -i "$V" -e "$1" 2> /dev/null; }
# vf EXPR: EXPR of the vector read out last ($W/vec.json); key NAME: the public key NAME
vf() { jsonfilter -i "$W/vec.json" -e "$1" 2> /dev/null; }
jf '@.keys' > "$W/keys.json"
key() { jsonfilter -i "$W/keys.json" -e "@.$1.pub" 2> /dev/null; }
# The documents of all vectors as the vectors file has them, from the line "document": { of a
# vector to the } at the same indentation (the file is Go's json.MarshalIndent), into
# $W/docs/NAME.
mkdir "$W/docs"
awk -v dir="$W/docs" '
$0 ~ /^      "name": "[a-z0-9_]*",$/ { n = $0; sub(/^      "name": "/, "", n); sub(/",$/, "", n); next }
n != "" && $0 == "      \"document\": {" { f = dir "/" n; print "{" > f; d = 1; next }
d && $0 ~ /^      [}]/ { print "}" > f; close(f); d = 0; n = ""; next }
d { print > f }' "$V"
[ -n "$(ls "$W/docs")" ] || bad "no document found in $V"

count=0
while jf "@.vectors[$count]" > "$W/vec.json" && [ -s "$W/vec.json" ]; do
	count=$((count + 1))
	name=$(vf '@.name')
	root=$(key "$(vf '@.root')")
	nk=$(vf '@.root_next_key')
	valid=$(vf '@.expect.valid_document')
	conflict=$(vf '@.expect.conflict')
	want=""
	for k in $(vf '@.expect.accepted_untrusted_clock[*]'); do want="$want$(key "$k") "; done
	rm -rf "${W:?}/tmp" "${W:?}/etc" "$W/next.pub" "$W/www/keys/release-chain.json"
	mkdir -p "$W/tmp" "$W/etc"
	: > "$W/log"
	: > "$W/requests"
	printf '%s\n' "$root" > "$W/release.pub"
	[ -z "$nk" ] || printf '%s\n' "$(key "$nk")" > "$W/next.pub"
	if text=$(vf '@.document_text'); then
		printf '%s\n' "$text" > "$W/www/keys/release-chain.json"
	else
		cp "$W/docs/$name" "$W/www/keys/release-chain.json" 2> /dev/null || bad "$name: no document found in $V"
	fi
	st=0
	sh "$W/fetch.sh" fetch 2> "$W/err" || st=$?
	got=""
	[ ! -f "$DIR/chain.pub" ] || got=$(tr '\n' ' ' < "$DIR/chain.pub")
	asked=$(grep -c 'keys/release-chain.json$' "$W/requests")
	if [ -z "$nk" ] && [ "$valid" != false ]; then
		# a package without release-ed25519-next.pub follows no link: the root, unless revoked
		want_root=""
		case " $want " in *" $root "*) want_root="$root " ;; esac
		grep -q "the package commits to no next release key" "$W/log" || bad "$name: no log line about the missing next file"
		if [ ! -f "$DIR/chain.pub" ]; then
			bad "$name: the document was not taken: $(cat "$W/log")"
		elif [ -z "$nousign" ] && [ "$got" != "$want_root" ]; then
			bad "$name: without a next file the chain led to '$got', want '$want_root'"
		fi
	elif [ "$valid" = false ]; then
		{ [ ! -f "$DIR/chain.pub" ] && grep -q "is not a release key chain" "$W/log"; } ||
			bad "$name: the document is not refused (the chain led to '$got')"
	elif [ ! -f "$DIR/chain.pub" ]; then
		bad "$name: the document was not taken: $(cat "$W/log")"
	elif [ -z "$nousign" ] && [ "$got" != "$want" ]; then
		bad "$name: the chain led to '$got', want '$want'"
	fi
	[ "$asked" = 1 ] || bad "$name: the chain was not asked for once: $(cat "$W/requests")"
	forked=false
	! grep -q "forks after" "$W/log" || forked=true
	[ -n "$nk" ] || conflict=false # no link is followed
	[ -n "$nousign" ] || [ "$forked" = "$conflict" ] || bad "$name: a fork logged: $forked, want $conflict"
	[ "$st" = 1 ] || bad "$name: fetch.sh exited $st, want 1 (no key signed the manifest)"
	[ -z "$(ls -d "$DIR"/w.* 2> /dev/null)" ] || bad "$name: fetch.sh left its directory for temporary files behind"
	if [ "$fail" = 1 ] && [ -z "${shown:-}" ]; then
		shown=1
		sed 's/^/     log: /' "$W/log" "$W/err"
	fi
done
[ "$count" -gt 0 ] || bad "no vector in $V"

# A chain verified in this boot counts for the rest of it, and nothing longer: the document of
# revoke_old_self (k1 revoked, k1 -> k2 committed to) leads to k2 only; at the next attempt without
# a chain (404) still k2 only; after a reboot (an empty /tmp) without a chain the package's k1 once
# more. (k1's revocation needs a signature check: not without usign.)
[ -n "$nousign" ] || {
rm -rf "${W:?}/tmp" "$W/www/keys/release-chain.json"
mkdir -p "$W/tmp"
: > "$W/log"
printf '%s\n' "$(key k1)" > "$W/release.pub"
printf '%s\n' "$(key k2)" > "$W/next.pub"
cp "$W/docs/revoke_old_self" "$W/www/keys/release-chain.json"
sh "$W/fetch.sh" fetch 2> "$W/err"
[ "$(cat "$DIR/chain.pub" 2> /dev/null)" = "$(key k2)" ] || bad "boot: revoke_old_self does not lead to k2 only"
rm -f "$W/www/keys/release-chain.json"
sh "$W/fetch.sh" fetch 2> "$W/err"
[ "$(cat "$DIR/chain.pub" 2> /dev/null)" = "$(key k2)" ] || bad "boot: without a chain at the next attempt, k1's revocation was taken back"
grep -q "not fetched; the chain verified earlier in this boot counts" "$W/log" || bad "boot: no log line about the chain kept for the boot: $(cat "$W/log")"
rm -rf "${W:?}/tmp"
mkdir -p "$W/tmp"
sh "$W/fetch.sh" fetch 2> "$W/err"
[ ! -f "$DIR/chain.pub" ] || bad "reboot: a chain was kept over the reboot"
grep -q "not fetched; the release keys of the package count" "$W/log" || bad "reboot: no log line about the package's keys: $(cat "$W/log")"
}

# fpr and small (with canon, which they rely on) of fetch.sh, on this system's tools.
fns=$(sed -n -e '/^canon() {$/,/^}$/p' -e '/^small() {$/,/^}$/p' -e '/^fpr() {$/,/^}$/p' "$src")
[ -n "$fns" ] || bad "fetch.sh has no functions canon, small and fpr"
eval "$fns"
n=0
for s in $(jf '@.small_order_keys[*]'); do
	n=$((n + 1))
	small "$s" || bad "small: $s is of small order"
done
[ "$n" = 14 ] || bad "the vectors list $n small-order encodings, want 14"
# the keys of the vectors and their fingerprints, in the same order
fps=$(jf '@.keys[*].fingerprint')
n=0
for pub in $(jf '@.keys[*].pub'); do
	n=$((n + 1))
	canon "$pub" 44 || bad "canon: $pub is a canonical key"
	! small "$pub" || bad "small: $pub is not of small order"
	got=$(fpr "$pub")
	[ "$got" = "$(printf '%s\n' "$fps" | sed -n "${n}p")" ] || bad "fpr of $pub: $got"
done
[ "$n" -gt 0 ] || bad "no key in $V"
# K2, the release key every v1.5 package commits to
got=$(fpr Q+JuTDDmgxZBAakPxaVh7Pm80bIZCoFgFJmmD/G3MLA=)
[ "$got" = d9594033df088d8eec0ea49cc24df6abdc6eb654b34ae4d1cd82f0b1903f55b4 ] || bad "fpr of K2: $got"

[ "$fail" = 0 ] || exit 1
if [ -n "$nousign" ]; then
	echo "in-fetch-chain: PARTIAL, NO USIGN ($rel: $count vectors, $n keys; signatures and key sets NOT checked)"
else
	echo "in-fetch-chain: OK ($rel: $count vectors, $n keys)"
fi
