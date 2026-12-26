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
# account id repaired); an upgrade the agent makes itself; links in the settings and status
# directories; the token used up, never used, missing; a service that was turned off (with
# launchctl, in the settings) or that macOS does not start; an account macOS does not let it make or delete; what it says about
# sleep and FileVault, and that it never changes them; the uninstall.
set -euo pipefail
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
step() { steps=$((steps + 1)); echo "ok $steps  $*"; }
same() { cmp -s "$1" "$2"; }
mode() { stat -c '%U:%G %a' "$1"; }

[ "$(uname -m)" = x86_64 ] || fail "this test runs the amd64 build and needs an x86_64 container"
[ -x "$fc" ] || fail "no $fc (make tools)"
b1="$dist/dl/agent/$t1/cloudme-test-agent-$t1-server-amd64"
b2="$dist/dl/agent/$t2/cloudme-test-agent-$t2-server-amd64"
for f in "$b1" "$b2"; do [ -f "$f" ] || fail "no $f (make build)"; done
apt-get update -qq && apt-get install -y -qq --no-install-recommends curl ca-certificates procps diffutils >/dev/null

# --- a Mac, as far as the installer sees it ---------------------------------------------
mkdir -p "$F/ds/Users" "$F/ds/Groups" /Library/LaunchDaemons /private/var/db /private/var/log /var/empty
grep -q '^wheel:' /etc/group || echo 'wheel:x:0:' >>/etc/group
[ -e /usr/bin/false ] || ln -s /bin/false /usr/bin/false
cp /usr/bin/find /usr/bin/find.real; cp /usr/bin/rm /usr/bin/rm.real
for c in find rm uname sw_vers sysctl df shasum pmset fdesetup dscacheutil dscl sfltool sudo launchctl; do
  /usr/bin/rm.real -f "/usr/bin/$c" "/usr/sbin/$c"; install -m 0755 "$pk/test/fake-macos" "/usr/bin/$c"
done
reset_mac() { rm -f "$F"/{os,cpu,version,arm64,free-mb,pmset,filevault,deny-ds,deny-del,switched-off,sip,nostart,onstart,refuse-bootstrap}; }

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
start_center "$(mkdl main <"$manifest")" -token tok=nMac1 -token tok2=nMac2 -token tok3=nMac3 -token toknf=nMacFile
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
! grep -q "can read" "$work/out1" || fail "a warning about a token file that only root can read"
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
# The account was deleted by hand and its id is somebody else's now: the files go to the new one.
sh -c "launchctl bootout system/$label" ; sleep 2
dscl . -delete "/Users/$acc"; dscl . -delete "/Groups/$acc"; echo 'third:x:497:20::/var/empty:/usr/bin/false' >>/etc/passwd
install_ok "$work/out3" "${base[@]}"
{ grep -q "connected as node nMacFile" "$work/out3" && [ "$(mode "$state/identity.json")" = "$acc:$acc 600" ] && [ "$(id -u "$acc")" = 496 ]; } \
  || fail "a new account id: $(id "$acc"), $(mode "$state/identity.json")"
step "second run: a missing plist, a broken program, loose modes and a lost account repaired; same node, the owner's settings kept"

# --- 4. an upgrade the agent makes itself --------------------------------------------------
# The download guard of the test builds lets the addresses of this file through (this center is
# on loopback, which the guard refuses otherwise).
echo 127.0.0.1 >"$pre/etc/test-allow-downloads"
offer() { # <version>
  ctl /offer "{\"node_id\":\"nMacFile\",\"file\":\"agent/$1/cloudme-test-agent-$1-server-amd64\",\"platform\":\"macos\",\"arch\":\"amd64\"}" >/dev/null || fail "the upgrade offer of $1"
}
offer "$t2"
ctl "/wait?node=nMacFile&version=$t2&platform=macos&timeout=60" >/dev/null || fail "no session of $t2"
pgrep -u "$acc" -f "^$state/bin/cloudme-test-agent-$t2 run " >/dev/null || pgrep -u "$acc" -af cloudme >&2 || fail "$t2 does not run from $state/bin"
install_ok "$work/out4" "${base[@]}"
grep -q "connected as node nMacFile" "$work/out4" || fail "the run after an upgrade: $(cat "$work/out4")"
ctl "/wait?node=nMacFile&version=$t2&platform=macos&timeout=30" >/dev/null || fail "the second run took the upgrade back"
step "the agent upgrades itself to $t2 (run from $state/bin); running the installer again keeps the newer one"

# --- 5. what the agent, or somebody with root, puts in the way ------------------------------
victim="$work/victim-conf"; printf 'secret-conf\n' >"$victim"; chmod 0600 "$victim"
rm -f "$conf" "$ca"; ln -s "$victim" "$conf"; mkdir "$ca"; echo x >"$ca/inner"
install_ok "$work/out5" "${base[@]}"
grep -q "connected as node nMacFile" "$work/out5" || fail "the run with a link and a directory in $pre/etc"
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
grep -q "connected as node nMacFile" "$work/out6" || fail "a service turned off with launchctl was not turned on again"
touch "$F/refuse-bootstrap"; rc=0; sh "$inst" "${base[@]}" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "macOS does not start the service" "$work/out" && grep -q "Login Items" "$work/out"; } || fail "a service macOS refuses: exit $rc: $(cat "$work/out")"
reset_mac
# Turned off in the settings of macOS: launchd starts it now, but not after a restart.
touch "$F/switched-off"
install_ok "$work/out6b" "${base[@]}"
{ grep -q "connected as node nMacFile" "$work/out6b" && grep -q "is turned off under System Settings > General > Login Items" "$work/out6b"; } || fail "no word about the switch in the settings"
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

# --- 9. uninstall ---------------------------------------------------------------------------------------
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
[ -z "$(find / -xdev \( -uid 496 -o -uid 497 -o -gid 496 -o -gid 497 \) -not -path '/proc/*' 2>/dev/null)" ] || fail "files of the account are left"
step "uninstall: nothing left, also of a run that was killed; it can be repeated; an account that stays is named and is a failure; an empty folder macOS protects is named and is none"

[ "$(ctl /violations)" = "[]" ] || fail "contract violations: $(ctl /violations)"
kill -TERM "$main_pid"; rc=0; wait "$main_pid" || rc=$?
[ "$rc" = 0 ] || fail "cmt-fakecenter exited with $rc (contract violation?)"
echo "in-macos: OK ($steps steps)"
