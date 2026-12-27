#!/bin/sh
# Runs inside alpine:3.22 (busybox userland, like the router; started by
# host-merlin.sh). Usage: in-merlin.sh <T1> <T2>
#
# Runs the Merlin installer (agent/packaging/merlin/install.sh) and its supervisor
# script against cmt-fakecenter on loopback, with a fake nvram and a /jffs directory.
# The test builds carry CMT_TEST_ALLOW_LOOPBACK_DOWNLOADS=1 and CMT_CLOCK_WAIT_SEC=5
# in the environment of the whole run (host-merlin.sh); nothing shipped sets them.
#
# What is checked:
#  1. everything the installer must refuse (usage errors, not root, no nvram, no JFFS,
#     an unsupported CPU, no CA bundle, a manifest with a wrong checksum or size, without
#     the build or with a URL outside <base>/dl/, a link in place of the add-on directory,
#     a file in place of /jffs/scripts) leaves the machine untouched; a truncated
#     installer does nothing; an install on a router that has no /jffs/scripts yet works;
#  2. the supervisor script with a stand-in agent: crashes are restarted with a growing
#     delay, exit code 75 at once, no CMT_LAUNCHED in the environment, an open stderr,
#     the CA bundle handed to the agent (Entware's through a copy on JFFS, which also
#     serves when /opt is not mounted yet), one supervisor only, stop is prompt;
#  3. a good install (the stable build of this CPU, the supervisor script, the settings,
#     the boot hook, nvram), a rerun, an upgrade the agent makes itself, a crash, a
#     simulated reboot, stale status files, --uninstall (also with links in the way);
#  4. the token: used up, never used, missing; and the CA bundle that only the firmware
#     keeps (/rom/...), that only Entware keeps (/opt/..., copied to JFFS, and the agent
#     connects after a reboot with /opt not mounted) or that is missing next to --extra-ca.
set -eu
[ $# = 2 ] || { echo "usage: in-merlin.sh <T1> <T2>" >&2; exit 2; }
t1="$1"; t2="$2"
: "${CMT_SCHEMA_DIR:?set CMT_SCHEMA_DIR to agent/proto/schema}"
dist=/src/dist; fc="$dist/tools/cmt-fakecenter"; pk=/src/agent/packaging
inst="$pk/merlin/install.sh"; svc="$pk/merlin/cloudme-test.sh"
ADDON=/jffs/addons/cloudme-test; RUN=/tmp/cloudme-test; HOOK=/jffs/scripts/services-start
CONF=$ADDON/agent.conf
CA_SYS=/etc/ssl/certs/ca-certificates.crt
CA_OPT=/opt/etc/ssl/certs/ca-certificates.crt
CA_COPY=$ADDON/ca-bundle.crt
work="$(mktemp -d)"; chmod 0755 "$work"
pids=""
hook_sum=""
C_URL="" C_CTL="" C_CA="" C_PID=""

fail() {
	echo "FAIL $*"
	if [ -f "$RUN/agent.log" ]; then echo "--- tail of agent.log"; tail -n 40 "$RUN/agent.log"; fi
	for f in "$work"/center*.log; do
		if [ -f "$f" ]; then echo "--- tail of $(basename "$f")"; tail -n 10 "$f"; fi
	done
	exit 1
}
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
	for p in $pids; do kill "$p" 2>/dev/null || true; done
	if [ -f "$RUN/supervisor.pid" ]; then kill "$(cat "$RUN/supervisor.pid")" 2>/dev/null || true; fi
	rm -rf "$work"
}
trap cleanup EXIT
step() { echo "ok   $*"; }
same() { cmp -s "$1" "$2"; }

[ "$(uname -m)" = x86_64 ] || fail "this test installs the amd64 build and needs an x86_64 container"
[ -x "$fc" ] || fail "no $fc (make tools)"
agent_v1="$dist/dl/agent/$t1/cloudme-test-agent-$t1-router-amd64"
[ -f "$agent_v1" ] || fail "no $agent_v1 (make build)"
grep -q '^merlin amd64 ' "$dist/dl/agent/stable.txt" || fail "the test manifest has no merlin amd64 line"
apk add --no-cache curl openssl python3 >/dev/null
[ -s "$CA_SYS" ] || fail "no CA bundle at $CA_SYS after installing curl"

# --- helpers ------------------------------------------------------------------------
agent_pids() { # the agent's processes: a "cloudme-test-agent ... run" command line
	for f in /proc/[0-9]*/cmdline; do
		case "$(tr '\0' ' ' 2>/dev/null <"$f")" in
		*cloudme-test-agent*" run "*) p=${f#/proc/}; echo "${p%/cmdline}" ;;
		esac
	done
}
agent_running() { [ -n "$(agent_pids)" ]; }
wait_new_agent() { # <old agent pid>: up to 10 s for exactly one agent that is not that one
	n=0
	while [ "$n" -lt 50 ]; do
		if [ "$(agent_pids | wc -l)" = 1 ] && [ "$(agent_pids)" != "$1" ]; then return 0; fi
		sleep 0.2; n=$((n + 1))
	done
	return 1
}
sup_pids() { # the supervisor's processes
	for f in /proc/[0-9]*/cmdline; do
		case "$(tr '\0' ' ' 2>/dev/null <"$f")" in
		*cloudme-test.sh" start"* | *cloudme-test.sh" restart"*) p=${f#/proc/}; echo "${p%/cmdline}" ;;
		esac
	done
}
assert_clean() { # <context>: nothing of the agent is on the machine, the boot script is as the user wrote it
	for p in "$ADDON" "$RUN"; do
		{ [ ! -e "$p" ] && [ ! -L "$p" ]; } || fail "$1: $p exists"
	done
	! agent_running || fail "$1: an agent is running"
	[ -z "$(sup_pids)" ] || fail "$1: a supervisor is running"
	if [ -n "$hook_sum" ]; then
		! grep -q '# cloudme-test$' "$HOOK" || fail "$1: the hook line is in $HOOK"
		[ "$(cksum <"$HOOK")" = "$hook_sum" ] || fail "$1: $HOOK changed"
	fi
}

ncenter=0
start_center() { # <dl dir> [serve flags...]: sets C_URL C_CTL C_CA C_PID
	dl="$1"; shift
	ncenter=$((ncenter + 1))
	log="$work/center$ncenter.log"; C_CA="$work/ca$ncenter.pem"
	: >"$log" # there before serve is: it is read at once below
	# serve reads the manifests once at start: they are written before this is called.
	"$fc" serve -listen 127.0.0.1:0 -public-host 127.0.0.1 -control 127.0.0.1:0 -ca-out "$C_CA" -dl "$dl" \
		-release-key "$dist/test-keys/release.key" -heartbeat 1 "$@" 2>"$log" &
	C_PID=$!; pids="$pids $C_PID"
	C_URL=""; C_CTL=""
	n=0
	while [ "$n" -lt 100 ]; do
		line="$(sed -n 's|^cmt-fakecenter: center \(https://[^,]*\), control \(http://.*\)$|\1 \2|p' "$log")"
		if [ -n "$line" ]; then C_URL=${line%% *}; C_CTL=${line#* }; break; fi
		kill -0 "$C_PID" 2>/dev/null || fail "cmt-fakecenter exited at start: $(cat "$log")"
		sleep 0.1
		n=$((n + 1))
	done
	{ [ -n "$C_URL" ] && [ -s "$C_CA" ]; } || fail "cmt-fakecenter did not report that it is ready"
}
stop_center() { kill -TERM "$C_PID" 2>/dev/null || true; wait "$C_PID" 2>/dev/null || true; }
ctl_get() { "$fc" ctl "$main_ctl$1"; }
ctl_post() { "$fc" ctl "$main_ctl$1" "$2"; }
wait_node() { # <node> <version> [timeout]
	ctl_get "/wait?node=$1&version=$2&platform=merlin&timeout=${3:-60}" >/dev/null
}

# refused <exit code> <text> <install.sh args...>: install.sh exits with that code, says
# the text and leaves nothing behind.
refused() {
	want="$1"; text="$2"; shift 2
	rc=0
	sh "$inst" "$@" >"$work/out" 2>&1 || rc=$?
	[ "$rc" = "$want" ] || fail "install.sh $*: exit $rc, want $want: $(cat "$work/out")"
	grep -q -- "$text" "$work/out" || fail "install.sh $*: no '$text' in: $(cat "$work/out")"
	assert_clean "after install.sh $*"
	[ ! -s /tmp/fake-nvram ] || fail "install.sh $*: nvram was written: $(cat /tmp/fake-nvram)"
}
# run_inst <args>: install.sh against the main center, with its CA.
run_inst() { sh "$inst" --base-url "$main_url" --extra-ca "$main_ca" "$@"; }
# install_ok <out file> <args>: must exit 0; the output is shown and kept.
install_ok() {
	out="$1"; shift
	rc=0
	run_inst "$@" >"$out" 2>&1 || rc=$?
	cat "$out"
	[ "$rc" = 0 ] || fail "install.sh $*: exit $rc"
}
# A manifest of its own, next to the real builds, served by a center of its own.
refuse_manifest() { # <name> <text> <manifest file>
	d="$work/dl-$1"
	mkdir -p "$d/agent"
	ln -s "$dist/dl/agent/$t1" "$d/agent/$t1"
	cp "$3" "$d/agent/stable.txt"
	start_center "$d"
	refused 1 "$2" --token tok --base-url "$C_URL" --extra-ca "$C_CA"
	stop_center
}
hide_ca() { mv "$CA_SYS" "$work/ca-bundle.orig"; }
restore_ca() { if [ -f "$work/ca-bundle.orig" ]; then mv "$work/ca-bundle.orig" "$CA_SYS"; fi; }

# --- the center the real installs talk to ---------------------------------------------
# -dl serves dist/dl; agent/stable.txt is served with https://www.cloud.me/dl/ replaced by this center.
start_center "$dist/dl" -token tok=nMerlin1 -token tok2=nMerlin2 -token tok3=nMerlin3 -token tokrom=nMerlinRom \
	-token tokopt=nMerlinOpt -token tokscr=nMerlinScr -token toknf=nMerlinFile
main_url="$C_URL"; main_ctl="$C_CTL"; main_ca="$C_CA"; main_pid="$C_PID"

# --- 1. everything install.sh refuses leaves the machine as it was ----------------------
refused 2 "unknown option" --bogus
refused 2 "needs a value" --token
refused 2 "needs a value" --base-url
refused 2 "needs a value" --extra-ca
refused 2 "https://" --base-url http://example.com
refused 2 "not allowed" --token "two words"
refused 2 "needs a value" --token-file
refused 2 "no such file" --token-file /nonexistent/token
printf '\ntok\n' >"$work/token"; refused 2 "no token in the first line" --token-file "$work/token"
echo "two words" >"$work/token"; refused 2 "not allowed" --token-file "$work/token"
echo tok >"$work/token"; refused 2 "use one of them" --token tok --token-file "$work/token"
refused 2 "not allowed" --base-url "https://example.com/?x=1"
refused 2 "no such file" --extra-ca /nonexistent/ca.pem
{ sh "$inst" --help >"$work/out" && grep -q -- "--uninstall" "$work/out"; } || fail "--help does not print the usage"
rc=0; su -s /bin/sh nobody -c "sh $inst --token tok" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "as root" "$work/out"; } || fail "not root: exit $rc: $(cat "$work/out")"
refused 1 "nvram" --token tok --base-url "$main_url" --extra-ca "$main_ca"          # not a Merlin router
install -m 0755 "$pk/test/fake-nvram" /usr/sbin/nvram
refused 1 "JFFS" --token tok --base-url "$main_url" --extra-ca "$main_ca"           # no /jffs yet
mkdir -p /jffs
# A router whose custom scripts were never used has no /jffs/scripts. Something that is not a
# directory in its place is refused before anything is stopped or written.
: >/jffs/scripts
refused 1 "not a directory" --token tok --base-url "$main_url" --extra-ca "$main_ca"
rm -f /jffs/scripts
# Without the directory the installer makes it (root, 0755) and the boot script in it.
install_ok "$work/out-noscripts" --token tokscr
grep -q "connected as node nMerlinScr" "$work/out-noscripts" || fail "no install without /jffs/scripts"
{ [ -d /jffs/scripts ] && [ ! -L /jffs/scripts ]; } || fail "/jffs/scripts was not made"
{ [ "$(stat -c %a /jffs/scripts)" = 755 ] && [ "$(stat -c %U /jffs/scripts)" = root ]; } || fail "/jffs/scripts: mode $(stat -c %a /jffs/scripts), owner $(stat -c %U /jffs/scripts)"
{ [ -x "$HOOK" ] && [ "$(sed -n 1p "$HOOK")" = '#!/bin/sh' ] && grep -qx "$ADDON/cloudme-test.sh start & # cloudme-test" "$HOOK"; } \
	|| fail "services-start is not what a new one should be: $(cat "$HOOK")"
sh "$inst" --uninstall >/dev/null
! grep -q '# cloudme-test$' "$HOOK" || fail "hook line left after the uninstall: $(cat "$HOOK")"
# The token from a file: no command has it as an argument at any time, which every user of the
# router could read. What runs is written down all the while (the test's own center, which is
# started with its tokens, left out).
printf ' toknf \r\nsecond line\n' >"$work/token"; chmod 0600 "$work/token"
(while :; do for f in /proc/[0-9]*/cmdline; do { tr '\0' ' ' <"$f"; echo; } 2>/dev/null || true; done; done) >"$work/ps" 2>/dev/null &
ps_pid=$!; pids="$pids $ps_pid"
install_ok "$work/out-file" --token-file "$work/token"
kill "$ps_pid"; wait "$ps_pid" 2>/dev/null || true
grep -q "connected as node nMerlinFile" "$work/out-file" || fail "no install with --token-file"
! grep -q "can read" "$work/out-file" || fail "a warning about a token file that only root can read"
grep -v 'cmt-fakecenter' "$work/ps" >"$work/ps.ours"; rm -f "$work/ps"
grep -q -- "--token-file $work/token" "$work/ps.ours" || fail "the list of what ran lacks the installer"
! grep -q toknf "$work/ps.ours" || fail "the token of --token-file is an argument of a command: $(grep -m 3 toknf "$work/ps.ours")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$CONF" || fail "the token of --token-file is left in agent.conf"
[ "$(wc -l <"$work/token")" = 2 ] || fail "the owner's token file was changed"
sh "$inst" --uninstall >/dev/null
step "the token from a file (--token-file): connected as nMerlinFile, never an argument of a command, gone from agent.conf"
rm -rf /jffs/scripts /tmp/fake-nvram /tmp/fake-nvram.log   # back to the router before this case
step "without /jffs/scripts: a file in its place is refused untouched; otherwise it is made (0755, root) with the boot script in it"
mkdir -p /jffs/scripts
# The boot script of a user who has other lines in it: no newline at the end, not executable.
printf '#!/bin/sh\necho mine1\necho mine2' > "$HOOK"
chmod 0644 "$HOOK"
hook_sum="$(cksum <"$HOOK")"
step "usage errors exit 2; a non-root user, a machine without nvram and one without JFFS exit 1; nothing is installed"

# An unsupported CPU (uname is shadowed first on the installer's PATH).
# shellcheck disable=SC2016  # the text of the stand-in script
printf '#!/bin/sh\nif [ "${1:-}" = -m ]; then echo sparc64; else exec /bin/uname "$@"; fi\n' >/usr/sbin/uname
chmod 0755 /usr/sbin/uname
refused 1 "unsupported CPU sparc64" --token tok --base-url "$main_url" --extra-ca "$main_ca"
rm -f /usr/sbin/uname
# No CA bundle anywhere and no --extra-ca: the agent could not verify the center.
hide_ca
refused 1 "CA certificate" --token tok --base-url "$main_url"
# On Entware the single bundle file comes from ca-bundle; ca-certificates installs one file per certificate.
grep -q 'opkg install ca-bundle' "$work/out" || fail "the message about a missing CA bundle does not say: opkg install ca-bundle: $(cat "$work/out")"
restore_ca
! grep -q 'opkg install ca-certificates' "$inst" "$svc" /src/agent/README.md || fail "a script or the README still says: opkg install ca-certificates"
grep -q 'opkg install ca-bundle' /src/agent/README.md || fail "the README does not say: opkg install ca-bundle"
# A link in place of the add-on directory is not followed.
mkdir "$work/victim"; echo keep > "$work/victim/keep"
mkdir -p /jffs/addons
ln -s "$work/victim" "$ADDON"
rc=0; run_inst --token tok >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "symbolic link" "$work/out"; } || fail "a linked add-on directory: exit $rc: $(cat "$work/out")"
[ "$(ls "$work/victim")" = keep ] || fail "the installer wrote through the link: $(ls "$work/victim")"
rm -f "$ADDON"
assert_clean "after a linked add-on directory"
step "an unsupported CPU, no CA bundle (without --extra-ca) and a linked add-on directory are refused; nothing is installed"

# A download that stops early must not run half an installer: the script is functions and one
# last call, so a truncated copy does nothing.
head -c 3000 "$inst" | sh -s -- --token tok --base-url "$main_url" --extra-ca "$main_ca" >"$work/out" 2>&1 || true
! grep -q "downloading" "$work/out" || fail "a truncated install.sh ran: $(cat "$work/out")"
assert_clean "after a truncated install.sh"
sed '$d' "$inst" | sh -s -- --token tok --base-url "$main_url" --extra-ca "$main_ca" >"$work/out" 2>&1 || true
! grep -q "downloading" "$work/out" || fail "install.sh without its last line ran: $(cat "$work/out")"
assert_clean "after install.sh without its last line"
# Cut right after the word main of the last line: with a bare `main "$@"` as the last line,
# that ran main without its arguments (an --uninstall became an install). In braces, the
# cut is a syntax error and nothing runs.
sed '$s/main.*/main/' "$inst" >"$work/cut-main.sh"
[ "$(tail -n 1 "$work/cut-main.sh")" != "$(tail -n 1 "$inst")" ] || fail "the cut after main did not change the last line"
sh -s -- --uninstall <"$work/cut-main.sh" >"$work/out" 2>&1 || true
! grep -q '^cloudme-test:' "$work/out" || fail "install.sh cut after main ran: $(cat "$work/out")"
assert_clean "after install.sh cut after main"
step "a truncated install.sh does nothing"

# Manifests that must not be trusted. Each one is served by a center of its own, and the
# real build is downloadable from all of them: only the installer's checks stop it.
manifest="$dist/dl/agent/stable.txt"
zeros="$(printf '%064d' 0)"
awk -v z="$zeros" '$1 == "merlin" && $2 == "amd64" { $3 = z } { print }' "$manifest" >"$work/m-sha"
awk '$1 == "merlin" && $2 == "amd64" { $4 = $4 + 1 } { print }' "$manifest" >"$work/m-size"
grep -v '^merlin amd64 ' "$manifest" >"$work/m-norow" || true
sed 's#https://www.cloud.me/dl/#https://evil.example/dl/#' "$manifest" >"$work/m-foreign"
sed '/^merlin amd64 /s#https://www.cloud.me/dl/agent/#https://www.cloud.me/dl/agent/../agent/#' "$manifest" >"$work/m-dotdot"
sed '/^merlin amd64 /s#$#?x=1#' "$manifest" >"$work/m-query"
refuse_manifest sha "checksum mismatch" "$work/m-sha"
refuse_manifest size "size mismatch" "$work/m-size"
refuse_manifest norow "no stable Merlin build for amd64" "$work/m-norow"
# The next three are refused before anything is downloaded: the message is not "download failed".
refuse_manifest foreign "unexpected download URL" "$work/m-foreign"
! grep -q "download failed" "$work/out" || fail "a foreign URL was fetched: $(cat "$work/out")"
refuse_manifest dotdot "unexpected download URL" "$work/m-dotdot"
! grep -q "download failed" "$work/out" || fail "a URL with .. was fetched: $(cat "$work/out")"
refuse_manifest query "unexpected download URL" "$work/m-query"
! grep -q "download failed" "$work/out" || fail "a URL with a query was fetched: $(cat "$work/out")"
step "a wrong checksum or size, no build for this CPU and URLs outside <base>/dl/ (a foreign host, .., a query) are refused; nothing is installed"

# Downloads that must not be trusted: a server that redirects, never stops, or brings nothing, and
# one that is only slow. On a router they go to RAM.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=127.0.0.1 \
	-addext subjectAltName=IP:127.0.0.1 -keyout "$work/bad.key" -out "$work/bad.pem" 2>/dev/null
python3 -I "$pk/test/bad-dl-server.py" "$work/bad.pem" "$work/bad.key" "$agent_v1" "$work/bad.log" merlin stable.txt >"$work/bad.port" 2>/dev/null &
pids="$pids $!"; n=0; while [ ! -s "$work/bad.port" ] && [ "$n" -lt 50 ]; do sleep 0.1; n=$((n + 1)); done
bad="https://127.0.0.1:$(cat "$work/bad.port")"
used_kb() { { du -sk "$work" 2>/dev/null || true; } | cut -f1; } # a file may go while it is counted
before_kb=$(used_kb)
bad_download() { # <case> <text>
	: >"$work/bad.log"
	CMT_INSTALL_STALL_SEC=2 TMPDIR="$work" timeout 90 sh "$inst" --token tok --base-url "$bad/$1" --extra-ca "$work/bad.pem" >"$work/out" 2>&1 &
	p=$!
	while kill -0 "$p" 2>/dev/null; do
		n=$(used_kb)
		if [ "${n:-0}" -ge $((before_kb + 60000)) ]; then kill "$p" || true; pkill curl || true; fail "download case $1: it does not stop writing"; fi
		sleep 0.1
	done
	rc=0; wait "$p" || rc=$?
	[ "$rc" = 1 ] || fail "download case $1: exit $rc (143: it hung): $(tail -n 5 "$work/out")"
	grep -q -- "$2" "$work/out" || fail "download case $1: no '$2' in: $(cat "$work/out")"
	assert_clean "after the download case $1"
}
bad_download redirlist "download failed"; ! grep -q '^/good/' "$work/bad.log" || fail "a redirect of the list was followed"
bad_download redirprog "download failed"; ! grep -q '^/good/' "$work/bad.log" || fail "a redirect of the program was followed"
for c in endlesslist endlessprog hanglist hangprog; do bad_download "$c" "download failed"; done
bad_download huge "malformed size"; bad_download big "malformed size"
bad_download slow "checksum mismatch"
step "downloads: redirects are not followed, a server that never stops or brings nothing is given up, a slow one is waited for, sizes beyond reason are refused"

# --- 2. the supervisor script with a stand-in agent -------------------------------------
# The stand-in records when it starts, what it inherited and where its stderr goes, and
# exits with the code in /tmp/stub-rc.
mkdir -p "$ADDON"
install -m 0755 "$svc" "$ADDON/cloudme-test.sh"
cat >"$ADDON/cloudme-test-agent" <<'EOF'
#!/bin/sh
echo "$(date +%s) CMT_LAUNCHED=${CMT_LAUNCHED-unset} SSL=${SSL_CERT_FILE-unset} fd2=$(readlink /proc/$$/fd/2) args=$*" >> /tmp/stub-starts
exit "$(cat /tmp/stub-rc)"
EOF
chmod 0755 "$ADDON/cloudme-test-agent"
wsv() { sh "$ADDON/cloudme-test.sh" "$@"; }
wait_starts() { # <count> <seconds>
	n=0
	while [ "$(grep -c . /tmp/stub-starts)" -lt "$1" ] && [ "$n" -lt $(($2 * 5)) ]; do sleep 0.2; n=$((n + 1)); done
	[ "$(grep -c . /tmp/stub-starts)" -ge "$1" ] || fail "the stand-in agent started $(grep -c . /tmp/stub-starts) times in $2 s, want $1: $(cat /tmp/stub-starts)"
}
# Crashes are restarted with a delay that doubles (5 s, 10 s, 20 s ...), never given up.
echo 3 >/tmp/stub-rc; : >/tmp/stub-starts
env CMT_LAUNCHED=1 sh "$ADDON/cloudme-test.sh" start
wait_starts 4 50
wsv stop
s1=$(sed -n 1p /tmp/stub-starts | cut -d' ' -f1); s2=$(sed -n 2p /tmp/stub-starts | cut -d' ' -f1); s3=$(sed -n 3p /tmp/stub-starts | cut -d' ' -f1)
s4=$(sed -n 4p /tmp/stub-starts | cut -d' ' -f1)
{ [ $((s2 - s1)) -ge 5 ] && [ $((s2 - s1)) -le 7 ]; } || fail "first restart after $((s2 - s1)) s, want about 5: $(cat /tmp/stub-starts)"
{ [ $((s3 - s2)) -ge 10 ] && [ $((s3 - s2)) -le 12 ]; } || fail "second restart after $((s3 - s2)) s, want about 10: $(cat /tmp/stub-starts)"
{ [ $((s4 - s3)) -ge 20 ] && [ $((s4 - s3)) -le 22 ]; } || fail "third restart after $((s4 - s3)) s, want about 20: $(cat /tmp/stub-starts)"
[ "$(grep -c 'CMT_LAUNCHED=unset' /tmp/stub-starts)" = "$(grep -c . /tmp/stub-starts)" ] \
	|| fail "CMT_LAUNCHED reached the agent: $(cat /tmp/stub-starts)"
[ "$(grep -c ' fd2=/dev/null ' /tmp/stub-starts)" = "$(grep -c . /tmp/stub-starts)" ] || fail "the agent's stderr is not an open /dev/null: $(cat /tmp/stub-starts)"
[ "$(grep -c " args=run --platform merlin --log-file $RUN/agent.log\$" /tmp/stub-starts)" = "$(grep -c . /tmp/stub-starts)" ] \
	|| fail "the agent is not started as: run --platform merlin --log-file $RUN/agent.log: $(cat /tmp/stub-starts)"
# Exit code 75 (upgrade, rollback) restarts at once and resets the delay.
echo 75 >/tmp/stub-rc; : >/tmp/stub-starts
wsv start
wait_starts 4 12
wsv stop
s1=$(sed -n 1p /tmp/stub-starts | cut -d' ' -f1); s4=$(sed -n 4p /tmp/stub-starts | cut -d' ' -f1)
[ $((s4 - s1)) -le 6 ] || fail "exit 75 is not restarted at once: 4 starts took $((s4 - s1)) s: $(cat /tmp/stub-starts)"
step "supervisor: crashes restart after 5 s, 10 s, 20 s ...; exit 75 at once; no CMT_LAUNCHED; stderr stays open"
# One supervisor, however often start is called; stop is prompt even while it waits to restart a crashed agent.
echo 3 >/tmp/stub-rc; : >/tmp/stub-starts
wsv start
out="$(wsv start)"
[ "$out" = "cloudme-test: already running" ] || fail "a second start said: $out"
[ "$(sup_pids | wc -l)" = 1 ] || fail "more than one supervisor: $(sup_pids)"
wait_starts 1 10
sleep 1   # the supervisor now waits 5 s to restart the agent
t0=$(date +%s); wsv stop; t1s=$(date +%s)
[ $((t1s - t0)) -le 3 ] || fail "stop took $((t1s - t0)) s"
{ [ -z "$(sup_pids)" ] && [ ! -e "$RUN/supervisor.pid" ]; } || fail "supervisor left after stop"
wsv stop   # repeatable
n=$(grep -c . /tmp/stub-starts); sleep 6
[ "$(grep -c . /tmp/stub-starts)" = "$n" ] || fail "the agent was started again after stop"
wsv start; wait_starts $((n + 1)) 10; wsv stop   # stop does not stop it for good: start removes the mark
step "supervisor: one instance only, stop is prompt and final, start works again"
# /tmp is shared: a /tmp/cloudme-test that another user made first (writable for everybody,
# with links to a file of root's in it) is set aside and made again; nothing is written
# through the links.
mkdir -p "$work/victim3"; echo keep >"$work/victim3/keep"
rm -rf "$RUN"; mkdir -m 0777 "$RUN"; chown 65534:65534 "$RUN"
for f in supervisor.pid stopping agent.log; do ln -s "$work/victim3/keep" "$RUN/$f"; done
echo 0 >/tmp/stub-rc; : >/tmp/stub-starts
wsv start; wait_starts 1 10; wsv stop
[ "$(cat "$work/victim3/keep")" = keep ] || fail "the supervisor wrote through a link in a $RUN that another user made"
[ "$(stat -c '%A %u' "$RUN")" = "drwxr-xr-x 0" ] || fail "$RUN is not a new 0755 directory of root's: $(stat -c '%A %u' "$RUN")"
q="$(find /tmp -maxdepth 1 -name 'cloudme-test.untrusted.*' | head -n 1)"
{ [ -n "$q" ] && [ -L "$q/cloudme-test/supervisor.pid" ] && [ "$(stat -c '%A %u' "$q")" = "drwx------ 0" ]; } \
	|| fail "the other user's $RUN was not set aside into a directory only root can enter: '$q'"
rm -rf "$RUN".untrusted.*
# A run directory of root's that others can write is set aside too; a FIFO in its place is removed.
chmod 0777 "$RUN"; wsv start; wsv stop
[ "$(stat -c '%A %u' "$RUN")" = "drwxr-xr-x 0" ] || fail "a $RUN that others can write was kept: $(stat -c '%A %u' "$RUN")"
rm -rf "$RUN" "$RUN".untrusted.*; mkfifo "$RUN"; wsv stop
{ [ -d "$RUN" ] && [ ! -p "$RUN" ]; } || fail "a FIFO in place of $RUN was not replaced"
step "supervisor: a $RUN that another user made first, or that others can write, is set aside and made again; links in it are not followed"
# The CA bundle is handed to the agent through SSL_CERT_FILE (Go knows /etc/ssl/certs/..., not the firmware's /rom/... or Entware's /opt/...).
echo 0 >/tmp/stub-rc
ssl_case() { # <expected SSL_CERT_FILE> [env assignment]
	: >/tmp/stub-starts
	env ${2:+"$2"} sh "$ADDON/cloudme-test.sh" start
	wait_starts 1 10
	wsv stop
	grep -q " SSL=$1 " /tmp/stub-starts || fail "SSL_CERT_FILE: want $1, got: $(cat /tmp/stub-starts)"
}
ssl_case "$CA_SYS"
[ ! -e "$CA_COPY" ] || fail "a copy of the CA bundle was made although /etc has one"
hide_ca
mkdir -p /rom/etc/ssl/certs /opt/etc/ssl/certs
cp "$work/ca-bundle.orig" /rom/etc/ssl/certs/ca-certificates.crt
cp "$work/ca-bundle.orig" "$CA_OPT"
ssl_case /rom/etc/ssl/certs/ca-certificates.crt
[ ! -e "$CA_COPY" ] || fail "a copy of the CA bundle was made although the firmware has one"
rm -f /rom/etc/ssl/certs/ca-certificates.crt
# Entware's bundle (on a USB drive) is not there at every boot: the agent gets a copy on JFFS.
ssl_case "$CA_COPY"
same "$CA_COPY" "$CA_OPT" || fail "the copy of the bundle on JFFS differs from /opt's"
{ [ "$(stat -c %a "$CA_COPY")" = 644 ] && [ "$(stat -c %U "$CA_COPY")" = root ]; } || fail "the copy: mode $(stat -c %a "$CA_COPY"), owner $(stat -c %U "$CA_COPY")"
[ ! -e "$CA_COPY.new" ] || fail "a .new file of the copy is left"
mv /opt/etc "$work/opt-etc"   # the drive is not mounted (yet)
ssl_case "$CA_COPY"
[ -s "$CA_COPY" ] || fail "the copy of the bundle is gone with /opt"
mv "$work/opt-etc" /opt/etc
echo "# a newer bundle" >>"$CA_OPT"
ssl_case "$CA_COPY"
same "$CA_COPY" "$CA_OPT" || fail "the copy of the bundle was not refreshed from /opt"
rm -rf /opt/etc "$CA_COPY"
ssl_case unset
ssl_case /custom/bundle.pem SSL_CERT_FILE=/custom/bundle.pem
restore_ca
step "supervisor: SSL_CERT_FILE is the first of /etc, /rom bundle, else a copy of Entware's /opt bundle on JFFS (refreshed, and used when /opt is not mounted), unset when none, never overridden"
rm -rf "$ADDON" "$RUN" /tmp/stub-starts /tmp/stub-rc /rom /opt/etc
assert_clean "after the supervisor tests"

# --- 3. a good install ----------------------------------------------------------------
: >/tmp/fake-nvram.log
install_ok "$work/out1" --token tok
grep -q "connected as node nMerlin1" "$work/out1" || fail "install did not report the node"
same "$ADDON/cloudme-test-agent" "$agent_v1" || fail "installed binary is not the stable merlin/amd64 build"
same "$ADDON/cloudme-test.sh" "$svc" || fail "installed cloudme-test.sh differs from the original"
{ [ "$(stat -c %a "$ADDON/cloudme-test-agent")" = 755 ] && [ "$(stat -c %a "$ADDON/cloudme-test.sh")" = 755 ]; } || fail "modes of the program or the supervisor script"
{ [ ! -e "$ADDON/cloudme-test-agent.new" ] && [ ! -e "$ADDON/cloudme-test.sh.new" ] && [ ! -e "$CONF.new" ]; } || fail "a .new file is left: $(ls "$ADDON")"
[ "$(nvram get jffs2_scripts)" = 1 ] || fail "JFFS custom scripts not enabled"
[ "$(grep -c . /tmp/fake-nvram.log)" = 1 ] || fail "nvram commit calls: $(cat /tmp/fake-nvram.log)"
[ "$(grep -c '# cloudme-test$' "$HOOK")" = 1 ] || fail "hook line missing or duplicated in $HOOK: $(cat "$HOOK")"
grep -qx "$ADDON/cloudme-test.sh start & # cloudme-test" "$HOOK" || fail "the hook line is not as documented: $(cat "$HOOK")"
[ -x "$HOOK" ] || fail "services-start not executable"
# The user's own lines are intact and ours is on a line of its own, after them.
[ "$(sed -n 1,3p "$HOOK")" = "$(printf '#!/bin/sh\necho mine1\necho mine2')" ] || fail "the user's lines of services-start changed: $(cat "$HOOK")"
[ "$(stat -c %a "$CONF")" = 600 ] || fail "agent.conf mode $(stat -c %a "$CONF")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$CONF" || fail "token left in agent.conf"
grep -qx "CMT_CENTER=$main_url" "$CONF" || fail "CMT_CENTER missing"
grep -qx "CMT_FALLBACK_URL=wss://${main_url#https://}/v1/ws" "$CONF" || fail "CMT_FALLBACK_URL missing"
grep -qx "CMT_EXTRA_CA=$ADDON/extra-ca.pem" "$CONF" || fail "CMT_EXTRA_CA missing"
same "$ADDON/extra-ca.pem" "$main_ca" || fail "extra-ca.pem is not the CA given"
wait_node nMerlin1 "$t1" || fail "no merlin session"
wsv status >/dev/null || fail "cloudme-test.sh status does not say connected"
apid="$(agent_pids)"; spid="$(cat "$RUN/supervisor.pid")"
{ [ -n "$apid" ] && [ "$(echo "$apid" | wc -l)" = 1 ]; } || fail "want one agent, have: $apid"
for e in "$apid" "$spid"; do
	! tr '\0' '\n' <"/proc/$e/environ" | grep -q '^CMT_LAUNCHED=' || fail "CMT_LAUNCHED in the environment of $e"
done
[ "$(readlink "/proc/$apid/fd/2")" = /dev/null ] || fail "the agent's stderr is $(readlink "/proc/$apid/fd/2")"
tr '\0' '\n' <"/proc/$apid/environ" | grep -qx "SSL_CERT_FILE=$CA_SYS" || fail "the agent was not given the CA bundle"
[ ! -e "$CA_COPY" ] || fail "a copy of the CA bundle was made although /etc has one"
[ -s "$RUN/agent.log" ] || fail "no agent log"
step "install: the stable amd64 build, the supervisor script, settings and boot hook (the user's lines kept), nvram; connected as nMerlin1; token gone"

# --- 4. running it again keeps the owner's settings and the identity ---------------------------
echo 'CMT_MAX_CONCURRENCY=3' >>"$CONF"
echo 'echo mine3' >>"$HOOK"     # added by hand after the install
id_before="$(cksum <"$ADDON/identity.json")"
echo "a copy from a time when only /opt had a bundle" >"$CA_COPY"
# Piped the way the one-liner does it: the script comes on stdin.
rc=0
# shellcheck disable=SC2002  # a pipe, not a file, as in curl | sh
cat "$inst" | sh -s -- --base-url "$main_url" --extra-ca "$main_ca" >"$work/out2" 2>&1 || rc=$?
cat "$work/out2"
[ "$rc" = 0 ] || fail "install.sh piped into sh: exit $rc"
grep -q "connected as node nMerlin1" "$work/out2" || fail "the second run did not report the node"
grep -qx 'CMT_MAX_CONCURRENCY=3' "$CONF" || fail "the owner's setting was lost"
[ "$(grep -c '^CMT_CENTER=' "$CONF")" = 1 ] || fail "CMT_CENTER written twice"
[ "$(cksum <"$ADDON/identity.json")" = "$id_before" ] || fail "identity.json changed"
[ "$(grep -c '# cloudme-test$' "$HOOK")" = 1 ] || fail "hook duplicated by a reinstall: $(cat "$HOOK")"
grep -qx 'echo mine3' "$HOOK" || fail "a line added by hand to services-start was lost"
{ [ "$(agent_pids | wc -l)" = 1 ] && [ "$(sup_pids | wc -l)" = 1 ]; } || fail "after a rerun: agents $(agent_pids), supervisors $(sup_pids)"
[ "$(grep -c . /tmp/fake-nvram.log)" = 1 ] || fail "nvram committed again although nothing changed"
[ ! -e "$CA_COPY" ] || fail "a copy of the CA bundle that is not needed was kept"
step "second run (piped): same node, the owner's settings and the hand-added boot line kept, one hook line, one agent, one supervisor"

# --- 5. an upgrade the agent makes itself, a crash, a reboot ------------------------------------
sup_before="$(cat "$RUN/supervisor.pid")"
ctl_post /offer "{\"node_id\":\"nMerlin1\",\"file\":\"agent/$t2/cloudme-test-agent-$t2-router-amd64\",\"platform\":\"merlin\",\"arch\":\"amd64\"}" >/dev/null \
	|| fail "offer failed"
wait_node nMerlin1 "$t2" 120 || fail "supervisor did not restart into $t2"
[ -x "$ADDON/bin/cloudme-test-agent-$t2" ] || fail "upgrade not on /jffs: $(ls "$ADDON/bin" 2>&1)"
[ "$(cat "$RUN/supervisor.pid")" = "$sup_before" ] || fail "the supervisor was restarted by the upgrade"
n=0; while grep -q '"pending"' "$ADDON/bin/state.json" 2>/dev/null && [ "$n" -lt 60 ]; do sleep 1; n=$((n + 1)); done
! grep -q '"pending"' "$ADDON/bin/state.json" || fail "the upgrade was not confirmed: $(cat "$ADDON/bin/state.json")"
step "upgrade: the agent exited with 75, the supervisor restarted it into $t2 from /jffs, the upgrade is confirmed"
old_agent="$(agent_pids)"
kill -9 "$old_agent"
n=0; new_agent=""
while [ "$n" -lt 80 ]; do
	new_agent="$(agent_pids)"
	if [ -n "$new_agent" ] && [ "$new_agent" != "$old_agent" ]; then break; fi
	sleep 0.5; n=$((n + 1))
done
{ [ -n "$new_agent" ] && [ "$new_agent" != "$old_agent" ]; } || fail "a killed agent was not restarted"
wait_node nMerlin1 "$t2" || fail "no session after the agent was killed"
[ "$(cat "$RUN/supervisor.pid")" = "$sup_before" ] || fail "the supervisor changed after a crash"
step "a killed agent is restarted by the supervisor and reconnects"
# An agent that lost its supervisor (it was killed) is replaced by start, not doubled; restart works.
orphan="$(agent_pids)"
kill -9 "$(cat "$RUN/supervisor.pid")"
sleep 1
[ "$(agent_pids)" = "$orphan" ] || fail "the agent did not outlive its supervisor"
wsv start
# start has stopped the orphan before it returns (a zombie has no command line and does not count).
! agent_pids | grep -qx "$orphan" || fail "start left the agent that lost its supervisor running"
{ wait_new_agent "$orphan" && [ "$(sup_pids | wc -l)" = 1 ]; } \
	|| fail "start did not replace the agent that lost its supervisor: agents $(agent_pids) (was $orphan), supervisors $(sup_pids)"
wait_node nMerlin1 "$t2" || fail "no session after start replaced an orphaned agent"
before="$(agent_pids)"
wsv restart
{ wait_new_agent "$before" && [ "$(sup_pids | wc -l)" = 1 ]; } \
	|| fail "restart: agents $(agent_pids) (was $before), supervisors $(sup_pids)"
wait_node nMerlin1 "$t2" || fail "no session after a restart"
step "start replaces an agent that lost its supervisor; restart gives one new agent and one supervisor"
# Simulated reboot: RAM is gone, services-start runs again, the upgrade stays on /jffs. An agent
# that does not react to SIGTERM (it is stopped) is killed after CMT_STOP_SEC seconds.
kill -STOP "$(agent_pids)"
t0=$(date +%s); env CMT_STOP_SEC=2 sh "$ADDON/cloudme-test.sh" stop || fail "stop failed for an agent that ignores SIGTERM"; t1s=$(date +%s)
[ $((t1s - t0)) -le 8 ] || fail "stop took $((t1s - t0)) s with CMT_STOP_SEC=2"
! agent_running || fail "agent still running after stop (a stopped agent must be killed)"
[ -z "$(sup_pids)" ] || fail "supervisor still running after stop"
rm -rf "$RUN"
sh "$HOOK" >/dev/null
sleep 2
wait_node nMerlin1 "$t2" || fail "not back as $t2 after a reboot"
{ [ "$(agent_pids | wc -l)" = 1 ] && [ "$(sup_pids | wc -l)" = 1 ]; } || fail "after the reboot: agents $(agent_pids), supervisors $(sup_pids)"
step "reboot: services-start starts the supervisor, the agent comes back as $t2"

# --- 6. a status file left by an earlier instance is not believed ---------------------------------
stale() { # <phase> <connected>
	mkdir -p "$RUN"
	printf '{"version":"%s","node_id":"nStale","platform":"merlin","phase":"%s","connected":%s,"running_tasks":0,"buffered_results":0,"traffic_day_bytes":0,"traffic_month_bytes":0,"updated_unix_ms":1}\n' \
		"$t1" "$1" "$2" >"$RUN/status.json"
}
wsv stop
stale need_token false
# Beside the lock file of the agent that is gone, status says that nothing runs.
"$ADDON/cloudme-test-agent" status --platform merlin >"$work/stale.out" 2>&1 && fail "a stale status counts as connected"
grep -q '"phase": "not_running"' "$work/stale.out" || fail "status does not say that the agent is gone: $(cat "$work/stale.out")"
install_ok "$work/out5"
grep -q "connected as node nMerlin1" "$work/out5" || fail "a stale need_token status was believed: $(cat "$work/out5")"
wsv stop
stale connected true
install_ok "$work/out6"
grep -q "connected as node nMerlin1" "$work/out6" || fail "the stale connected status was not replaced: $(cat "$work/out6")"
! grep -q nStale "$work/out6" || fail "a stale connected status was believed: $(cat "$work/out6")"
step "a stale need_token or connected status file from an earlier instance is not believed"

# --- 7. uninstall deletes everything ---------------------------------------------------------------
sh "$inst" --uninstall
assert_clean_but_hook() {
	for p in "$ADDON" "$RUN"; do { [ ! -e "$p" ] && [ ! -L "$p" ]; } || fail "$1: $p exists"; done
	! agent_running || fail "$1: an agent is running"
	[ -z "$(sup_pids)" ] || fail "$1: a supervisor is running"
}
assert_clean_but_hook "after --uninstall"
! grep -q '# cloudme-test$' "$HOOK" || fail "hook line left after uninstall: $(cat "$HOOK")"
[ "$(sed -n 1,3p "$HOOK")" = "$(printf '#!/bin/sh\necho mine1\necho mine2')" ] || fail "uninstall changed the user's lines of services-start: $(cat "$HOOK")"
grep -qx 'echo mine3' "$HOOK" || fail "uninstall removed a line it did not write: $(cat "$HOOK")"
[ -x "$HOOK" ] || fail "services-start is not executable after the uninstall"
sh "$inst" --uninstall >/dev/null || fail "--uninstall is not repeatable"
# The hook file is replaced, never rewritten in place: when the new copy cannot be written
# (here a directory is in its way) the old file stays as it was, and the uninstall says so.
echo "$ADDON/cloudme-test.sh start & # cloudme-test" >>"$HOOK"
hook_before="$(cksum <"$HOOK")"
mkdir "$HOOK.cloudme-test.new"
sh "$inst" --uninstall >"$work/out" 2>&1 || fail "--uninstall failed when the hook could not be rewritten: $(cat "$work/out")"
grep -q "remove it yourself" "$work/out" || fail "no word that the hook line is still there: $(cat "$work/out")"
[ "$(cksum <"$HOOK")" = "$hook_before" ] || fail "services-start changed although its new copy could not be written"
rmdir "$HOOK.cloudme-test.new"
sh "$inst" --uninstall >/dev/null
! grep -q '# cloudme-test$' "$HOOK" || fail "hook line left after uninstall: $(cat "$HOOK")"
{ [ -x "$HOOK" ] && [ ! -e "$HOOK.cloudme-test.new" ]; } || fail "services-start lost its mode, or the new copy was left"
step "uninstall: no file, no process and only the hook line removed (the user's lines stay); it can be repeated; the hook file is replaced atomically"
# A link in place of /tmp/cloudme-test or of the add-on directory is removed, not followed.
mkdir "$work/victim2"; echo keep > "$work/victim2/keep"
ln -s "$work/victim2" "$RUN"
rm -rf "$ADDON"; ln -s "$work/victim" "$ADDON"
sh "$inst" --uninstall >/dev/null
{ [ ! -e "$RUN" ] && [ ! -L "$RUN" ] && [ ! -e "$ADDON" ] && [ ! -L "$ADDON" ]; } || fail "--uninstall left a link"
{ [ "$(cat "$work/victim2/keep")" = keep ] && [ "$(cat "$work/victim/keep")" = keep ]; } || fail "--uninstall followed a link"
# A directory in their place that others can write, or that is not root's, is left alone.
mkdir -m 0777 "$RUN" "$ADDON"; echo keep > "$RUN/f"; echo keep > "$ADDON/f"
sh "$inst" --uninstall >"$work/out" 2>&1 || fail "--uninstall failed with directories that others can write: $(cat "$work/out")"
{ [ "$(cat "$RUN/f")" = keep ] && [ "$(cat "$ADDON/f")" = keep ]; } || fail "--uninstall removed a directory that others can write"
grep -q "it was left alone" "$work/out" || fail "--uninstall did not say what it left alone: $(cat "$work/out")"
rm -rf "$RUN" "$ADDON"
step "uninstall removes links in the place of its directories without following them, and leaves directories others can write alone"

# --- 8. the token: used up, never used, missing ---------------------------------------------------
# tok was spent by the first install: the center says so and install.sh must say so too, and not
# leave the dead token in agent.conf.
rc=0; run_inst --token tok >"$work/out7" 2>&1 || rc=$?
[ "$rc" = 1 ] || fail "a reused token: exit $rc, want 1: $(cat "$work/out7")"
grep -q "rejected" "$work/out7" || fail "no clear message for a rejected token: $(cat "$work/out7")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$CONF" || fail "the rejected token stays in agent.conf"
! agent_running || fail "the agent still runs after the rejection"
sh "$inst" --uninstall >/dev/null
# A token that has not been used yet stays in agent.conf until the agent has connected (here the
# installer does not wait for it); running it again without the token finishes the job.
rc=0; env CMT_INSTALL_WAIT_SEC=0 sh "$inst" --base-url "$main_url" --extra-ca "$main_ca" --token tok2 >"$work/out8" 2>&1 || rc=$?
cat "$work/out8"
[ "$rc" = 0 ] || fail "installed but not connected: exit $rc, want 0: $(cat "$work/out8")"
grep -q "not connected yet" "$work/out8" || fail "no hint that the agent has not connected: $(cat "$work/out8")"
grep -q "still stored" "$work/out8" || fail "no hint that the token is still stored: $(cat "$work/out8")"
grep -qx 'CMT_TOKEN=tok2' "$CONF" || fail "the token was not kept for the agent"
[ "$(stat -c %a "$CONF")" = 600 ] || fail "agent.conf mode with a token: $(stat -c %a "$CONF")"
n=0; while ! grep -q '"node_id"' "$ADDON/identity.json" 2>/dev/null && [ "$n" -lt 60 ]; do sleep 0.5; n=$((n + 1)); done
grep -q '"node_id"' "$ADDON/identity.json" || fail "the agent did not register with the kept token"
install_ok "$work/out9"
grep -q "connected as node nMerlin2" "$work/out9" || fail "the second run did not connect: $(cat "$work/out9")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$CONF" || fail "token left in agent.conf after connecting"
sh "$inst" --uninstall >/dev/null
# Neither a token nor an identity: nothing can happen, and it says so.
rc=0; run_inst >"$work/out10" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q -- "--token" "$work/out10"; } || fail "no token: exit $rc: $(cat "$work/out10")"
sh "$inst" --uninstall >/dev/null
assert_clean_but_hook "after the token cases"
step "a rejected token is reported and dropped; an unused one stays until the agent connects (and the message says so); none at all is reported"

# --- 9. the CA bundle ----------------------------------------------------------------------------
# Only the firmware keeps one (/rom/...): Go does not look there, so the supervisor hands it to
# the agent. It holds the test center's CA, so neither the installer's downloads nor the agent
# need --extra-ca.
hide_ca
mkdir -p /rom/etc/ssl/certs
cat "$work/ca-bundle.orig" "$main_ca" >/rom/etc/ssl/certs/ca-certificates.crt
rc=0; sh "$inst" --token tokrom --base-url "$main_url" >"$work/out11" 2>&1 || rc=$?
cat "$work/out11"
[ "$rc" = 0 ] || fail "install with the firmware's CA bundle: exit $rc"
grep -q "connected as node nMerlinRom" "$work/out11" || fail "no connection with the firmware's CA bundle only: $(cat "$work/out11")"
! grep -q '^CMT_EXTRA_CA=' "$CONF" || fail "CMT_EXTRA_CA set without --extra-ca"
tr '\0' '\n' <"/proc/$(agent_pids)/environ" | grep -qx 'SSL_CERT_FILE=/rom/etc/ssl/certs/ca-certificates.crt' || fail "the agent was not given /rom/etc/ssl/certs/ca-certificates.crt"
sh "$inst" --uninstall >/dev/null
rm -rf /rom
# Only Entware keeps one (/opt/..., on a USB drive). The installer copies it to JFFS and the
# agent is given the copy, because after a reboot services-start runs before the drive is
# mounted: the agent must connect without /opt.
mkdir -p /opt/etc/ssl/certs
cat "$work/ca-bundle.orig" "$main_ca" >"$CA_OPT"
rc=0; sh "$inst" --token tokopt --base-url "$main_url" >"$work/out13" 2>&1 || rc=$?
cat "$work/out13"
[ "$rc" = 0 ] || fail "install with Entware's CA bundle: exit $rc"
grep -q "connected as node nMerlinOpt" "$work/out13" || fail "no connection with Entware's CA bundle only: $(cat "$work/out13")"
same "$CA_COPY" "$CA_OPT" || fail "the installer did not copy Entware's CA bundle to $CA_COPY"
{ [ "$(stat -c %a "$CA_COPY")" = 644 ] && [ "$(stat -c %U "$CA_COPY")" = root ]; } || fail "the copy: mode $(stat -c %a "$CA_COPY"), owner $(stat -c %U "$CA_COPY")"
[ ! -e "$CA_COPY.new" ] || fail "a .new file of the copy is left"
! grep -q '^CMT_EXTRA_CA=' "$CONF" || fail "CMT_EXTRA_CA set without --extra-ca"
tr '\0' '\n' <"/proc/$(agent_pids)/environ" | grep -qx "SSL_CERT_FILE=$CA_COPY" || fail "the agent was not given the copy $CA_COPY"
wsv stop
mv /opt/etc "$work/opt-etc"   # the drive is not mounted when services-start runs
rm -rf "$RUN"                  # reboot: RAM is gone
sh "$HOOK" >/dev/null
n=0; while ! wsv status >/dev/null 2>&1 && [ "$n" -lt 120 ]; do sleep 0.5; n=$((n + 1)); done
wsv status >/dev/null || fail "the agent did not connect after a reboot without /opt"
wait_node nMerlinOpt "$t1" || fail "no session after a reboot without /opt"
[ ! -e /opt/etc ] || fail "test setup: /opt/etc is back"
tr '\0' '\n' <"/proc/$(agent_pids)/environ" | grep -qx "SSL_CERT_FILE=$CA_COPY" || fail "after a reboot without /opt the agent was not given the copy"
same "$CA_COPY" "$work/opt-etc/ssl/certs/ca-certificates.crt" || fail "the copy changed while /opt was away"
sh "$inst" --uninstall >/dev/null
[ ! -e "$CA_COPY" ] || fail "uninstall left the copy of the CA bundle"
rm -rf "$work/opt-etc"
# No bundle at all but --extra-ca: allowed, the agent trusts that CA alone.
rc=0; run_inst --token tok3 >"$work/out12" 2>&1 || rc=$?
cat "$work/out12"
[ "$rc" = 0 ] || fail "install with --extra-ca and no CA bundle: exit $rc: $(cat "$work/out12")"
grep -q "connected as node nMerlin3" "$work/out12" || fail "no connection with --extra-ca and no CA bundle: $(cat "$work/out12")"
! tr '\0' '\n' <"/proc/$(agent_pids)/environ" | grep -q '^SSL_CERT_FILE=' || fail "SSL_CERT_FILE set although there is no bundle"
sh "$inst" --uninstall >/dev/null
restore_ca
assert_clean_but_hook "after the CA cases"
step "a CA bundle only in /rom is accepted and handed to the agent; one only in /opt is copied to JFFS and the agent connects after a reboot without /opt (the copy goes with the uninstall); with --extra-ca no bundle is needed"

[ "$(ctl_get /violations)" = "[]" ] || fail "contract violations: $(ctl_get /violations)"
kill -TERM "$main_pid"
rc=0; wait "$main_pid" || rc=$?
[ "$rc" = 0 ] || fail "cmt-fakecenter exited with $rc (contract violation?)"
echo "in-merlin: OK"
