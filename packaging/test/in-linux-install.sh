#!/usr/bin/env bash
# Runs inside debian:13 (started by host-linux-install.sh).
# Usage: in-linux-install.sh <version, e.g. v0.1.0>
#
# Runs the one-line installer (agent/packaging/install.sh) against cmt-fakecenter on
# loopback. There is no systemd in the container: test/fake-systemctl stands in for
# systemctl and starts the agent from the installed unit's ExecStart the way systemd
# would (user cloudme-test, CAP_NET_RAW as the only capability, no new privileges).
#
# What is checked: everything install.sh must refuse (usage errors, not root, no
# systemd, unsupported CPU, an installed deb or rpm, a symbolic link as the config
# directory, a manifest with a wrong checksum or size, without the build or with a URL
# outside <base>/dl/) leaves the machine untouched; a good install (the build the
# manifest lists, the unit and settings it promises, the token gone once the agent has
# connected); re-running it; the settings directory that the agent can not change, and
# links in it that are replaced, not followed; a stale
# status file, and a FIFO or links in its place (never opened or followed); a token
# that never gets used, one that is rejected, none at all; --uninstall; a script install
# over a deb that was removed (not purged), which a later dpkg --purge must leave
# intact; and the deb, which must refuse to install over the script install. Those last
# cases install the real deb, which remote-pkg.sh linux-pkg builds.
set -euo pipefail
[ $# = 1 ] || { echo "usage: in-linux-install.sh <version>" >&2; exit 2; }
ver="$1"
: "${CMT_SCHEMA_DIR:?set CMT_SCHEMA_DIR to agent/proto/schema}"
dist=/src/dist; fc="$dist/tools/cmt-fakecenter"; pk=/src/agent/packaging; inst="$pk/install.sh"
work="$(mktemp -d)"; chmod 0755 "$work"
pids=()
C_URL="" C_CTL="" C_CA="" C_PID=""

fail() {
  echo "FAIL $*"
  if [ -f /tmp/agent.log ]; then echo "--- tail of agent.log"; tail -n 40 /tmp/agent.log; fi
  if [ -f /tmp/systemctl.log ]; then echo "--- systemctl.log"; tail -n 40 /tmp/systemctl.log; fi
  for f in "$work"/center*.log; do [ -f "$f" ] && { echo "--- tail of $(basename "$f")"; tail -n 10 "$f"; }; done
  exit 1
}
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  for p in ${pids[@]+"${pids[@]}"}; do kill "$p" 2>/dev/null || true; done
  if [ -f /tmp/fake-systemd-cloudme-test.pid ]; then kill "$(cat /tmp/fake-systemd-cloudme-test.pid)" 2>/dev/null || true; fi
  rm -rf "$work"
}
trap cleanup EXIT
step() { echo "ok   $*"; }
same() { [ "$(cksum <"$1")" = "$(cksum <"$2")" ]; }   # cmp is not in every image

[ "$(uname -m)" = x86_64 ] || fail "this test installs the amd64 build and needs an x86_64 container"
[ -x "$fc" ] || fail "no $fc (make tools)"
agent_bin_src="$dist/dl/agent/$ver/cloudme-test-agent-$ver-server-amd64"
[ -f "$agent_bin_src" ] || fail "no $agent_bin_src (make build)"
for c in setpriv getent useradd; do command -v "$c" >/dev/null || fail "$c is not installed in the image"; done
apt-get update -qq && apt-get install -y -qq --no-install-recommends curl ca-certificates openssl python3 procps >/dev/null

# --- helpers ------------------------------------------------------------------------
ncenter=0
start_center() { # <dl dir> [serve flags...]: sets C_URL C_CTL C_CA C_PID
  local dl="$1" log line; shift
  ncenter=$((ncenter + 1))
  log="$work/center$ncenter.log"; C_CA="$work/ca$ncenter.pem"
  : >"$log" # there before serve is: it is read at once below
  # serve reads the manifests once at start: they are written before this is called.
  "$fc" serve -listen 127.0.0.1:0 -public-host 127.0.0.1 -control 127.0.0.1:0 -ca-out "$C_CA" -dl "$dl" \
    -heartbeat 1 "$@" 2>"$log" &
  C_PID=$!; pids+=("$C_PID")
  C_URL="" C_CTL=""
  for _ in $(seq 100); do
    line="$(sed -n 's|^cmt-fakecenter: center \(https://[^,]*\), control \(http://.*\)$|\1 \2|p' "$log")"
    if [ -n "$line" ]; then read -r C_URL C_CTL <<<"$line"; break; fi
    kill -0 "$C_PID" 2>/dev/null || fail "cmt-fakecenter exited at start: $(cat "$log")"
    sleep 0.1
  done
  [ -n "$C_URL" ] && [ -s "$C_CA" ] || fail "cmt-fakecenter did not report that it is ready"
  chmod 0644 "$C_CA"
}
stop_center() { kill -TERM "$C_PID" 2>/dev/null || true; wait "$C_PID" 2>/dev/null || true; }
ctl() { "$fc" ctl "$main_ctl$1" "${@:2}"; }

agent_running() { # a "cloudme-test-agent run" process exists
  local f
  for f in /proc/[0-9]*/cmdline; do
    case "$(tr '\0' ' ' <"$f" 2>/dev/null || true)" in *cloudme-test-agent\ run*) return 0 ;; esac
  done
  return 1
}
assert_clean() { # <context>: nothing of the agent is on the machine
  local p
  for p in /usr/local/bin/cloudme-test-agent /usr/local/bin/cloudme-test-agent.new \
           /etc/systemd/system/cloudme-test.service /etc/systemd/system/cloudme-test.service.new \
           /etc/cloudme-test /var/lib/cloudme-test /run/cloudme-test; do
    { [ ! -e "$p" ] && [ ! -L "$p" ]; } || fail "$1: $p exists"
  done
  ! getent passwd cloudme-test >/dev/null || fail "$1: user cloudme-test exists"
  ! getent group cloudme-test >/dev/null || fail "$1: group cloudme-test exists"
  ! agent_running || fail "$1: an agent is running"
  ! compgen -G '/etc/.cloudme-test-install.*' >/dev/null || fail "$1: a staging directory is left in /etc"
}
# refused <exit code> <text> <install.sh args...>: install.sh exits with that code, says
# the text and leaves nothing behind.
refused() {
  local want="$1" text="$2" rc=0; shift 2
  sh "$inst" "$@" >"$work/out" 2>&1 || rc=$?
  [ "$rc" = "$want" ] || fail "install.sh $*: exit $rc, want $want: $(cat "$work/out")"
  grep -q -- "$text" "$work/out" || fail "install.sh $*: no '$text' in: $(cat "$work/out")"
  assert_clean "after install.sh $*"
}
# install_ok <out file> <install.sh args...>: install.sh must exit 0; the output is shown and kept.
install_ok() {
  local out="$1" rc=0; shift
  sh "$inst" "$@" >"$out" 2>&1 || rc=$?
  cat "$out"
  [ "$rc" = 0 ] || fail "install.sh $*: exit $rc"
}
as_agent() { env -i PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin setpriv --reuid cloudme-test --regid cloudme-test --init-groups "$@"; }
# A manifest (stdin) served by a center of its own, next to the real builds.
mkdl() { # name
  local d="$work/dl-$1"
  mkdir -p "$d/agent"
  ln -s "$dist/dl/agent/$ver" "$d/agent/$ver"
  cat >"$d/agent/stable.txt"
  echo "$d"
}
refuse_manifest() { # name text: the manifest comes on stdin
  local d
  d="$(mkdl "$1")"
  start_center "$d"
  refused 1 "$2" --token tok --base-url "$C_URL" --extra-ca "$C_CA"
  stop_center
}
dpkg_status="$work/dpkg-status.orig"; cp /var/lib/dpkg/status "$dpkg_status"
dpkg_entry() { # <Status: field>: pretend the deb is in that state
  { cat "$dpkg_status"
    printf 'Package: cloudme-test-agent\nStatus: %s\nPriority: optional\nSection: net\nInstalled-Size: 1\n' "$1"
    printf 'Maintainer: Cloud.me Test <support@cloud.me>\nArchitecture: amd64\nVersion: 0.0.1\nDescription: test entry\n test entry\n\n'
  } >/var/lib/dpkg/status
}

# --- the center the real installs talk to ---------------------------------------------
# -dl serves dist/dl; agent/stable.txt is served with https://www.cloud.me/dl/ replaced by this center.
start_center "$dist/dl" -token tok=nLinInst1 -token tok2=nLinInst2 -token tok3=nLinInst3 -token toknf=nLinFile
main_url="$C_URL"; main_ctl="$C_CTL"; main_ca="$C_CA"; main_pid="$C_PID"
base=(--base-url "$main_url" --extra-ca "$main_ca")
{ [ -n "$(cat "$dist/dl/agent/stable.txt")" ] && grep -q '^linux amd64 ' "$dist/dl/agent/stable.txt"; } || fail "the test manifest has no linux amd64 line"

# --- 1. everything install.sh refuses leaves the machine as it was ----------------------
refused 2 "unknown option" --bogus
refused 2 "needs a value" --token
refused 2 "needs a value" --base-url
refused 2 "https://" --base-url http://example.com
refused 2 "not allowed" --token "two words"
refused 2 "needs a value" --token-file
refused 2 "no such file" --token-file /nonexistent/token
printf '\ntok\n' >"$work/token"; refused 2 "no token in the first line" --token-file "$work/token"
echo "two words" >"$work/token"; refused 2 "not allowed" --token-file "$work/token"
echo tok >"$work/token"; refused 2 "use one of them" --token tok --token-file "$work/token"
refused 2 "no such file" --extra-ca /nonexistent/ca.pem
{ sh "$inst" --help >"$work/out" && grep -q -- "--uninstall" "$work/out"; } || fail "--help does not print the usage"
rc=0; setpriv --reuid 65534 --regid 65534 --clear-groups sh "$inst" --token tok >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "as root" "$work/out"; } || fail "not root: exit $rc: $(cat "$work/out")"
refused 1 "systemd is required" --token tok "${base[@]}"       # no /run/systemd/system yet
step "usage errors exit 2, a non-root user and a machine without systemd exit 1; nothing is installed"

mkdir -p /run/systemd/system
install -m 0755 "$pk/test/fake-systemctl" /usr/local/bin/systemctl
: >/tmp/systemctl.log

# An unsupported CPU (uname is shadowed first on the installer's PATH).
# shellcheck disable=SC2016  # the text of the stand-in script
printf '#!/bin/sh\nif [ "${1:-}" = -m ]; then echo sparc64; else exec /usr/bin/uname "$@"; fi\n' >/usr/local/sbin/uname
chmod 0755 /usr/local/sbin/uname
refused 1 "unsupported CPU sparc64" --token tok "${base[@]}"
rm -f /usr/local/sbin/uname
# An installed rpm.
# shellcheck disable=SC2016  # the text of the stand-in script
printf '#!/bin/sh\n[ "${1:-}" = -q ] && exit 0\nexit 1\n' >/usr/local/sbin/rpm
chmod 0755 /usr/local/sbin/rpm
refused 1 "rpm package" --token tok "${base[@]}"
rm -f /usr/local/sbin/rpm
# An installed deb is refused, a removed-but-not-purged one (dpkg state rc) is not:
# `dpkg -s` succeeds for that one too.
dpkg_entry "install ok installed"
[ "$(dpkg-query -W -f='${Status}' cloudme-test-agent)" = "install ok installed" ] || fail "the test dpkg entry is not read back"
refused 1 "deb package" --token tok "${base[@]}"
dpkg_entry "deinstall ok config-files"
[ "$(dpkg-query -W -f='${Status}' cloudme-test-agent)" = "deinstall ok config-files" ] || fail "the rc test entry is not read back"
dpkg -s cloudme-test-agent >/dev/null 2>&1 || fail "dpkg -s does not succeed for a removed, not purged package (the test entry is not realistic)"
step "an unsupported CPU, an installed rpm and an installed deb are refused; nothing is installed"

# A download that stops early must not run half an installer: the script is functions and one
# last call, so a truncated copy does nothing (the deb entry above is in the state rc, which
# does not stop an install: a complete script would go on to download).
head -c 3000 "$inst" | sh -s -- --token tok "${base[@]}" >"$work/out" 2>&1 || true
! grep -q "downloading" "$work/out" || fail "a truncated install.sh ran: $(cat "$work/out")"
assert_clean "after a truncated install.sh"
sed '$d' "$inst" | sh -s -- --token tok "${base[@]}" >"$work/out" 2>&1 || true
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

# A symbolic link in place of /etc/cloudme-test (only root can make one) is refused, not
# followed, and removing it takes the link, not what it points to.
mkdir /etc/cmt-victim-cfg; chmod 0755 /etc/cmt-victim-cfg; echo keep >/etc/cmt-victim-cfg/keep
ln -s /etc/cmt-victim-cfg /etc/cloudme-test
rc=0; sh "$inst" --token tok "${base[@]}" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "symbolic link" "$work/out"; } || fail "a linked config directory: exit $rc: $(cat "$work/out")"
[ "$(stat -c '%U:%G:%a' /etc/cmt-victim-cfg)" = "root:root:755" ] || fail "install.sh chowned through /etc/cloudme-test: $(stat -c '%U:%G:%a' /etc/cmt-victim-cfg)"
! getent passwd cloudme-test >/dev/null && [ ! -e /usr/local/bin/cloudme-test-agent ] || fail "a linked config directory: the install went on"
sh "$inst" --uninstall >/dev/null
{ [ ! -e /etc/cloudme-test ] && [ ! -L /etc/cloudme-test ]; } || fail "--uninstall left the /etc/cloudme-test link"
[ "$(cat /etc/cmt-victim-cfg/keep)" = keep ] && [ "$(stat -c '%U:%G:%a' /etc/cmt-victim-cfg)" = "root:root:755" ] \
  || fail "--uninstall followed the /etc/cloudme-test link"
rm -rf /etc/cmt-victim-cfg
step "a symbolic link as the config directory is refused and, on uninstall, removed without being followed"

# Manifests that must not be trusted. Each one is served by a center of its own, and the
# real build is downloadable from all of them: only the installer's checks stop it.
manifest="$dist/dl/agent/stable.txt"
zeros="$(printf '%064d' 0)"
refuse_manifest sha "checksum mismatch" < <(awk -v z="$zeros" '$1 == "linux" && $2 == "amd64" { $3 = z } { print }' "$manifest")
refuse_manifest size "size mismatch" < <(awk '$1 == "linux" && $2 == "amd64" { $4 = $4 + 1 } { print }' "$manifest")
refuse_manifest norow "no stable linux build for amd64" < <(grep -v '^linux amd64 ' "$manifest")
# The next three are refused before anything is downloaded: the message is not "download failed".
refuse_manifest foreign "unexpected download URL" < <(sed 's#https://www.cloud.me/dl/#https://evil.example/dl/#' "$manifest")
! grep -q "download failed" "$work/out" || fail "a foreign URL was fetched: $(cat "$work/out")"
refuse_manifest dotdot "unexpected download URL" \
  < <(sed '/^linux amd64 /s#https://www.cloud.me/dl/agent/#https://www.cloud.me/dl/agent/../agent/#' "$manifest")
! grep -q "download failed" "$work/out" || fail "a URL with .. was fetched: $(cat "$work/out")"
refuse_manifest query "unexpected download URL" < <(sed '/^linux amd64 /s#$#?x=1#' "$manifest")
! grep -q "download failed" "$work/out" || fail "a URL with a query was fetched: $(cat "$work/out")"
step "a wrong checksum or size, no build for this CPU and URLs outside <base>/dl/ (a foreign host, .., a query) are refused; nothing is installed"
# Malformed fields are refused before anything is downloaded: a fourth field, a checksum that is
# not 64 hex digits (a * must not expand to file names), a size that is not a number.
refuse_manifest fields "malformed line" < <(awk '$1 == "linux" && $2 == "amd64" { $0 = $0 " extra" } { print }' "$manifest")
refuse_manifest glob "malformed checksum" < <(awk '$1 == "linux" && $2 == "amd64" { $3 = "*" } { print }' "$manifest")
refuse_manifest upper "malformed checksum" < <(awk '$1 == "linux" && $2 == "amd64" { $3 = toupper($3) } { print }' "$manifest")
refuse_manifest nosize "malformed size" < <(awk '$1 == "linux" && $2 == "amd64" { $4 = $4 "k" } { print }' "$manifest")
! grep -q "download failed\|downloading" "$work/out" || fail "a malformed line was used: $(cat "$work/out")"
# The version reaches the terminal: control characters in it never do.
refuse_manifest esc "size mismatch" < <(awk '$1 == "version" { $2 = $2 "\033[31m" } $1 == "linux" && $2 == "amd64" { $4 = $4 + 1 } { print }' "$manifest")
! grep -q "$(printf '\033')" "$work/out" || fail "a control character of the manifest reached the terminal"
step "malformed manifest fields (a fourth field, a glob or upper-case checksum, a size with a unit) are refused; the version is printed without control characters"

# Downloads that must not be trusted: a server that redirects, never stops, or brings nothing, and
# one that is only slow.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=127.0.0.1 \
  -addext subjectAltName=IP:127.0.0.1 -keyout "$work/bad.key" -out "$work/bad.pem" 2>/dev/null
python3 -I "$pk/test/bad-dl-server.py" "$work/bad.pem" "$work/bad.key" "$agent_bin_src" "$work/bad.log" linux stable.txt >"$work/bad.port" 2>/dev/null &
pids+=("$!"); for _ in $(seq 50); do [ -s "$work/bad.port" ] && break; sleep 0.1; done
bad="https://127.0.0.1:$(cat "$work/bad.port")"
used_kb() { { du -sk "$work" 2>/dev/null || true; } | cut -f1; } # a file may go while it is counted
before_kb=$(used_kb)
bad_download() { # <case> <text>
  local rc=0 p n
  : >"$work/bad.log"
  CMT_INSTALL_STALL_SEC=2 TMPDIR="$work" timeout 90 sh "$inst" --token tok --base-url "$bad/$1" --extra-ca "$work/bad.pem" >"$work/out" 2>&1 & p=$!
  while kill -0 "$p" 2>/dev/null; do
    n=$(used_kb); if [ "${n:-0}" -ge $((before_kb + 60000)) ]; then kill "$p" || true; pkill curl || true; fail "download case $1: it does not stop writing"; fi
    sleep 0.1
  done
  wait "$p" || rc=$?
  [ "$rc" = 1 ] || fail "download case $1: exit $rc (124: it hung): $(tail -n 5 "$work/out")"
  grep -q -- "$2" "$work/out" || fail "download case $1: no '$2' in: $(cat "$work/out")"
  assert_clean "after the download case $1"
}
bad_download redirlist "download failed"; ! grep -q '^/good/' "$work/bad.log" || fail "a redirect of the list was followed"
bad_download redirprog "download failed"; ! grep -q '^/good/' "$work/bad.log" || fail "a redirect of the program was followed"
for c in endlesslist endlessprog hanglist hangprog; do bad_download "$c" "download failed"; done
bad_download huge "malformed size"; bad_download big "malformed size"
bad_download slow "checksum mismatch"
step "downloads: redirects are not followed, a server that never stops or brings nothing is given up, a slow one is waited for, sizes beyond reason are refused"

# The token from a file: no command has it as an argument at any time, which every user of the
# machine could read. What runs is written down all the while (the test's own center, which is
# started with its tokens, left out).
printf ' toknf \r\nsecond line\n' >"$work/token"; chmod 0600 "$work/token"
(while :; do for f in /proc/[0-9]*/cmdline; do { tr '\0' ' ' <"$f"; echo; } 2>/dev/null || true; done; done) >"$work/ps" &
ps_pid=$!; pids+=("$ps_pid")
install_ok "$work/out-file" --token-file "$work/token" "${base[@]}"
kill "$ps_pid"; wait "$ps_pid" 2>/dev/null || true
grep -q "connected as node nLinFile" "$work/out-file" || fail "no install with --token-file"
! grep -q "can read" "$work/out-file" || fail "a warning about a token file that only root can read"
grep -v 'cmt-fakecenter' "$work/ps" >"$work/ps.ours"; rm -f "$work/ps"
grep -q -- "--token-file $work/token" "$work/ps.ours" || fail "the list of what ran lacks the installer"
! grep -q toknf "$work/ps.ours" || fail "the token of --token-file is an argument of a command: $(grep -m 3 toknf "$work/ps.ours")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' /etc/cloudme-test/agent.conf || fail "the token of --token-file is left in agent.conf"
[ "$(wc -l <"$work/token")" = 2 ] || fail "the owner's token file was changed"
sh "$inst" --uninstall >/dev/null
chmod 0644 "$work/token"; rc=0; sh "$inst" --token-file "$work/token" --base-url http://example.com >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 2 ] && ! grep -q toknf "$work/out"; } || fail "a refused run with --token-file: exit $rc: $(cat "$work/out")"
assert_clean "after --token-file"
step "the token from a file (--token-file): connected as nLinFile, never an argument of a command, gone from agent.conf"

# --- 2. a good install ----------------------------------------------------------------
: >/tmp/systemctl.log
install_ok "$work/out1" --token tok "${base[@]}"
grep -q "connected as node nLinInst1" "$work/out1" || fail "install did not report the node"
same /usr/local/bin/cloudme-test-agent "$agent_bin_src" || fail "installed binary is not the stable linux/amd64 build"
[ "$(stat -c '%U:%G %a' /usr/local/bin/cloudme-test-agent)" = "root:root 755" ] || fail "binary owner/mode $(stat -c '%U:%G %a' /usr/local/bin/cloudme-test-agent)"
[ ! -e /usr/local/bin/cloudme-test-agent.new ] || fail "the .new file is left"
unit=/etc/systemd/system/cloudme-test.service
sed 's|^ExecStart=/usr/bin/cloudme-test-agent |ExecStart=/usr/local/bin/cloudme-test-agent |' "$pk/linux/cloudme-test.service" >"$work/unit.want"
same "$unit" "$work/unit.want" || fail "the unit is not linux/cloudme-test.service with ExecStart in /usr/local/bin: $(diff "$work/unit.want" "$unit" | head)"
grep -q '^ExecStart=/usr/local/bin/cloudme-test-agent run --platform linux$' "$unit" || fail "unit not rendered for /usr/local/bin"
[ "$(stat -c '%U:%G %a' "$unit")" = "root:root 644" ] || fail "unit owner/mode $(stat -c '%U:%G %a' "$unit")"
id cloudme-test >/dev/null || fail "user cloudme-test missing"
[ "$(id -u cloudme-test)" -lt 1000 ] || fail "cloudme-test is not a system user (uid $(id -u cloudme-test))"
case "$(getent passwd cloudme-test | cut -d: -f7)" in */nologin|*/false) ;; *) fail "cloudme-test has a login shell" ;; esac
[ "$(stat -c '%U:%G %a' /etc/cloudme-test)" = "root:cloudme-test 750" ] || fail "config dir: $(stat -c '%U:%G %a' /etc/cloudme-test)"
conf=/etc/cloudme-test/agent.conf
[ "$(stat -c '%U:%G %a' "$conf")" = "root:cloudme-test 640" ] || fail "agent.conf owner/mode $(stat -c '%U:%G %a' "$conf")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' "$conf" || fail "token left in agent.conf after connecting"
grep -qx "CMT_CENTER=$main_url" "$conf" || fail "CMT_CENTER missing"
grep -qx "CMT_FALLBACK_URL=wss://${main_url#https://}/v1/ws" "$conf" || fail "CMT_FALLBACK_URL missing"
grep -qx 'CMT_EXTRA_CA=/etc/cloudme-test/extra-ca.pem' "$conf" || fail "CMT_EXTRA_CA missing"
# The rest of agent.conf is the commented default the packages ship.
grep -v '^CMT_\(CENTER\|FALLBACK_URL\|EXTRA_CA\)=' "$conf" >"$work/conf.rest"
same "$work/conf.rest" "$pk/linux/agent.conf" || fail "agent.conf is not the default plus the three settings: $(diff "$pk/linux/agent.conf" "$work/conf.rest" | head)"
[ "$(stat -c '%U:%G %a' /etc/cloudme-test/extra-ca.pem)" = "root:cloudme-test 640" ] || fail "extra-ca.pem owner/mode $(stat -c '%U:%G %a' /etc/cloudme-test/extra-ca.pem)"
same /etc/cloudme-test/extra-ca.pem "$main_ca" || fail "extra-ca.pem is not the CA given"
[ "$(grep -n -m1 '^daemon-reload$' /tmp/systemctl.log | cut -d: -f1)" -lt "$(grep -n -m1 '^enable cloudme-test.service$' /tmp/systemctl.log | cut -d: -f1)" ] \
  || fail "systemctl calls out of order: $(tr '\n' ';' </tmp/systemctl.log)"
grep -q '^start cloudme-test.service$' /tmp/systemctl.log || fail "service not started: $(tr '\n' ';' </tmp/systemctl.log)"
ctl "/wait?node=nLinInst1&version=$ver&arch=amd64&platform=linux&cap=raw_socket&timeout=30" >/dev/null || fail "no session with raw_socket"
pid="$(cat /tmp/fake-systemd-cloudme-test.pid)"
[ "$(awk '/^Uid:/ {print $2}' "/proc/$pid/status")" = "$(id -u cloudme-test)" ] || fail "agent not running as cloudme-test"
[ "$(awk '$1 == "CapEff:" {print $2}' "/proc/$pid/status")" = 0000000000002000 ] || fail "agent capabilities: $(grep '^CapEff' "/proc/$pid/status")"
[ "$(stat -c '%U %a' /var/lib/cloudme-test/identity.json)" = "cloudme-test 600" ] || fail "identity.json owner/mode"
[ ! -e /etc/cloudme-test/identity.json ] || fail "identity.json was written into /etc/cloudme-test"
/usr/local/bin/cloudme-test-agent status --platform linux >/dev/null || fail "status does not say connected"
# The agent reads its settings and can change none of them.
as_agent cat "$conf" /etc/cloudme-test/extra-ca.pem >/dev/null || fail "the agent cannot read agent.conf and extra-ca.pem"
for how in "touch /etc/cloudme-test/new" "rm -f $conf" "mv $conf /etc/cloudme-test/moved" "ln -s /etc/passwd /etc/cloudme-test/link" \
           "sh -c 'echo CMT_TRAFFIC_DAY_MB=0 >>$conf'" "chmod 0666 $conf"; do
  if as_agent sh -c "$how" 2>/dev/null; then fail "the agent could change its settings directory: $how"; fi
done
[ "$(ls -A /etc/cloudme-test | tr '\n' ' ')" = "agent.conf extra-ca.pem " ] || fail "the settings directory: $(ls -A /etc/cloudme-test)"
step "install: the stable amd64 build, the unit, user, default settings and CA; connected as nLinInst1; token gone; identity in /var/lib, settings read-only for the agent"

# --- 3. running it again keeps the owner's settings and the identity ---------------------------
echo 'CMT_MAX_CONCURRENCY=3' >>"$conf"
id_before="$(cksum </var/lib/cloudme-test/identity.json)"
# Piped the way the one-liner does it: the script comes on stdin.
rc=0
# shellcheck disable=SC2002  # a pipe, not a file, as in curl | sh
cat "$inst" | sh -s -- "${base[@]}" >"$work/out2" 2>&1 || rc=$?
cat "$work/out2"
[ "$rc" = 0 ] || fail "install.sh piped into sh: exit $rc"
grep -q "connected as node nLinInst1" "$work/out2" || fail "the second run did not report the node"
grep -qx 'CMT_MAX_CONCURRENCY=3' "$conf" || fail "the owner's setting was lost"
[ "$(grep -c '^CMT_CENTER=' "$conf")" = 1 ] || fail "CMT_CENTER written twice"
[ "$(cksum </var/lib/cloudme-test/identity.json)" = "$id_before" ] || fail "identity.json changed"
[ "$(stat -c '%U:%G %a' "$conf")" = "root:cloudme-test 640" ] || fail "agent.conf owner/mode $(stat -c '%U:%G %a' "$conf")"
step "second run: same node, the owner's settings kept, nothing written twice"

# --- 4. links in the settings directory must not steer root -------------------------------------
# install.sh runs as root and rewrites agent.conf and extra-ca.pem there. The agent can not put
# anything there (checked above), but someone with root can have left links in their place:
# nothing may be read, chowned, chmodded or written through them.
victim_conf=/etc/cmt-victim-conf; victim_ca=/etc/cmt-victim-ca
printf 'secret-conf\n' >"$victim_conf"; chmod 0600 "$victim_conf"
printf 'secret-ca\n' >"$victim_ca"; chmod 0600 "$victim_ca"
victims() { stat -c '%U:%G:%a' "$victim_conf" "$victim_ca" | tr '\n' ' '; cat "$victim_conf" "$victim_ca" | tr '\n' ' '; }
victims_before="$(victims)"
sh -c "rm -f /etc/cloudme-test/agent.conf /etc/cloudme-test/extra-ca.pem \
  && ln -s $victim_conf /etc/cloudme-test/agent.conf && ln -s $victim_ca /etc/cloudme-test/extra-ca.pem" \
  || fail "could not plant the links"
install_ok "$work/out3" "${base[@]}"
grep -q "connected as node nLinInst1" "$work/out3" || fail "the run with planted links did not connect"
[ "$(victims)" = "$victims_before" ] || fail "install.sh followed the agent's links: before '$victims_before', after '$(victims)'"
for f in "$conf" /etc/cloudme-test/extra-ca.pem; do { [ -f "$f" ] && [ ! -L "$f" ]; } || fail "$f is not a regular file: $(ls -ld "$f")"; done
[ "$(stat -c '%U:%G %a' "$conf")" = "root:cloudme-test 640" ] || fail "agent.conf after the links: $(stat -c '%U:%G %a' "$conf")"
[ "$(stat -c '%U:%G %a' /etc/cloudme-test/extra-ca.pem)" = "root:cloudme-test 640" ] || fail "extra-ca.pem after the links"
! grep -q 'secret' "$conf" /etc/cloudme-test/extra-ca.pem || fail "the contents of a linked file leaked into agent.conf or the CA file"
same /etc/cloudme-test/extra-ca.pem "$main_ca" || fail "extra-ca.pem is not the CA given"
step "links in place of agent.conf and extra-ca.pem are replaced, not followed (nothing read, chowned or written through them)"
# A directory in place of agent.conf, a dangling link in place of extra-ca.pem.
sh -c "rm -f /etc/cloudme-test/agent.conf /etc/cloudme-test/extra-ca.pem && mkdir /etc/cloudme-test/agent.conf \
  && echo x >/etc/cloudme-test/agent.conf/inner && ln -s /nonexistent/target /etc/cloudme-test/extra-ca.pem" || fail "could not plant the directory"
install_ok "$work/out4" "${base[@]}"
grep -q "connected as node nLinInst1" "$work/out4" || fail "the run with a planted directory did not connect"
for f in "$conf" /etc/cloudme-test/extra-ca.pem; do { [ -f "$f" ] && [ ! -L "$f" ]; } || fail "$f is not a regular file: $(ls -ld "$f")"; done
[ "$(victims)" = "$victims_before" ] || fail "the victims changed"
rm -f "$victim_conf" "$victim_ca"
step "a directory in place of agent.conf and a dangling link in place of extra-ca.pem are replaced too"

# --- 5. a status file left by an earlier instance is not believed ---------------------------------
stale() { # <phase> <connected>
  install -d -o cloudme-test -g cloudme-test -m 0755 /run/cloudme-test
  printf '{"version":"%s","node_id":"nStale","platform":"linux","phase":"%s","connected":%s,"running_tasks":0,"buffered_results":0,"traffic_day_bytes":0,"traffic_month_bytes":0,"updated_unix_ms":1}\n' \
    "$ver" "$1" "$2" >/run/cloudme-test/status.json
}
systemctl stop cloudme-test.service
stale need_token false
# Beside the lock file of the agent that is gone, status says that nothing runs. The installer looks at
# a copy of the status alone, which still says need_token.
/usr/local/bin/cloudme-test-agent status --platform linux >"$work/stale.out" 2>&1 && fail "a stale status counts as connected"
grep -q '"phase": "not_running"' "$work/stale.out" || fail "status does not say that the agent is gone: $(cat "$work/stale.out")"
mkdir -p "$work/stale"; cp /run/cloudme-test/status.json "$work/stale/"
/usr/local/bin/cloudme-test-agent status --platform linux --run-dir "$work/stale" >"$work/stale.out" 2>&1 && fail "the stale status was not parsed as expected"
grep -q '"phase": "need_token"' "$work/stale.out" || fail "the stale need_token status is not what status reports: $(cat "$work/stale.out")"
install_ok "$work/out5" "${base[@]}"
grep -q "connected as node nLinInst1" "$work/out5" || fail "a stale need_token status was believed: $(cat "$work/out5")"
systemctl stop cloudme-test.service
stale connected true
touch /tmp/fake-systemd-nostart
CMT_INSTALL_WAIT_SEC=3 sh "$inst" "${base[@]}" >"$work/out6" 2>&1 || fail "no agent: install.sh exited $?: $(cat "$work/out6")"
! grep -q "connected as node" "$work/out6" || fail "a stale connected status was believed: $(cat "$work/out6")"
grep -q "not connected yet" "$work/out6" || fail "no hint that the agent has not connected: $(cat "$work/out6")"
rm -f /tmp/fake-systemd-nostart
install_ok "$work/out6b" "${base[@]}" >/dev/null
step "a stale need_token or connected status file from an earlier instance is not believed"

# --- 5b. the status file lies in the agent's directory: what the agent puts in its place ----------
# install.sh runs as root and reads the status while it waits. A FIFO must not make it hang, a
# link or a second (hard) link must not make it read a file of root's (here one that says
# "connected"), a link to /dev/zero must not make it read without end. fake-systemd-onstart
# plants them right after install.sh removed the old status file and started the service.
victim_status=/run/cmt-victim-status
printf '{"version":"%s","node_id":"nVictim","platform":"linux","phase":"connected","connected":true,"running_tasks":0,"buffered_results":0,"traffic_day_bytes":0,"traffic_month_bytes":0,"updated_unix_ms":1}\n' \
  "$ver" >"$victim_status"
chmod 0600 "$victim_status"
touch /tmp/fake-systemd-nostart
for how in "mkfifo /run/cloudme-test/status.json" "ln -s $victim_status /run/cloudme-test/status.json" \
           "ln $victim_status /run/cloudme-test/status.json" "ln -s /dev/zero /run/cloudme-test/status.json"; do
  printf 'mkdir -p /run/cloudme-test && rm -f /run/cloudme-test/status.json && %s\n' "$how" >/tmp/fake-systemd-onstart
  rc=0; CMT_INSTALL_WAIT_SEC=3 timeout 120 sh "$inst" "${base[@]}" >"$work/out-st" 2>&1 || rc=$?
  [ "$rc" = 0 ] || fail "status file planted with '$how': install.sh exited $rc (124: it hung): $(cat "$work/out-st")"
  ! grep -q "connected as node" "$work/out-st" || fail "status file planted with '$how': install.sh believed it: $(cat "$work/out-st")"
  grep -q "not connected yet" "$work/out-st" || fail "status file planted with '$how': no hint that the agent has not connected: $(cat "$work/out-st")"
done
# ... and swapped in after install.sh has checked a plain status file and before it reads it: a
# stand-in stat (first on the installer's PATH) does the swap right after it has answered.
cat >/usr/local/sbin/stat <<'EOF'
#!/bin/sh
/usr/bin/stat "$@"; rc=$?
if [ -f /tmp/swap-after-stat ]; then sh /tmp/swap-after-stat; fi
exit $rc
EOF
chmod 0755 /usr/local/sbin/stat
printf 'mkdir -p /run/cloudme-test && rm -f /run/cloudme-test/status.json && echo %s >/run/cloudme-test/status.json\n' \
  "'{\"version\":\"$ver\",\"phase\":\"connecting\",\"connected\":false,\"updated_unix_ms\":1}'" >/tmp/fake-systemd-onstart
for how in "ln -s $victim_status /run/cloudme-test/status.json" "mkfifo /run/cloudme-test/status.json" "ln -s /dev/zero /run/cloudme-test/status.json"; do
  printf 'rm -f /run/cloudme-test/status.json && %s\n' "$how" >/tmp/swap-after-stat
  rc=0; CMT_INSTALL_WAIT_SEC=3 timeout 120 sh "$inst" "${base[@]}" >"$work/out-st" 2>&1 || rc=$?
  [ "$rc" = 0 ] || fail "status file swapped for '$how' after the check: install.sh exited $rc (124: it hung): $(cat "$work/out-st")"
  ! grep -q "connected as node" "$work/out-st" || fail "status file swapped for '$how' after the check: install.sh read through it: $(cat "$work/out-st")"
done
rm -f /usr/local/sbin/stat /tmp/swap-after-stat
rm -f /tmp/fake-systemd-onstart /tmp/fake-systemd-nostart /run/cloudme-test/status.json "$victim_status"
install_ok "$work/out-st2" "${base[@]}" >/dev/null
grep -q "connected as node nLinInst1" "$work/out-st2" || fail "the install did not connect again after the planted status files"
step "a FIFO, a link, a hard link and a link to /dev/zero in place of status.json, also swapped in after the check: never hangs, never read through"

# --- 6. uninstall deletes everything --------------------------------------------------------------
# Also the staging directory of a run that was killed (no cleanup ran): it holds the token.
mkdir -m 0700 /etc/.cloudme-test-install.killed && echo CMT_TOKEN=left >/etc/.cloudme-test-install.killed/install.conf
: >/tmp/systemctl.log
sh "$inst" --uninstall
assert_clean "after --uninstall"
for p in /etc/systemd/system/cloudme-test.service /usr/local/bin/cloudme-test-agent; do [ ! -e "$p" ] || fail "$p left after --uninstall"; done
grep -q '^disable --now cloudme-test.service$' /tmp/systemctl.log || fail "uninstall did not disable the service: $(tr '\n' ';' </tmp/systemctl.log)"
sh "$inst" --uninstall >/dev/null || fail "--uninstall is not repeatable"
dpkg_entry "install ok installed"
rc=0; sh "$inst" --uninstall >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "deb package" "$work/out"; } || fail "--uninstall with the deb installed: exit $rc: $(cat "$work/out")"
dpkg_entry "deinstall ok config-files"
step "uninstall: no file, user, group or process left; it can be repeated and leaves a package-managed install alone"

# --- 7. the token: used up, never used, missing ----------------------------------------------------
# tok was spent by the first install: the center says so and install.sh must say so too, and not
# leave the dead token in agent.conf.
: >/tmp/systemctl.log
rc=0; sh "$inst" --token tok "${base[@]}" >"$work/out7" 2>&1 || rc=$?
[ "$rc" = 1 ] || fail "a reused token: exit $rc, want 1: $(cat "$work/out7")"
grep -q "rejected" "$work/out7" || fail "no clear message for a rejected token: $(cat "$work/out7")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' /etc/cloudme-test/agent.conf || fail "the rejected token stays in agent.conf"
grep -q '^disable --now cloudme-test.service$' /tmp/systemctl.log || fail "the service was not stopped after the rejection"
! agent_running || fail "the agent still runs after the rejection"
sh "$inst" --uninstall >/dev/null
# A token that has not been used yet stays in agent.conf until the agent has connected (the agent
# that never starts here); running install.sh again without the token finishes the job.
touch /tmp/fake-systemd-nostart
rc=0; CMT_INSTALL_WAIT_SEC=2 sh "$inst" --token tok2 "${base[@]}" >"$work/out8" 2>&1 || rc=$?
[ "$rc" = 0 ] || fail "installed but not connected: exit $rc, want 0: $(cat "$work/out8")"
grep -q "not connected yet" "$work/out8" || fail "no hint that the agent has not connected: $(cat "$work/out8")"
grep -qF "the install token is still stored in /etc/cloudme-test/agent.conf" "$work/out8" || fail "no word that the token is still stored: $(cat "$work/out8")"
grep -qF "delete the CMT_TOKEN line" "$work/out8" || fail "no word how to remove the stored token: $(cat "$work/out8")"
grep -qx 'CMT_TOKEN=tok2' /etc/cloudme-test/agent.conf || fail "the token was not kept for the agent"
[ "$(stat -c '%U:%G %a' /etc/cloudme-test/agent.conf)" = "root:cloudme-test 640" ] || fail "agent.conf owner/mode with a token"
rm -f /tmp/fake-systemd-nostart
install_ok "$work/out9" "${base[@]}"
grep -q "connected as node nLinInst2" "$work/out9" || fail "the second run did not connect with the kept token: $(cat "$work/out9")"
! grep -Eq '^[[:space:]]*CMT_TOKEN[[:space:]]*=' /etc/cloudme-test/agent.conf || fail "token left in agent.conf after connecting"
sh "$inst" --uninstall >/dev/null
# Neither a token nor an identity: nothing can happen, and it says so.
rc=0; sh "$inst" "${base[@]}" >"$work/out10" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q -- "--token" "$work/out10"; } || fail "no token: exit $rc: $(cat "$work/out10")"
sh "$inst" --uninstall >/dev/null
assert_clean "after the token cases"
step "a rejected token is reported and dropped; an unused one stays until the agent connects; none at all is reported"

# --- 8. a deb that was removed (state rc), a script install after it, then the purge --------------
# dpkg keeps a removed package until it is purged, and install.sh does not count it as installed.
# Purging it later (by hand, or one "purge every removed package" run) must not delete what the
# script install has put in its place: the same user, directories, unit and binary.
deb="$dist/pkg/deb/cloudme-test-agent_${ver#v}_amd64.deb"
[ -f "$deb" ] || fail "no $deb (remote-pkg.sh linux-pkg)"
cp "$dpkg_status" /var/lib/dpkg/status   # without the pretend entries of the sections above
dpkg -i "$deb" >"$work/dpkg.log" 2>&1 || { cat "$work/dpkg.log"; fail "dpkg -i $deb"; }
[ "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent)" = "ii " ] || fail "the deb is not installed: $(dpkg-query -W -f='${Status}' cloudme-test-agent 2>&1)"
rc=0; sh "$inst" --token tok3 "${base[@]}" >"$work/out" 2>&1 || rc=$?
{ [ "$rc" = 1 ] && grep -q "deb package" "$work/out"; } || fail "the installed deb is not refused: exit $rc: $(cat "$work/out")"
dpkg --remove cloudme-test-agent >"$work/dpkg.log" 2>&1 || { cat "$work/dpkg.log"; fail "dpkg --remove"; }
[ "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent)" = "rc " ] \
  || fail "the removed deb is not in state rc: $(dpkg-query -W -f='${Status}' cloudme-test-agent 2>&1)"
assert_clean "after dpkg --remove"
for p in /usr/bin/cloudme-test-agent /usr/lib/systemd/system/cloudme-test.service; do [ ! -e "$p" ] || fail "$p left after dpkg --remove"; done
install_ok "$work/out11" --token tok3 "${base[@]}"
grep -q "connected as node nLinInst3" "$work/out11" || fail "the install over a removed deb did not connect: $(cat "$work/out11")"
[ "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent)" = "rc " ] || fail "the install changed the dpkg state"
# Everything the script install owns, and the agent it started.
installed() {
  cksum /var/lib/cloudme-test/identity.json /etc/cloudme-test/agent.conf /etc/cloudme-test/extra-ca.pem \
    /etc/systemd/system/cloudme-test.service /usr/local/bin/cloudme-test-agent 2>&1
  stat -c '%n %U:%G %a' /etc/cloudme-test /var/lib/cloudme-test/identity.json /etc/cloudme-test/agent.conf /var/lib/cloudme-test \
    /etc/systemd/system/cloudme-test.service /usr/local/bin/cloudme-test-agent 2>&1
  id -u cloudme-test 2>&1
  getent group cloudme-test 2>&1
  cat /tmp/fake-systemd-cloudme-test.pid 2>&1
}
before="$(installed)"
pid="$(cat /tmp/fake-systemd-cloudme-test.pid)"
dpkg --purge cloudme-test-agent >"$work/dpkg.log" 2>&1 || { cat "$work/dpkg.log"; fail "dpkg --purge"; }
[ -z "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>/dev/null)" ] || fail "dpkg still knows the package after purge"
after="$(installed)"
[ "$after" = "$before" ] || fail "dpkg --purge changed the script install:
--- before
$before
--- after
$after"
kill -0 "$pid" 2>/dev/null || fail "dpkg --purge stopped the agent of the script install"
/usr/local/bin/cloudme-test-agent status --platform linux >/dev/null || fail "status after dpkg --purge: the agent is not connected"
ctl "/wait?node=nLinInst3&version=$ver&arch=amd64&platform=linux&cap=raw_socket&timeout=30" >/dev/null || fail "no session after dpkg --purge"
step "deb installed, removed (rc), script install, dpkg --purge: the script install keeps its identity, settings, user, unit and binary, and the agent stays connected"

# --- 9. the deb is not installed over the script install ------------------------------------------
# The package would share the script install's user and directories, and removing it later would
# delete that install's identity and user while its unit and binary stay.
rc=0; dpkg -i "$deb" >"$work/dpkg.log" 2>&1 || rc=$?
[ "$rc" != 0 ] || fail "dpkg -i installed the deb over the script install: $(cat "$work/dpkg.log")"
grep -q 'from the install script' "$work/dpkg.log" || fail "the deb's refusal does not say why: $(cat "$work/dpkg.log")"
case "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>/dev/null || true)" in
  ""|?n*) ;;
  *) fail "dpkg state after the refused install: $(dpkg-query -W -f='${Status}' cloudme-test-agent 2>&1)" ;;
esac
for p in /usr/bin/cloudme-test-agent /usr/lib/systemd/system/cloudme-test.service /usr/share/cloudme-test-agent; do
  [ ! -e "$p" ] || fail "$p exists after the refused deb install"
done
after="$(installed)"
[ "$after" = "$before" ] || fail "the refused deb install changed the script install:
--- before
$before
--- after
$after"
kill -0 "$pid" 2>/dev/null || fail "the refused deb install stopped the agent of the script install"
/usr/local/bin/cloudme-test-agent status --platform linux >/dev/null || fail "status after the refused deb install: the agent is not connected"
sh "$inst" --uninstall >/dev/null
assert_clean "after --uninstall of the install over a removed deb"
step "the deb refuses to install over the script install, which stays as it was"

[ "$(ctl /violations)" = "[]" ] || fail "contract violations: $(ctl /violations)"
kill -TERM "$main_pid"
rc=0; wait "$main_pid" || rc=$?
[ "$rc" = 0 ] || fail "cmt-fakecenter exited with $rc (contract violation?)"
echo "in-linux-install: OK"
