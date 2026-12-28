#!/usr/bin/env bash
# Runs inside debian:13 (started by host-macos.sh).
# Usage: in-macos.sh <T1> <T2>
#
# Runs the macOS installer (agent/packaging/macos/install.sh) against cmt-fakecenter on
# loopback. There is no macOS in CI: test/fake-macos stands in for the system's commands
# (dscl, launchctl, sudo, pmset ...), and the program is the linux/amd64 test build, started
# with --platform macos, so that the paths, the settings and the status file are the real
# ones. What only a real macOS shows (code signatures, launchd itself, what the owner sees)
# is not tested here.
#
# What is checked: everything the installer must refuse (usage errors, not root, not macOS,
# an old macOS, an unsupported CPU, a full disk, links in place of its directories, a manifest
# that must not be trusted or has no macOS build) leaves the Mac untouched, a truncated
# installer does nothing; a good install (program, account, directories, plist, settings, the
# token gone, connected, not as root); a second run (identity and settings kept, a changed
# account id repaired); files that are not the account's
# (a lost account, a start as root, planted files and hard links); an upgrade the agent makes itself; links in the settings and status
# directories; the token used up, never used, missing; a service that was turned off (with
# launchctl, in the settings) or that macOS does not start; an account macOS does not let it make or delete; what it says about
# sleep and FileVault, and that it never changes them; the real line; the uninstall.
set -Eeuo pipefail
[ $# = 2 ] || { echo "usage: in-macos.sh <T1> <T2>" >&2; exit 2; }
t1="$1"; t2="$2"
: "${CMT_SCHEMA_DIR:?set CMT_SCHEMA_DIR to agent/proto/schema}"
dist=/src/dist; fc="$dist/tools/cmt-fakecenter"; pk=/src/agent/packaging; inst="$pk/macos/install.sh"
F=/tmp/fake-macos
acc=_cloudmetest; label=me.cloud.test-agent
plist=/Library/LaunchDaemons/$label.plist; pre=/Library/cloudme-test
agent=$pre/bin/cloudme-test-agent; conf=$pre/etc/agent.conf; ca=$pre/etc/extra-ca.pem
state=/private/var/db/cloudme-test; logs=/private/var/log/cloudme-test
work="$(mktemp -d)"; chmod 0755 "$work"
pids=()
C_URL="" C_CTL="" C_CA="" C_PID=""
steps=0

fail() {
  echo "FAIL $*"
  if [ -f "$logs/agent.log" ]; then echo "--- tail of agent.log"; tail -n 30 "$logs/agent.log"; fi
  if [ -f "$F/log" ]; then echo "--- changes asked of macOS"; tail -n 20 "$F/log"; fi
  for f in "$work"/center*.log; do [ -f "$f" ] && { echo "--- tail of $(basename "$f")"; tail -n 10 "$f"; }; done
  exit 1
}
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  for p in ${pids[@]+"${pids[@]}"}; do kill "$p" 2>/dev/null || true; done
  if [ -f "$F/svc/$label" ]; then kill "$(cat "$F/svc/$label")" 2>/dev/null || true; fi
  rm -rf "$work"
}
trap cleanup EXIT
trap 'echo "FAIL line $LINENO: $BASH_COMMAND"' ERR
step() { steps=$((steps + 1)); echo "ok $steps  $*"; }
same() { cmp -s "$1" "$2"; }
mode() { stat -c '%U:%G %a' "$1"; }

[ "$(uname -m)" = x86_64 ] || fail "this test runs the amd64 build and needs an x86_64 container"
[ -x "$fc" ] || fail "no $fc (make tools)"
b1="$dist/dl/agent/$t1/cloudme-test-agent-$t1-server-amd64"
b2="$dist/dl/agent/$t2/cloudme-test-agent-$t2-server-amd64"
for f in "$b1" "$b2"; do [ -f "$f" ] || fail "no $f (make build)"; done
apt-get update -qq && apt-get install -y -qq --no-install-recommends curl ca-certificates procps diffutils openssl python3 >/dev/null

# --- a Mac, as far as the installer sees it ---------------------------------------------
mkdir -p "$F/ds/Users" "$F/ds/Groups" /Library/LaunchDaemons /private/var/db /private/var/log /var/empty
grep -q '^wheel:' /etc/group || echo 'wheel:x:0:' >>/etc/group
[ -e /usr/bin/false ] || ln -s /bin/false /usr/bin/false
for c in find rm mv sleep; do cp "/usr/bin/$c" "/usr/bin/$c.real"; done
for c in find rm mv sleep uname sw_vers sysctl df shasum pmset fdesetup dscacheutil dscl sfltool profiles sudo launchctl; do
  /usr/bin/rm.real -f "/usr/bin/$c" "/usr/sbin/$c"; install -m 0755 "$pk/test/fake-macos" "/usr/bin/$c"
done
reset_mac() { rm -f "$F"/{os,cpu,version,arm64,free-mb,pmset,filevault,deny-ds,deny-user,deny-del,switched-off,sip,mdm,profiles,nostart,onstart,refuse-bootstrap,moved-old,moved-old.ran,no-wait}; }

# --- helpers ----------------------------------------------------------------------------
ncenter=0
start_center() { # <dl dir> [serve flags...]: sets C_URL C_CTL C_CA C_PID
  local dl="$1" log line; shift
  ncenter=$((ncenter + 1))
  log="$work/center$ncenter.log"; C_CA="$work/ca$ncenter.pem"
  "$fc" serve -listen 127.0.0.1:0 -public-host 127.0.0.1 -control 127.0.0.1:0 -ca-out "$C_CA" -dl "$dl" \
    -release-key "$dist/test-keys/release.key" -heartbeat 1 "$@" 2>"$log" &
  C_PID=$!; pids+=("$C_PID")
  C_URL="" C_CTL=""
  for _ in $(seq 100); do
    line="$(sed -n 's|^cmt-fakecenter: center \(https://[^,]*\), control \(http://.*\)$|\1 \2|p' "$log")"
    if [ -n "$line" ]; then read -r C_URL C_CTL <<<"$line"; break; fi
    kill -0 "$C_PID" 2>/dev/null || fail "cmt-fakecenter exited at start: $(cat "$log")"
    sleep 0.1
  done
  { [ -n "$C_URL" ] && [ -s "$C_CA" ]; } || fail "cmt-fakecenter did not report that it is ready"
  chmod 0644 "$C_CA"
}
stop_center() { kill -TERM "$C_PID" 2>/dev/null || true; wait "$C_PID" 2>/dev/null || true; }
ctl() { "$fc" ctl "$main_ctl$1" "${@:2}"; }
agent_running() { pgrep -f 'cloudme-test-agent.* run ' >/dev/null; }
assert_clean() { # <context>: nothing of the agent is on the Mac
  local p
  for p in "$plist" "$plist.new" "$pre" "$state" "$logs"; do
    { [ ! -e "$p" ] && [ ! -L "$p" ]; } || fail "$1: $p exists"
  done
  { [ ! -e "$F/ds/Users/$acc" ] && [ ! -e "$F/ds/Groups/$acc" ]; } || fail "$1: the account or the group exists"
  if getent passwd "$acc" >/dev/null || getent group "$acc" >/dev/null; then fail "$1: the account or the group is known"; fi
  ! launchctl print "system/$label" >/dev/null 2>&1 || fail "$1: the service is loaded"
  ! agent_running || fail "$1: an agent is running"
}
refused() { # <exit code> <text> <install.sh args...>: exits with that code, says the text, leaves nothing
  local want="$1" text="$2" rc=0; shift 2
  sh "$inst" "$@" >"$work/out" 2>&1 || rc=$?
  [ "$rc" = "$want" ] || fail "install.sh $*: exit $rc, want $want: $(cat "$work/out")"
  grep -q -- "$text" "$work/out" || fail "install.sh $*: no '$text' in: $(cat "$work/out")"
  assert_clean "after install.sh $*"
}
install_ok() { # <out file> <install.sh args...>
  local out="$1" rc=0; shift
  sh "$inst" "$@" >"$out" 2>&1 || rc=$?
  cat "$out"
  [ "$rc" = 0 ] || fail "install.sh $*: exit $rc"
}
uninstall_ok() { sh "$inst" --uninstall >"$work/out-un" 2>&1 || fail "--uninstall: exit $?: $(cat "$work/out-un")"; assert_clean "after --uninstall"; }
no_token() { ! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$conf" || fail "$1: a token is left in agent.conf"; }

# The test manifest: the lines of the two macOS builds name the linux/amd64 test build, the only
# one that runs here. A manifest of its own (stdin) is served next to the real builds.
sha="$(sha256sum "$b1" | cut -d' ' -f1)"; size="$(stat -c %s "$b1")"
manifest="$work/stable-macos.txt"
{ echo "version $t1"
  for a in arm64 amd64; do echo "macos $a $sha $size https://www.cloud.me/dl/agent/$t1/cloudme-test-agent-$t1-server-amd64"; done
} >"$manifest"
mkdl() { # name
  local d="$work/dl-$1"
  mkdir -p "$d/agent"; ln -s "$dist/dl/agent/$t1" "$d/agent/$t1"; ln -s "$dist/dl/agent/$t2" "$d/agent/$t2"
  cat >"$d/agent/stable-macos.txt"; echo "$d"
}
refuse_manifest() { # name text: the manifest comes on stdin
  local d; d="$(mkdl "$1")"
  start_center "$d"
  refused 1 "$2" --token tok --base-url "$C_URL" --extra-ca "$C_CA"
  stop_center
}
start_center "$(mkdl main <"$manifest")" -token tok=nMac1 -token tok2=nMac2 -token tok3=nMac3 -token toknf=nMacFile -token toknew=nMacNew -token tokroot=nMacRoot -token tokup=nMacUp -token tokun=nMacUn
main_url="$C_URL"; main_ctl="$C_CTL"; main_ca="$C_CA"; main_pid="$C_PID"
base=(--base-url "$main_url" --extra-ca "$main_ca")

# --- 1. everything install.sh refuses leaves the Mac as it was ---------------------------
refused 2 "unknown option" --bogus
refused 2 "needs a value" --token
refused 2 "needs a value" --base-url
refused 2 "needs a value" --extra-ca
refused 2 "https://" --base-url http://example.com
refused 2 "not allowed" --base-url "https://example.com/?x=1"
refused 2 "not allowed" --token "two words"
refused 2 "needs a value" --token-file
refused 2 "no such file" --token-file /nonexistent/token
printf '\ntok\n' >"$work/token"; refused 2 "no token in the first line" --token-file "$work/token"
echo tok >"$work/token"; refused 2 "use one of them" --token tok --token-file "$work/token"
for m in 0640 0604; do # every ordinary user of a Mac is in the group staff
  chmod "$m" "$work/token"; refused 2 "https://" --token-file "$work/token" --base-url http://example.com
  sh "$inst" --token-file "$work/token" --base-url https://127.0.0.1:1 >"$work/out" 2>&1 || true
  grep -q "other users of this Mac may read $work/token" "$work/out" || fail "no warning about a token file of mode $m: $(cat "$work/out")"
done
chmod 0600 "$work/token"
refused 2 "no such file" --extra-ca /nonexistent/ca.pem
{ sh "$inst" --help >"$work/out" && grep -q -- "--uninstall" "$work/out"; } || fail "--help does not print the usage"
rc=0; setpriv --reuid 65534 --regid 65534 --clear-groups sh "$inst" --token tok >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "as root" "$work/out"; } || fail "not root: exit $rc: $(cat "$work/out")"
step "usage errors exit 2, a user who is not root exits 1; nothing is installed"

echo Linux >"$F/os"; refused 1 "for macOS" --token tok "${base[@]}"; reset_mac
echo 12.7.6 >"$F/version"; refused 1 "macOS 12.7.6 is too old" --token tok "${base[@]}"; reset_mac
echo riscv64 >"$F/cpu"; refused 1 "unsupported CPU riscv64" --token tok "${base[@]}"; reset_mac
echo 120 >"$F/free-mb"; refused 1 "only 120 MB are free" --token tok "${base[@]}"; reset_mac
touch "$F/deny-ds"; rc=0; sh "$inst" --token tok "${base[@]}" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "Terminal may administer your computer" "$work/out" && grep -q eDSPermissionError "$work/out"; } || fail "an account macOS refuses: exit $rc: $(cat "$work/out")"
assert_clean "after macOS refused the account"; reset_mac
# macOS protects its users, not its groups: no group is left when the user is refused.
touch "$F/deny-user"; rc=0; sh "$inst" --token tok "${base[@]}" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q eDSPermissionError "$work/out"; } || fail "a user macOS refuses: exit $rc: $(cat "$work/out")"
assert_clean "after macOS refused the user alone"; reset_mac
step "Linux, macOS 12, an unknown CPU, a full disk and an account macOS does not let it make are refused; nothing is installed"

head -c 3000 "$inst" | sh -s -- --token tok "${base[@]}" >"$work/out" 2>&1 || true
! grep -q "downloading" "$work/out" || fail "a truncated install.sh ran: $(cat "$work/out")"
assert_clean "after a truncated install.sh"
sed '$s/main.*/main/' "$inst" >"$work/cut-main.sh"
[ "$(tail -n 1 "$work/cut-main.sh")" != "$(tail -n 1 "$inst")" ] || fail "the cut after main did not change the last line"
sh -s -- --uninstall <"$work/cut-main.sh" >"$work/out" 2>&1 || true
! grep -q '^cloudme-test:' "$work/out" || fail "install.sh cut after main ran: $(cat "$work/out")"
step "a truncated install.sh does nothing"

mkdir "$work/victim"; echo keep >"$work/victim/keep"; before="$(stat -c '%U:%G %a' "$work/victim")"
for d in "$pre" "$state" "$logs"; do
  ln -s "$work/victim" "$d"
  rc=0; sh "$inst" --token tok "${base[@]}" >"$work/out" 2>&1 || rc=$?
  { [ "$rc" = 1 ] && grep -q "symbolic link" "$work/out"; } || fail "a link at $d: exit $rc: $(cat "$work/out")"
  [ ! -e "$F/ds/Users/$acc" ] || fail "a link at $d: the install went on"
  sh "$inst" --uninstall >/dev/null || fail "--uninstall with a link at $d"
  assert_clean "a link at $d, after --uninstall"
  { [ "$(cat "$work/victim/keep")" = keep ] && [ "$(stat -c '%U:%G %a' "$work/victim")" = "$before" ]; } || fail "the link at $d was followed"
done
step "links in place of its directories are refused and, on uninstall, removed without being followed"

zeros="$(printf '%064d' 0)"
refuse_manifest nomac "no macOS version for amd64 to install at the moment.*nothing was changed" < <(printf 'version %s\nlinux amd64 %s %s https://www.cloud.me/dl/x\n' "$t1" "$sha" "$size")
refuse_manifest back "no macOS version for amd64 to install at the moment.*nothing was changed" < <(echo "version $t1")
mkdir -p "$work/dl-none/agent"; start_center "$work/dl-none"
refused 1 "cannot get .*stable-macos.txt.*nothing was changed" --token tok --base-url "$C_URL" --extra-ca "$C_CA"
stop_center
refuse_manifest sha "checksum mismatch" < <(awk -v z="$zeros" '$1 == "macos" { $3 = z } { print }' "$manifest")
refuse_manifest size "size mismatch" < <(awk '$1 == "macos" { $4 = $4 + 1 } { print }' "$manifest")
refuse_manifest foreign "unexpected download URL" < <(sed 's#https://www.cloud.me/dl/#https://evil.example/dl/#' "$manifest")
refuse_manifest dotdot "unexpected download URL" < <(sed 's#https://www.cloud.me/dl/agent/#https://www.cloud.me/dl/agent/../agent/#' "$manifest")
refuse_manifest query "unexpected download URL" < <(sed '/^macos/s#$#?x=1#' "$manifest")
refuse_manifest fields "malformed line" < <(awk '$1 == "macos" { $0 = $0 " extra" } { print }' "$manifest")
refuse_manifest glob "malformed checksum" < <(awk '$1 == "macos" { $3 = "*" } { print }' "$manifest")
refuse_manifest nosize "malformed size" < <(awk '$1 == "macos" { $4 = $4 "k" } { print }' "$manifest")
! grep -q "download failed\|downloading" "$work/out" || fail "a malformed line was used: $(cat "$work/out")"
refuse_manifest esc "size mismatch" < <(awk '$1 == "version" { $2 = $2 "\033[31m" } $1 == "macos" { $4 = $4 + 1 } { print }' "$manifest")
! grep -q "$(printf '\033')" "$work/out" || fail "a control character of the manifest reached the terminal"
step "manifests without a macOS build, with a wrong checksum, size or URL or malformed fields are refused; nothing is installed"

# Downloads that must not be trusted: a server that redirects, never stops, or brings nothing. It
# answers below a path per case; the list and the program of the good case are the real ones.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=127.0.0.1 \
  -addext subjectAltName=IP:127.0.0.1 -keyout "$work/bad.key" -out "$work/bad.pem" 2>/dev/null
python3 -I "$pk/test/bad-dl-server.py" "$work/bad.pem" "$work/bad.key" "$b1" "$work/bad.log" macos stable-macos.txt >"$work/bad.port" 2>/dev/null &
pids+=("$!"); for _ in $(seq 50); do [ -s "$work/bad.port" ] && break; sleep 0.1; done
bad="https://127.0.0.1:$(cat "$work/bad.port")"
bad_download() { # <case> <text>
  local rc=0 t=$SECONDS most
  : >"$work/bad.log"
  CMT_INSTALL_STALL_SEC=2 TMPDIR="$work" timeout 90 sh "$inst" --token tok --base-url "$bad/$1" --extra-ca "$work/bad.pem" >"$work/out" 2>&1 & local p=$!
  most=0; while kill -0 "$p" 2>/dev/null; do n=$({ du -sk "$work" 2>/dev/null || true; } | cut -f1) # a file may go while it is counted
    [ "${n:-0}" -le "$most" ] || most=$n
    if [ "$most" -ge $((before_kb + 60000)) ]; then kill "$p" || true; pkill curl || true; fail "download case $1: it does not stop writing"; fi; sleep 0.1; done
  wait "$p" || rc=$?
  [ "$rc" = 1 ] || fail "download case $1: exit $rc after $((SECONDS - t)) s (124: it hung): $(tail -n 5 "$work/out")"
  grep -q -- "$2" "$work/out" || fail "download case $1: no '$2' in: $(cat "$work/out")"
  assert_clean "after the download case $1"
}
before_kb=$({ du -sk "$work" 2>/dev/null || true; } | cut -f1)
bad_download redirlist "cannot get"; ! grep -q '^/good/' "$work/bad.log" || fail "a redirect of the list was followed"
bad_download redirprog "download failed"; ! grep -q '^/good/' "$work/bad.log" || fail "a redirect of the program was followed"
bad_download endlesslist "cannot get"
bad_download endlessprog "download failed"
bad_download hanglist "cannot get"
bad_download hangprog "download failed"
bad_download huge "malformed size"; bad_download big "malformed size"
bad_download slow "checksum mismatch" # a slow line that does not stand still is waited for, to the end
step "downloads: redirects are not followed, a server that never stops or brings nothing is given up, a slow one is waited for, sizes beyond reason are refused"

# --- 2. a good install --------------------------------------------------------------------
# 499 is a user's and 498 a group's here: the account gets 497. A shell under Rosetta says
# x86_64 on Apple silicon: the chip decides.
echo 'other:x:499:20::/var/empty:/usr/bin/false' >>/etc/passwd; echo 'othergrp:x:498:' >>/etc/group
echo 1 >"$F/arm64"; : >"$F/log"
printf ' toknf \r\nsecond line\n' >"$work/token"; chmod 0600 "$work/token"
(while :; do for f in /proc/[0-9]*/cmdline; do { tr '\0' ' ' <"$f"; echo; } 2>/dev/null || true; done; done) >"$work/ps" &
ps_pid=$!; pids+=("$ps_pid")
install_ok "$work/out1" --token-file "$work/token" "${base[@]}"
kill "$ps_pid"; wait "$ps_pid" 2>/dev/null || true
grep -q "downloading $t1 for arm64" "$work/out1" || fail "a Mac with Apple silicon got: $(grep downloading "$work/out1")"
grep -q "connected as node nMacFile" "$work/out1" || fail "no install with --token-file"
! grep -q "may read" "$work/out1" || fail "a warning about a token file that only root can read"
grep -v 'cmt-fakecenter' "$work/ps" >"$work/ps.ours"; rm -f "$work/ps"
grep -q -- "--token-file $work/token" "$work/ps.ours" || fail "the list of what ran lacks the installer"
! grep -q toknf "$work/ps.ours" || fail "the token of --token-file is an argument of a command: $(grep -m 3 toknf "$work/ps.ours")"
no_token "after connecting"
same "$agent" "$b1" || fail "the installed program is not the build of the manifest"
{ [ "$(mode "$agent")" = "root:root 755" ] && [ ! -e "$agent.new" ]; } || fail "program: $(mode "$agent"), $(ls "$pre/bin")"
same "$plist" "$pk/macos/$label.plist" || fail "the plist is not macos/$label.plist: $(diff "$pk/macos/$label.plist" "$plist" | head)"
[ "$(mode "$plist")" = "root:root 644" ] || fail "plist owner/mode $(mode "$plist")"
[ "$(id -u "$acc"):$(id -g "$acc")" = 497:497 ] || fail "the account's ids: $(id "$acc")"
for kv in "UserShell /usr/bin/false" "NFSHomeDirectory /var/empty" "IsHidden 1" "Password *"; do
  [ "$(cat "$F/ds/Users/$acc/${kv%% *}")" = "${kv#* }" ] || fail "the account's ${kv%% *}: $(cat "$F/ds/Users/$acc/${kv%% *}")"
done
for pm in "$pre=root:root 755" "$pre/bin=root:root 755" "$pre/etc=root:$acc 750" "$pre/run=$acc:$acc 755" "$state=$acc:$acc 700" "$logs=$acc:$acc 755" \
          "$conf=root:$acc 640" "$ca=root:$acc 640" "$state/identity.json=$acc:$acc 600"; do
  [ "$(mode "${pm%%=*}")" = "${pm#*=}" ] || fail "${pm%%=*}: $(mode "${pm%%=*}"), want ${pm#*=}"
done
have="$(cd "$pre" && find . -mindepth 1 -maxdepth 1 | LC_ALL=C sort | tr '\n' ' ')"
[ "$have" = "./bin ./etc ./run " ] || fail "$pre holds $have"
grep -qx "CMT_CENTER=$main_url" "$conf" || fail "CMT_CENTER missing"
grep -qx "CMT_FALLBACK_URL=wss://${main_url#https://}/v1/ws" "$conf" || fail "CMT_FALLBACK_URL missing"
grep -qx "CMT_EXTRA_CA=$ca" "$conf" || fail "CMT_EXTRA_CA missing"
grep -v '^CMT_\(CENTER\|FALLBACK_URL\|EXTRA_CA\)=' "$conf" >"$work/conf.rest"
same "$work/conf.rest" "$pk/macos/agent.conf" || fail "agent.conf is not the default plus the three settings: $(diff "$pk/macos/agent.conf" "$work/conf.rest" | head)"
same "$ca" "$main_ca" || fail "extra-ca.pem is not the CA given"
[ -s "$logs/agent.log" ] || fail "no log in $logs"
pid="$(pgrep -u "$acc" -f 'cloudme-test-agent run ')"
[ "$(awk '/^Uid:/ {print $2 $3}' "/proc/$pid/status")" = 497497 ] || fail "the agent does not run as $acc"
[ -z "$(pgrep -u 0 -f '^[^ ]*cloudme-test-agent' || true)" ] || fail "something of the agent runs as root"
ctl "/wait?node=nMacFile&version=$t1&platform=macos&timeout=30" >/dev/null || fail "no session with platform macos"
for how in "touch $pre/etc/new" "rm -f $conf" "sh -c 'echo x >>$conf'" "mv $pre/run $pre/run2" "rm -f $agent" "chmod 0666 $conf"; do
  if sudo -n -u "$acc" -- sh -c "$how" 2>/dev/null; then fail "the agent could change what is root's: $how"; fi
done
! grep -Eq "^(pmset|fdesetup) " "$F/log" || fail "the installer changed a setting of the Mac: $(cat "$F/log")"
! grep -q "goes to sleep" "$work/out1" || fail "a note about sleep on a Mac that does not sleep"
grep -v '^\(dscl\|launchctl bootstrap\)' "$F/log" | grep . && fail "launchd was asked for more than the start"
step "install: the program, account (a free id, hidden, no login), directories, plist and settings; connected as nMacFile and not as root; token gone and never an argument"

# --- 3. a second run repairs and keeps the identity ------------------------------------------
echo 'CMT_MAX_CONCURRENCY=3' >>"$conf"; id_before="$(cksum <"$state/identity.json")"
rm -f "$plist" "$agent"; chmod 0777 "$pre/etc"; echo broken >"$agent"
# shellcheck disable=SC2002  # a pipe, not a file, as in curl | sh
cat "$inst" | sh -s -- "${base[@]}" >"$work/out2" 2>&1 || fail "the second run: exit $?: $(cat "$work/out2")"
grep -q "connected as node nMacFile" "$work/out2" || fail "the second run did not report the node: $(cat "$work/out2")"
{ grep -qx 'CMT_MAX_CONCURRENCY=3' "$conf" && [ "$(grep -c '^CMT_CENTER=' "$conf")" = 1 ]; } || fail "the settings after the second run: $(grep -v '^#' "$conf")"
[ "$(cksum <"$state/identity.json")" = "$id_before" ] || fail "identity.json changed"
{ same "$agent" "$b1" && same "$plist" "$pk/macos/$label.plist" && [ "$(mode "$pre/etc")" = "root:$acc 750" ]; } || fail "the second run did not repair the installation"
[ "$(id -u "$acc")" = 497 ] || fail "the account got another id"
# What a run that was killed left behind can hold a token.
mkdir -m 0700 "$pre/.install.killed"; echo CMT_TOKEN=left >"$pre/.install.killed/install.conf"
install_ok "$work/out2b" "${base[@]}"; [ ! -e "$pre/.install.killed" ] || fail "the staging directory of a killed run is left"
step "second run: a missing plist, a broken program, loose modes and the leftovers of a killed run repaired; same node, the owner's settings kept"

# --- 3b. files that are not the account's --------------------------------------------------
# Somebody who can write in the agent's directories can give a file of root's a second name there
# (macOS lets every user do that). Root must not hand such a file over, whatever it repairs.
rootfile="$work/root-only"; echo secret >"$rootfile"; chmod 0600 "$rootfile"
plant() { # what an account that could write there may have left
  ln "$rootfile" "$state/linked"; ln "$rootfile" "$logs/linked"; mkdir -p "$state/bin"; ln "$rootfile" "$state/bin/linked"
  printf '#!/bin/sh\ntouch %s/planted-ran\nsleep 60\n' "$work" >"$state/bin/cloudme-test-agent-v99.0.0"; chmod 0755 "$state/bin/cloudme-test-agent-v99.0.0"
  printf '{"format":1,"current":{"version":"v99.0.0","path":"%s/bin/cloudme-test-agent-v99.0.0"}}\n' "$state" >"$state/bin/state.json"
  chown -R "$1" "$state/bin"; chown root:root "$rootfile"; chown "$1" "$state" "$state/bin"
}
settled() { # <context>: everything is the account's, nothing planted is left or ran, root's file is root's
  [ "$(mode "$rootfile")" = "root:root 600" ] || fail "$1: a file of root's was given away: $(mode "$rootfile")"
  [ ! -e "$work/planted-ran" ] || fail "$1: a planted program ran"
  for f in "$state/linked" "$logs/linked" "$state/bin/linked" "$state/bin/cloudme-test-agent-v99.0.0"; do [ ! -e "$f" ] || fail "$1: what was planted is still there: $f"; done
  [ -z "$(find "$state" "$logs" "$pre/run" ! -user "$acc")" ] || fail "$1: not the account's: $(find "$state" "$logs" "$pre/run" ! -user "$acc" -ls)"
  [ "$(mode "$state")" = "$acc:$acc 700" ] || fail "$1: $(mode "$state")"
  grep -q "msg=connected" "$logs/agent.log" || fail "$1: the agent writes no log"
  [ "$(mode "$ca")" = "root:$acc 640" ] || fail "$1: extra-ca.pem is $(mode "$ca")"
  [ "$(find "$pre" -maxdepth 1 -name '.install.*' | wc -l)" = 0 ] || fail "$1: a staging directory is left"
}
lose_account() { launchctl bootout "system/$label" >/dev/null 2>&1 || true; sleep 2; dscl . -delete "/Users/$acc"; dscl . -delete "/Groups/$acc"; }
id_before="$(cksum <"$state/identity.json")"; old=$(id -u "$acc")
# (a) Deleted by hand, the number is nobody's: the node stays the same. extra-ca.pem is not given again.
lose_account; plant "$old:$old"; echo "taken:x:$old:" >>/etc/group
echo '{"test":"chain"}' >"$state/release-chain.json"; chown "$old:$old" "$state/release-chain.json"; chain="$(cksum <"$state/release-chain.json")"
# The run ends in the moment in which the old directory is not in its place any more and no new one
# is: by Ctrl-C it puts the directory back itself, killed outright the next run does.
cut_off() { # <signal> <exit status> <args...>
  local sig="$1" want="$2" rc=0; shift 2
  echo "kill -$sig \$PPID" >"$F/moved-old"
  CURL_CA_BUNDLE="$main_ca" sh "$inst" --base-url "$main_url" "$@" >"$work/out" 2>&1 || rc=$?
  { [ "$rc" = "$want" ] && [ -f "$F/moved-old.ran" ]; } || fail "a run cut off by $sig: exit $rc, want $want: $(cat "$work/out")"
  rm -f "$F/moved-old.ran"
}
cut_off INT 130
{ [ -d "$state" ] && [ "$(mode "$state")" = "root:root 700" ] && [ "$(cksum <"$state/identity.json")" = "$id_before" ]; } || fail "Ctrl-C during the repair: the node's identity is lost"
[ "$(find "$pre" -maxdepth 1 -name '.install.*' | wc -l)" = 0 ] || fail "Ctrl-C during the repair: a staging directory is left"
grep -q "was interrupted; the node's identity is kept. Run this installer again" "$work/out" || fail "Ctrl-C during the repair: $(cat "$work/out")"
# A command that fails without a word: the installer says that it ended early, and how.
echo "exit 3" >"$F/moved-old"; rc=0; CURL_CA_BUNDLE="$main_ca" sh "$inst" --base-url "$main_url" >"$work/out" 2>&1 || rc=$?; rm -f "$F/moved-old.ran"
{ [ "$rc" = 3 ] && grep -q "ended early (exit status 3)" "$work/out"; } || fail "a silent failure: exit $rc: $(cat "$work/out")"
[ "$(cksum <"$state/identity.json")" = "$id_before" ] || fail "a silent failure: the node's identity is lost"
cut_off KILL 137
{ [ ! -e "$state" ] && [ -f "$(echo "$pre"/.install.*/old-state/identity.json)" ]; } || fail "the test did not cut the repair off: $(ls -la "$pre")"
# Then with no agent running, which could write its files anew: what the installer itself keeps.
touch "$F/nostart"; CMT_INSTALL_WAIT_SEC=1 CURL_CA_BUNDLE="$main_ca" sh "$inst" --base-url "$main_url" >"$work/out3" 2>&1 || fail "a lost account: exit $?: $(cat "$work/out3")"
rm -f "$F/nostart"
[ "$(mode "$rootfile")" = "root:root 600" ] || fail "a lost account: a file of root's was given away: $(mode "$rootfile")"
{ [ "$(cksum <"$state/release-chain.json")" = "$chain" ] && [ "$(mode "$state/release-chain.json")" = "$acc:$acc 600" ]; } || fail "a lost account: what the node knew about release keys is lost"
have="$(cd "$state" && find . -mindepth 1 | LC_ALL=C sort | tr '\n' ' ')"
[ "$have" = "./identity.json ./release-chain.json ./traffic.json " ] || fail "a lost account: kept $have"
CURL_CA_BUNDLE="$main_ca" sh "$inst" --base-url "$main_url" >>"$work/out3" 2>&1 || fail "a lost account, second run: exit $?: $(cat "$work/out3")"
sed -i '/^taken:/d' /etc/group
{ grep -q "connected as node nMacFile" "$work/out3" && grep -q "did not belong to the agent's account; repaired" "$work/out3"; } || fail "a lost account: $(cat "$work/out3")"
[ "$(id -u "$acc")" != "$old" ] || fail "the test did not give the account another number"
[ "$(cksum <"$state/identity.json")" = "$id_before" ] || fail "a lost account: another identity"
settled "a lost account"
# (b) The number belongs to another account now, which could read the key: never the old key again.
old=$(id -u "$acc"); lose_account; echo "third:x:$old:20::/var/empty:/usr/bin/false" >>/etc/passwd; plant "$old:20"
sum="$(find "$state" "$logs" "$pre" -ls | cksum)"; rc=0; sh "$inst" "${base[@]}" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "could read this node's key" "$work/out" && grep -q "nothing was changed" "$work/out" && ! getent passwd "$acc" >/dev/null; } || fail "a key another account could read: exit $rc: $(cat "$work/out")"
[ "$(find "$state" "$logs" "$pre" -ls | cksum)" = "$sum" ] || fail "the refused repair changed something"
# That holds also when the run with the new token is killed, and the next one finds the old key.
cut_off KILL 137 --token toknew
[ -f "$(echo "$pre"/.install.*/exposed-state/identity.json)" ] || fail "the test did not cut the run off: $(ls -la "$pre")"
install_ok "$work/out3b" --token toknew "${base[@]}"
grep -q "connected as node nMacNew" "$work/out3b" || fail "a new token after a readable key: $(cat "$work/out3b")"
[ "$(cksum <"$state/identity.json")" != "$id_before" ] || fail "the readable key is still used"
settled "a number of another account"
# (c) The agent was started by hand as root before the service had a key.
launchctl bootout "system/$label" >/dev/null 2>&1; sleep 2; id_before="$(cksum <"$state/identity.json")"
chown root:root "$state"/*.json "$logs"/*.log; ln "$rootfile" "$state/linked"
install_ok "$work/out3c" "${base[@]}"
grep -q "connected as node nMacNew" "$work/out3c" || fail "files of root's in the state directory: $(cat "$work/out3c")"
[ "$(cksum <"$state/identity.json")" = "$id_before" ] || fail "files of root's: another identity"
settled "files of root's"
# (d) An identity that is a second name of another file is not taken over.
launchctl bootout "system/$label" >/dev/null 2>&1; sleep 2; rm -f "$state/identity.json"; ln "$rootfile" "$state/identity.json"
install_ok "$work/out3d" --token tokroot "${base[@]}"
grep -q "connected as node nMacRoot" "$work/out3d" || fail "a linked identity: $(cat "$work/out3d")"
settled "a linked identity"
uninstall_ok
# (e) A group that an interrupted run left: the account takes the same number.
dscl . -create "/Groups/$acc"; dscl . -create "/Groups/$acc" PrimaryGroupID 471
touch "$F/nostart"; CMT_INSTALL_WAIT_SEC=1 sh "$inst" --token never "${base[@]}" >"$work/out" 2>&1 || fail "a group left behind: exit $?: $(cat "$work/out")"
[ "$(id -u "$acc"):$(id -g "$acc")" = 471:471 ] || fail "a group left behind: $(id "$acc")"
reset_mac; uninstall_ok
step "files that are not the account's: never given away by root, never run, no old key that another account could read; the same node after a lost account, also when the repair was cut off, and after a start as root; one number for account and group"
install_ok "$work/out3e" --token tokup "${base[@]}"

# --- 4. an upgrade the agent makes itself --------------------------------------------------
# The download guard of the test builds lets the addresses of this file through (this center is
# on loopback, which the guard refuses otherwise).
echo 127.0.0.1 >"$pre/etc/test-allow-downloads"
offer() { # <version>
  ctl /offer "{\"node_id\":\"nMacUp\",\"file\":\"agent/$1/cloudme-test-agent-$1-server-amd64\",\"platform\":\"macos\",\"arch\":\"amd64\"}" >/dev/null || fail "the upgrade offer of $1"
}
offer "$t2"
ctl "/wait?node=nMacUp&version=$t2&platform=macos&timeout=60" >/dev/null || fail "no session of $t2"
pgrep -u "$acc" -f "^$state/bin/cloudme-test-agent-$t2 run " >/dev/null || pgrep -u "$acc" -af cloudme >&2 || fail "$t2 does not run from $state/bin"
install_ok "$work/out4" "${base[@]}"
grep -q "connected as node nMacUp" "$work/out4" || fail "the run after an upgrade: $(cat "$work/out4")"
ctl "/wait?node=nMacUp&version=$t2&platform=macos&timeout=30" >/dev/null || fail "the second run took the upgrade back"
step "the agent upgrades itself to $t2 (run from $state/bin); running the installer again keeps the newer one"

# --- 5. what the agent, or somebody with root, puts in the way ------------------------------
victim="$work/victim-conf"; printf 'secret-conf\n' >"$victim"; chmod 0600 "$victim"
rm -f "$conf" "$ca"; ln -s "$victim" "$conf"; mkdir "$ca"; echo x >"$ca/inner"
install_ok "$work/out5" "${base[@]}"
grep -q "connected as node nMacUp" "$work/out5" || fail "the run with a link and a directory in $pre/etc"
{ [ "$(cat "$victim")" = secret-conf ] && [ "$(mode "$victim")" = "root:root 600" ]; } || fail "the link in place of agent.conf was followed"
for f in "$conf" "$ca"; do { [ -f "$f" ] && [ ! -L "$f" ] && [ "$(mode "$f")" = "root:$acc 640" ]; } || fail "$f: $(ls -ld "$f")"; done
! grep -q secret "$conf" || fail "the linked file's contents are in agent.conf"
# A status file of an earlier run says "connected", or the agent puts something there that leads
# elsewhere: it is read with the agent's rights, so a file only root can read stays unread.
status="$pre/run/status.json"
planted='{"version":"v9","node_id":"nPlanted","platform":"macos","phase":"connected","connected":true,"updated_unix_ms":1}'
echo "$planted" >"$work/victim-status"; chmod 0600 "$work/victim-status"
sh -c "launchctl bootout system/$label"; sleep 2
sudo -n -u "$acc" -- sh -c "echo '$planted' >$status"
touch "$F/nostart"
CMT_INSTALL_WAIT_SEC=2 sh "$inst" "${base[@]}" >"$work/out" 2>&1 || fail "no agent: exit $?: $(cat "$work/out")"
if grep -q "connected as node" "$work/out" || ! grep -q "not connected yet" "$work/out"; then fail "a stale status was believed: $(cat "$work/out")"; fi
grep -q "the service is not running" "$work/out" || fail "no word that the service is not running: $(cat "$work/out")"
for how in "mkfifo $status" "ln -s $work/victim-status $status" "ln $work/victim-status $status" "ln -s /dev/zero $status"; do
  printf 'rm -f %s; %s\n' "$status" "$how" >"$F/onstart"
  rc=0; CMT_INSTALL_WAIT_SEC=2 timeout 120 sh "$inst" "${base[@]}" >"$work/out" 2>&1 || rc=$?
  [ "$rc" = 0 ] || fail "status planted with '$how': exit $rc (124: it hung): $(cat "$work/out")"
  ! grep -q "connected as node" "$work/out" || fail "status planted with '$how' was believed: $(cat "$work/out")"
done
reset_mac
step "a link and a directory in place of the settings are replaced; a stale status, a FIFO, links and a hard link in its place are never believed and never hang"

# --- 6. the service was turned off, or macOS does not start it --------------------------------
launchctl bootout "system/$label" >/dev/null 2>&1 || true; sleep 2; launchctl disable "system/$label"
install_ok "$work/out6" "${base[@]}"
grep -q "connected as node nMacUp" "$work/out6" || fail "a service turned off with launchctl was not turned on again"
touch "$F/refuse-bootstrap"; rc=0; sh "$inst" "${base[@]}" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "macOS does not start the service" "$work/out" && grep -q "Login Items" "$work/out"; } || fail "a service macOS refuses: exit $rc: $(cat "$work/out")"
reset_mac
# Turned off in the settings of macOS: launchd starts it now, but not after a restart.
touch "$F/switched-off"
install_ok "$work/out6b" "${base[@]}"
{ grep -q "connected as node nMacUp" "$work/out6b" && grep -q "is turned off under System Settings > General > Login Items" "$work/out6b"; } || fail "no word about the switch in the settings"
reset_mac
install_ok "$work/out6c" "${base[@]}"
! grep -q "turned off" "$work/out6c" || fail "the switch of another program was taken for ours"
uninstall_ok
step "a service turned off with launchctl is turned on again; one that macOS refuses, and one that is turned off in the settings, are reported with the setting to look at"

# --- 7. the token: used up, never used, missing -------------------------------------------------
sh "$inst" --token tok "${base[@]}" >/dev/null 2>&1 || fail "install with tok"
uninstall_ok
rc=0; sh "$inst" --token tok "${base[@]}" >"$work/out7" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "rejected" "$work/out7"; } || fail "a reused token: exit $rc: $(cat "$work/out7")"
no_token "a rejected token"
{ ! agent_running && [ ! -e "$plist" ]; } || fail "the service is still there after the rejection"
install_ok "$work/out7b" --token tok2 "${base[@]}"
grep -q "connected as node nMac2" "$work/out7b" || fail "a new token after a rejected one: $(cat "$work/out7b")"
uninstall_ok
touch "$F/nostart"
CMT_INSTALL_WAIT_SEC=2 sh "$inst" --token tok3 "${base[@]}" >"$work/out8" 2>&1 || fail "installed but not connected: exit $?: $(cat "$work/out8")"
{ grep -qF "the install token is still stored in $conf" "$work/out8" && grep -qF "delete the CMT_TOKEN line" "$work/out8" && grep -qx 'CMT_TOKEN=tok3' "$conf"; } \
  || fail "an unused token: $(cat "$work/out8")"
reset_mac
install_ok "$work/out9" "${base[@]}"
grep -q "connected as node nMac3" "$work/out9" || fail "the kept token was not used: $(cat "$work/out9")"
no_token "after the second run"
uninstall_ok
rc=0; sh "$inst" "${base[@]}" >"$work/out10" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q -- "--token" "$work/out10"; } || fail "no token: exit $rc: $(cat "$work/out10")"
uninstall_ok
step "a rejected token is reported and dropped, and nothing starts at the next boot; an unused one stays until the agent connects; none at all is reported"

# --- 8. what it says about sleep and FileVault ------------------------------------------------------
: >"$F/log"
note() { CMT_INSTALL_WAIT_SEC=1 sh "$inst" --token never "${base[@]}" >"$work/out" 2>&1 || fail "install for the notes: exit $?: $(cat "$work/out")"; }
touch "$F/nostart"
note; ! grep -q "note:" "$work/out" || fail "a note on a Mac that never sleeps: $(cat "$work/out")"
printf 'AC Power:\n standby              1\n sleep                10\n disksleep            10\n' >"$F/pmset"
note; { grep -q "goes to sleep after 10 min" "$work/out" && grep -q '"Prevent automatic sleeping when the display is off"' "$work/out"; } || fail "a desktop Mac that sleeps: $(cat "$work/out")"
printf 'Battery Power:\n sleep                1\nAC Power:\n sleep                0\n' >"$F/pmset"
note; ! grep -q "goes to sleep" "$work/out" || fail "a note about the battery's setting: $(cat "$work/out")"
printf 'Battery Power:\n sleep                0\nAC Power:\n sleep                1\n' >"$F/pmset"
echo "FileVault is On." >"$F/filevault"
note; { grep -q "goes to sleep after 1 min" "$work/out" && grep -q 'on power adapter when the display is off' "$work/out" && grep -q "FileVault is on" "$work/out"; } || fail "a MacBook that sleeps: $(cat "$work/out")"
! grep -Eq "^(pmset|fdesetup) " "$F/log" || fail "the installer changed a setting of the Mac: $(cat "$F/log")"
reset_mac
step "sleep on mains power is named with its setting (desktop and MacBook), FileVault too, and neither is changed"

uninstall_ok
# --- 8b. the real line --------------------------------------------------------------------------------------
# A program that knows the setting is told by the text of its key: the test build with that text at
# its end. A second stand-in, a script, says what a node says that may not use the VPN's way.
line_sha() { sha256sum "$1" | cut -d' ' -f1; }
dl="$work/dl-line"; mkdir -p "$dl/agent/line"
# "old" does not know the key, "known" holds its text, and neither acts on it: this is Linux.
LC_ALL=C sed 's/CMT_REAL_LINE/CMT_NONE_LINE/g' "$b1" >"$dl/agent/line/old"
cp "$dl/agent/line/old" "$dl/agent/line/known"; printf 'CMT_REAL_LINE' >>"$dl/agent/line/known"; chmod 0755 "$dl/agent/line"/*
cat >"$dl/agent/line/offline" <<'EOF'
#!/bin/sh
# CMT_REAL_LINE
case "$1" in
--version) echo v0.1.0 ;;
run) exec sleep 1000 ;;
status) echo >>/Library/cloudme-test/run/looks; cat /Library/cloudme-test/run/status.json; exit 3 ;;
esac
EOF
line_list() { # <file>: the list names it
  { echo "version $t1"; for a in arm64 amd64; do echo "macos $a $(line_sha "$dl/agent/line/$1") $(stat -c %s "$dl/agent/line/$1") https://www.cloud.me/dl/agent/line/$1"; done; } >"$dl/agent/stable-macos.txt"
}
line_list known; start_center "$dl" -token tokl=nMacLine -token tokl2=nMacLine2
line=(--base-url "$C_URL" --extra-ca "$C_CA")
set_line() { sed -n 's/^CMT_REAL_LINE=//p' "$conf"; }
said() { grep -qF -- "$2" "$1" || fail "no '$2' in: $(cat "$1")"; }
on_before="cloudme-test: real line: on, as before; turn it off with --no-real-line"
refused 2 "use one of them" --real-line --no-real-line
refused 2 "use one of them" --token tokl --no-real-line --real-line
line_list old; stop_center; start_center "$dl"
refused 1 "does not know it; nothing was changed" --token tok --real-line --base-url "$C_URL" --extra-ca "$C_CA"
stop_center; line_list known; start_center "$dl" -token tokl=nMacLine -token tokl2=nMacLine2; line=(--base-url "$C_URL" --extra-ca "$C_CA")
for m in "Enrolled via DEP: No|MDM enrollment: Yes (User Approved)" "Enrolled via DEP: Yes|MDM enrollment: No" "MDM enrollment: No" "" "Error: something else"; do
  tr '|' '\n' <<<"$m" >"$F/mdm"; refused 1 "managed by an organisation" --real-line --token tokl "${line[@]}"
done
reset_mac
install_ok "$work/outl1" --token tokl --real-line "${line[@]}"
{ grep -q "connected as node nMacLine" "$work/outl1" && [ "$(set_line)" = 1 ]; } || fail "--real-line: $(set_line)"
said "$work/outl1" "real line: on; turn it off with --no-real-line"
! grep -q "VPN was set up" "$work/outl1" || fail "a word about a profile that is not there"
echo 'CMT_MAX_CONCURRENCY=3' >>"$conf"; id_before="$(cksum <"$state/identity.json")"
install_ok "$work/outl2" "${line[@]}"; [ "$(set_line)" = 1 ] || fail "a run without the option changed it: $(set_line)"
grep -qxF "$on_before" "$work/outl2" || fail "a run without the option does not say that it is on: $(cat "$work/outl2")"
# An older program would measure through the VPN: refused, whatever is asked, and nothing is changed.
line_list old; stop_center; start_center "$dl" -token tokl3=nMacLine3; old=(--base-url "$C_URL" --extra-ca "$C_CA")
sum="$(cksum "$conf" "$agent" "$plist" "$ca")"
for o in "" --real-line; do
  # shellcheck disable=SC2086 # nothing or one word
  rc=0; sh "$inst" $o "${old[@]}" >"$work/out" 2>&1 || rc=$?
  { [ "$rc" = 1 ] && grep -qi "nothing was changed" "$work/out" && [ "$(cksum "$conf" "$agent" "$plist" "$ca")" = "$sum" ]; } || fail "an older program with '$o': exit $rc: $(cat "$work/out")"
done
stop_center; line_list known; start_center "$dl" -token tokl4=nMacLine4 -token tokl5=nMacLine5
uninstall_ok; line=(--base-url "$C_URL" --extra-ca "$C_CA")
printf 'type = com.apple.vpn.managed\n' >"$F/profiles"
install_ok "$work/outl3" --real-line --token tokl4 "${line[@]}"
said "$work/outl3" "A VPN was set up by a profile. If it belongs to your employer or school, do not use --real-line: run this again with --no-real-line."
echo 'CMT_MAX_CONCURRENCY=3' >>"$conf"; id_before="$(cksum <"$state/identity.json")"
install_ok "$work/outl4" "${line[@]}"; ! grep -q "set up by a profile" "$work/outl4" || fail "the word about a profile comes again without the option"
# The Mac was given to an organisation later: nothing is changed by itself, but said, and off works.
printf 'Enrolled via DEP: No\nMDM enrollment: Yes\n' >"$F/mdm"
install_ok "$work/outl5" "${line[@]}"; [ "$(set_line)" = 1 ] || fail "a Mac managed later: $(set_line)"
said "$work/outl5" "is managed by an organisation now"
install_ok "$work/outl6" --no-real-line "${line[@]}"
! grep -q '^CMT_REAL_LINE' "$conf" || fail "--no-real-line: $(set_line)"
said "$work/outl6" "real line: off; the node uses the Mac's network as it is, a VPN included"
{ grep -qx 'CMT_MAX_CONCURRENCY=3' "$conf" && [ "$(cksum <"$state/identity.json")" = "$id_before" ] && grep -q "connected as node nMacLine4" "$work/outl6"; } || fail "--no-real-line lost a setting or the node"
reset_mac
install_ok "$work/outl7" --no-real-line "${line[@]}"; said "$work/outl7" "real line: off, as before"
install_ok "$work/outl8" "${line[@]}"; ! grep -q "real line" "$work/outl8" || fail "a word about the real line that nobody asked for"
# The name of an interface that the owner wrote is left alone; 0 counts as off.
echo 'CMT_REAL_LINE = en1' >>"$conf"
install_ok "$work/outl9" --real-line "${line[@]}"
{ grep -qx 'CMT_REAL_LINE = en1' "$conf" && [ "$(grep -c 'CMT_REAL_LINE[[:space:]]*=' <(grep -v '^#' "$conf"))" = 1 ]; } || fail "the name of an interface: $(grep REAL "$conf")"
said "$work/outl9" "real line (en1): on, as before"
sed -i 's/^CMT_REAL_LINE.*/CMT_REAL_LINE=0/' "$conf"; install_ok "$work/outl10" --real-line "${line[@]}"
{ [ "$(set_line)" = 1 ] && [ "$(grep -c '^CMT_REAL_LINE' "$conf")" = 1 ]; } || fail "0 was not taken for off: $(grep REAL "$conf")"
uninstall_ok
# Settings the agent can not use: said at once, with its own words, not after a minute of waiting.
line_list offline; stop_center; start_center "$dl"
printf 'cat >%s/run/status.json <<E\n{\n  "phase": "config_error",\n  "connected": false,\n  "last_error": "settings: CMT_CHANNEL=\\"x\\": must be stable or beta",\n  "z": 1\n}\nE\n' "$pre" >"$F/onstart"
rc=0; t0=$SECONDS; CMT_INSTALL_WAIT_SEC=40 sh "$inst" --token never --base-url "$C_URL" --extra-ca "$C_CA" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && [ $((SECONDS - t0)) -lt 20 ]; } || fail "settings that can not be used: exit $rc after $((SECONDS - t0)) s: $(cat "$work/out")"
said "$work/out" 'cannot use its settings: settings: CMT_CHANNEL="x": must be stable or beta. Correct'
reset_mac; uninstall_ok
# A node that finds no way past the VPN is installed and says why it is offline.
line_list offline; stop_center; start_center "$dl"
printf 'cat >%s/run/status.json <<E\n{\n  "phase": "no_real_line",\n  "connected": false,\n  "real_line": "unavailable: en0 has no way past the VPN \\033[31mthat is on",\n  "real_line_note": "No other exit found (the VPN may be in the router)"\n}\nE\n' "$pre" >"$F/onstart"
rc=0; CMT_INSTALL_WAIT_SEC=2 sh "$inst" --token never --real-line --base-url "$C_URL" --extra-ca "$C_CA" >"$work/out" 2>&1 || rc=$?
[ "$rc" = 0 ] || fail "a node without a real line: exit $rc: $(cat "$work/out")"
said "$work/out" "stays offline for now, because it may only use the real line: unavailable: en0 has no way past the VPN"
said "$work/out" "real line: No other exit found (the VPN may be in the router)"; said "$work/out" "run this again with --no-real-line"; said "$work/out" "real line: on;"
{ ! grep -q "has not connected yet" "$work/out" && ! grep -q "$(printf '\033')" "$work/out"; } || fail "a node without a real line: $(cat "$work/out")"
said "$work/out" "the install token is good for 24 hours after it was made"
reset_mac; uninstall_ok
# A new node that does not connect and gives no reason: with the real line a VPN may be it, which is
# said, and a node needs up to a minute to see that, so the wait is longer. Without it neither.
printf 'cat >%s/run/status.json <<E\n{\n  "phase": "registering",\n  "connected": false\n}\nE\n' "$pre" >"$F/onstart"; touch "$F/no-wait"
for o in --real-line ""; do
  # shellcheck disable=SC2086 # nothing or one word
  sh "$inst" --token never $o --base-url "$C_URL" --extra-ca "$C_CA" >"$work/out" 2>&1 || fail "not connected with '$o': exit $?: $(cat "$work/out")"
  said "$work/out" "has not connected yet"; looks="$(wc -l <"$pre/run/looks")"
  if [ -n "$o" ]; then
    [ "$looks" = 90 ] || fail "with the real line it looked $looks times, not 90"
    said "$work/out" "If a VPN app is on, it may let nothing past it: turn it off for the installation, or run this again with --no-real-line"
    said "$work/out" "the install token is good for 24 hours after it was made"
  else
    [ "$looks" = 60 ] || fail "without the real line it looked $looks times, not 60"
    ! grep -q "VPN\|24 hours" "$work/out" || fail "a word about a VPN without the real line: $(cat "$work/out")"
  fi
  uninstall_ok
done
stop_center; reset_mac
step "the real line: on, kept by a second run, off; refused on a managed Mac, with a program that does not know it, before anything is changed; a name of the owner's is left alone; a node that finds no way past the VPN says so, one that gives no reason is waited for longer and the VPN named"
sh "$inst" --token tokun "${base[@]}" >/dev/null 2>&1 || fail "install before the uninstall"

# --- 9. uninstall ---------------------------------------------------------------------------------------
last=$(id -u "$acc")
# macOS keeps a directory for the temporary files of every account; only the one of ours goes.
tmpd=/private/var/folders
install -d -o "$acc" -g "$acc" -m 0700 "$tmpd/ab/ours" "$tmpd/ab/ours/T"; install -d -o 499 -g 20 "$tmpd/ab/theirs" "$tmpd/ab/theirs/ours2"; chown "$acc" "$tmpd/ab/theirs/ours2"
mkdir -m 0700 "$pre/.install.killed"; echo CMT_TOKEN=left >"$pre/.install.killed/install.conf"
touch "$F/deny-del"; rc=0; sh "$inst" --uninstall >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "Still there" "$work/out" && grep -q "the account $acc" "$work/out" && grep -q "Allow full disk access for remote users" "$work/out" \
  && ! grep -q "^cloudme-test: removed" "$work/out"; } || fail "an account macOS does not let it delete: exit $rc: $(cat "$work/out")"
{ [ ! -e "$pre" ] && [ ! -e "$state" ] && [ ! -e "$logs" ] && [ ! -e "$plist" ] && ! agent_running; } || fail "more than the account is left"
{ getent passwd "$acc" && getent group "$acc"; } >/dev/null || fail "the account that stays lost its group"
{ [ ! -e "$tmpd/ab/ours" ] && [ -d "$tmpd/ab/theirs/ours2" ]; } || fail "the directories for temporary files: $(find "$tmpd")"
# With System Integrity Protection the empty folder stays, whatever root does: what is in it goes, and
# that is no failure but said.
install -d -o "$acc" -g "$acc" -m 0700 "$tmpd/cd/ours" "$tmpd/cd/ours/T"; echo x >"$tmpd/cd/ours/T/file"; touch "$F/sip"; rm -f "$F/deny-del"
sh "$inst" --uninstall >"$work/out" 2>&1 || fail "--uninstall with a protected folder: exit $?: $(cat "$work/out")"
{ [ -d "$tmpd/cd/ours/T" ] && [ ! -e "$tmpd/cd/ours/T/file" ] && grep -q "lets nobody delete it" "$work/out" && grep -q "^  $tmpd/cd/ours$" "$work/out" \
  && grep -q "^cloudme-test: removed" "$work/out" && ! grep -q "not permitted" "$work/out"; } || fail "a protected folder: $(cat "$work/out")"
rm -f "$F/sip"; rm -rf "$tmpd"
reset_mac; uninstall_ok
grep -q "^cloudme-test: removed" "$work/out-un" || fail "--uninstall says: $(cat "$work/out-un")"
uninstall_ok
[ -z "$(find / -xdev \( -uid "$last" -o -gid "$last" \) -not -path '/proc/*' 2>/dev/null)" ] || fail "files of the account are left"
step "uninstall: nothing left, also of a run that was killed; it can be repeated; an account that stays is named and is a failure; an empty folder macOS protects is named and is none"

[ "$(ctl /violations)" = "[]" ] || fail "contract violations: $(ctl /violations)"
kill -TERM "$main_pid"; rc=0; wait "$main_pid" || rc=$?
[ "$rc" = 0 ] || fail "cmt-fakecenter exited with $rc (contract violation?)"
echo "in-macos: OK ($steps steps)"
