#!/usr/bin/env bash
# Runs inside debian:13 or almalinux:9 (started by host-linux-pkg.sh).
# Usage: in-linux-pkg.sh <debian|almalinux> <version, e.g. v0.1.0>
#
# Installs the deb (debian) or the rpm (almalinux), starts the agent from the
# installed unit's ExecStart the way systemd does (user cloudme-test, CAP_NET_RAW
# as the only ambient capability, no new privileges, a clean environment) against
# cmt-fakecenter on loopback, then upgrades the package in place, removes it,
# installs it again and removes it again. A first install over an installation of
# the one-line install script is refused. There is no systemd in the container:
# the unit's sandboxing (ProtectSystem, StateDirectory, ...) is checked statically
# here and by systemd-analyze verify in `make linux-pkg`, and the maintainer
# scripts' systemd branch runs once more with a stand-in systemctl that records
# its calls.
set -euo pipefail
[ $# = 2 ] || { echo "usage: in-linux-pkg.sh <debian|almalinux> <version>" >&2; exit 2; }
distro="$1"; ver="$2"; pver="${ver#v}"
case "$distro" in debian|almalinux) ;; *) echo "in-linux-pkg: unknown distro '$distro'" >&2; exit 2 ;; esac
: "${CMT_SCHEMA_DIR:?set CMT_SCHEMA_DIR to agent/proto/schema}"
dist=/src/dist; fc="$dist/tools/cmt-fakecenter"
unit=/usr/lib/systemd/system/cloudme-test.service
work="$(mktemp -d)"; chmod 0755 "$work"
center_pid="" agent_pid="" stub="" real_systemctl="" made_run_systemd=""

fail() {
  echo "FAIL ($distro) $*"
  if [ -f "$work/agent.log" ]; then echo "--- tail of agent.log"; tail -n 40 "$work/agent.log"; fi
  if [ -f "$work/center.log" ]; then echo "--- tail of center.log"; tail -n 20 "$work/center.log"; fi
  exit 1
}
# Takes the stand-in systemctl and the fake /run/systemd/system away again.
unstub() {
  [ -n "$stub" ] || return 0
  rm -f /usr/bin/systemctl
  if [ -n "$real_systemctl" ]; then mv "$real_systemctl" /usr/bin/systemctl; fi
  rmdir /run/systemd/system 2>/dev/null || true
  if [ -n "$made_run_systemd" ]; then rmdir /run/systemd 2>/dev/null || true; fi
  stub=""
}
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
  for p in $agent_pid $center_pid; do kill "$p" 2>/dev/null || true; done
  unstub
  rm -rf "$work" /etc/cmt-victim-conf /etc/cmt-victim-id /etc/cmt-victim-dir
  rm -f /usr/local/bin/cloudme-test-agent /etc/systemd/system/cloudme-test.service
}
trap cleanup EXIT
step() { echo "ok   ($distro) $*"; }

[ "$(uname -m)" = x86_64 ] || fail "this test installs the amd64 packages and needs an x86_64 container"
[ -x "$fc" ] || fail "no $fc (make tools)"
for c in setpriv getent; do command -v "$c" >/dev/null || fail "$c is not installed in the image"; done
case "$distro" in
  debian) pkgf="$dist/pkg/deb/cloudme-test-agent_${pver}_amd64.deb" ;;
  almalinux) pkgf="$dist/pkg/rpm/cloudme-test-agent-${pver}-1.x86_64.rpm" ;;
esac
[ -f "$pkgf" ] || fail "no package $pkgf (make linux-pkg)"

same() { [ "$(cksum <"$1")" = "$(cksum <"$2")" ]; }   # cmp and diff are not in every image
scripts=/src/agent/packaging/linux/scripts

install_pkg() { # install, or upgrade an installed package in place
  case "$distro" in
    debian) dpkg -i "$pkgf" >"$work/install.log" 2>&1 ;;
    almalinux) rpm -U --replacepkgs "$pkgf" >"$work/install.log" 2>&1 ;;
  esac || { cat "$work/install.log"; fail "installing $pkgf"; }
}
remove_pkg() {
  case "$distro" in
    debian) dpkg --remove cloudme-test-agent >"$work/remove.log" 2>&1 ;;
    almalinux) rpm -e cloudme-test-agent >"$work/remove.log" 2>&1 ;;
  esac || { cat "$work/remove.log"; fail "removing the package"; }
}
assert_gone() {
  for p in /etc/cloudme-test /var/lib/cloudme-test /run/cloudme-test /usr/bin/cloudme-test-agent "$unit" \
           /usr/share/doc/cloudme-test-agent /usr/share/cloudme-test-agent; do
    [ ! -e "$p" ] || fail "$p left after uninstall"
  done
  ! id cloudme-test >/dev/null 2>&1 || fail "user left after uninstall"
  ! getent group cloudme-test >/dev/null || fail "group left after uninstall"
  case "$distro" in
    debian) # dpkg keeps a package with a postrm in state "rc" until it is purged; nothing else
      s="$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>/dev/null || true)"
      case "$s" in ""|?n*|rc*) ;; *) fail "dpkg state after removal: '$s'" ;; esac ;;
    almalinux) ! rpm -q cloudme-test-agent >/dev/null 2>&1 || fail "rpm still lists the package" ;;
  esac
}
# The agent runs as the unit says: user, bounding and ambient capability, no new
# privileges, clean environment (no CMT_LAUNCHED or anything else inherited).
# Every link of the chain execs the next, so $! of a background start is the agent.
agent_env=(env -i PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin HOME=/var/lib/cloudme-test
  USER=cloudme-test LOGNAME=cloudme-test
  setpriv --reuid cloudme-test --regid cloudme-test --init-groups --no-new-privs
    --inh-caps +net_raw --ambient-caps +net_raw --bounding-set '-all,+net_raw')
as_agent() { "${agent_env[@]}" "$@"; }

# --- the fake center, on loopback ------------------------------------------------
: >"$work/center.log" # there before serve is: it is read at once below
"$fc" serve -listen 127.0.0.1:0 -public-host 127.0.0.1 -control 127.0.0.1:0 -ca-out "$work/ca.pem" \
  -token tok=nLinPkg1 -heartbeat 1 2>"$work/center.log" &
center_pid=$!
center="" control=""
for _ in $(seq 100); do
  line="$(sed -n 's|^cmt-fakecenter: center \(https://[^,]*\), control \(http://.*\)$|\1 \2|p' "$work/center.log")"
  if [ -n "$line" ]; then read -r center control <<<"$line"; break; fi
  kill -0 "$center_pid" 2>/dev/null || fail "cmt-fakecenter exited at start"
  sleep 0.1
done
[ -n "$center" ] && [ -s "$work/ca.pem" ] || fail "cmt-fakecenter did not report that it is ready"
chmod 0644 "$work/ca.pem"
ctl() { "$fc" ctl "$control$1" "${@:2}"; }

# --- the package ------------------------------------------------------------------
case "$distro" in
  debian)
    [ "$(dpkg-deb -f "$pkgf" Package)" = cloudme-test-agent ] || fail "deb Package: $(dpkg-deb -f "$pkgf" Package)"
    [ "$(dpkg-deb -f "$pkgf" Version)" = "$pver" ] || fail "deb Version: $(dpkg-deb -f "$pkgf" Version)"
    [ "$(dpkg-deb -f "$pkgf" Maintainer)" = "Cloud.me Test <support@cloud.me>" ] || fail "deb Maintainer: $(dpkg-deb -f "$pkgf" Maintainer)"
    [ "$(dpkg-deb -f "$pkgf" Recommends)" = ca-certificates ] || fail "deb Recommends: $(dpkg-deb -f "$pkgf" Recommends)"
    ;;
  almalinux)
    [ "$(rpm -qp --qf '%{NAME} %{VERSION}-%{RELEASE}.%{ARCH}' "$pkgf")" = "cloudme-test-agent $pver-1.x86_64" ] \
      || fail "rpm name-version: $(rpm -qp --qf '%{NAME} %{VERSION}-%{RELEASE}.%{ARCH}' "$pkgf")"
    [ "$(rpm -qp --qf '%{PACKAGER}' "$pkgf")" = "Cloud.me Test <support@cloud.me>" ] || fail "rpm Packager: $(rpm -qp --qf '%{PACKAGER}' "$pkgf")"
    [ "$(rpm -qp --recommends "$pkgf" | sed 's/ .*//')" = ca-certificates ] || fail "rpm Recommends: $(rpm -qp --recommends "$pkgf")"
    ;;
esac
# The default settings are not a conffile (see nfpm.yaml): the package manager must not
# track /etc/cloudme-test/agent.conf.
case "$distro" in
  debian) ! dpkg-deb -I "$pkgf" conffiles >/dev/null 2>&1 || fail "the deb has conffiles" ;;
  almalinux) ! rpm -qpc "$pkgf" | grep -qv '^(contains no files)' || fail "the rpm has config files: $(rpm -qpc "$pkgf")" ;;
esac
case "$distro" in
  debian) dpkg-deb -c "$pkgf" | sed 's/^/       /' ;;
  almalinux) rpm -qplv "$pkgf" | sed 's/^/       /' ;;
esac
# The maintainer scripts in the package are the ones in the tree (the tests below also run those directly).
case "$distro" in
  debian)
    dpkg-deb -e "$pkgf" "$work/ctl"
    for m in preinst:preinstall postinst:postinstall prerm:preremove postrm:postremove; do
      same "$work/ctl/${m%%:*}" "$scripts/${m##*:}.sh" || fail "the deb's ${m%%:*} is not ${m##*:}.sh"
    done ;;
  almalinux)
    for m in PREIN:preinstall POSTIN:postinstall PREUN:preremove POSTUN:postremove; do
      [ "$(rpm -qp --qf "%{${m%%:*}}" "$pkgf")" = "$(cat "$scripts/${m##*:}.sh")" ] || fail "the rpm's ${m%%:*} is not ${m##*:}.sh"
    done ;;
esac
step "package metadata"

# --- a script installation on the machine: the package is not installed over it --------------
# install.sh puts the program in /usr/local/bin and the unit in /etc/systemd/system, with the
# same user and directories as the package; removing a package installed over it would delete
# that installation's identity and user. Either file is enough for the refusal.
try_install() {
  case "$distro" in
    debian) dpkg -i "$pkgf" ;;
    almalinux) rpm -U "$pkgf" ;;
  esac >"$work/refused.log" 2>&1
}
for planted in /usr/local/bin/cloudme-test-agent /etc/systemd/system/cloudme-test.service; do
  mkdir -p "${planted%/*}"; echo script-install >"$planted"
  if try_install; then fail "the package was installed over a script installation ($planted): $(cat "$work/refused.log")"; fi
  grep -q 'from the install script' "$work/refused.log" || fail "the refusal does not say why: $(cat "$work/refused.log")"
  grep -qF 'install.sh | sudo sh -s -- --uninstall' "$work/refused.log" || fail "the refusal does not say how to remove the script installation: $(cat "$work/refused.log")"
  [ "$(cat "$planted")" = script-install ] || fail "the refused install changed $planted"
  for p in /usr/bin/cloudme-test-agent "$unit" /etc/cloudme-test /usr/share/cloudme-test-agent; do
    [ ! -e "$p" ] || fail "$p exists after the refused install"
  done
  ! id cloudme-test >/dev/null 2>&1 || fail "the refused install created the user"
  case "$distro" in
    debian) s="$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>/dev/null || true)"
      case "$s" in ""|?n*) ;; *) fail "dpkg state after the refused install: '$s'" ;; esac ;;
    almalinux) ! rpm -q cloudme-test-agent >/dev/null 2>&1 || fail "rpm lists the refused package" ;;
  esac
  rm -f "$planted"
done
step "a first install is refused while a script installation is there (its program or its unit); nothing installed"

install_pkg
id cloudme-test >/dev/null || fail "user cloudme-test missing"
[ "$(id -u cloudme-test)" -lt 1000 ] || fail "cloudme-test is not a system user (uid $(id -u cloudme-test))"
case "$(getent passwd cloudme-test | cut -d: -f7)" in */nologin|*/false) ;; *) fail "cloudme-test has a login shell" ;; esac
[ "$(stat -c '%U %G %a' /etc/cloudme-test)" = "root cloudme-test 750" ] || fail "config dir: $(stat -c '%U %G %a' /etc/cloudme-test)"
[ "$(stat -c '%U %G %a' /etc/cloudme-test/agent.conf)" = "root cloudme-test 640" ] || fail "agent.conf: $(stat -c '%U %G %a' /etc/cloudme-test/agent.conf)"
[ -x /usr/bin/cloudme-test-agent ] || fail "binary missing"
/usr/bin/cloudme-test-agent --version | grep -qxF "$ver" || fail "--version does not print $ver: $(/usr/bin/cloudme-test-agent --version)"
step "installed: user, config dir root:cloudme-test 0750, agent.conf 0640, binary $ver"

# What is installed is what is in the tree.
same "$unit" /src/agent/packaging/linux/cloudme-test.service || fail "the installed unit differs from agent/packaging/linux/cloudme-test.service"
same /usr/share/cloudme-test-agent/agent.conf /src/agent/packaging/linux/agent.conf || fail "the default settings differ from agent/packaging/linux/agent.conf"
for f in LICENSE NOTICE THIRD_PARTY_NOTICES; do
  same "/usr/share/doc/cloudme-test-agent/$f" "/src/agent/$f" || fail "/usr/share/doc/cloudme-test-agent/$f is not agent/$f"
done
# The unit: the sandbox the package promises, and what the agent expects of its
# process manager (any exit restarts it, 75 included; no start-rate limit; the
# agent sets CMT_LAUNCHED itself; its bin dir sits under StateDirectory, which is
# not noexec; stderr stays open). Comments do not count: only the directives.
grep -v '^[[:space:]]*#' "$unit" >"$work/unit.directives"
for want in '^User=cloudme-test$' '^Group=cloudme-test$' '^AmbientCapabilities=CAP_NET_RAW$' \
            '^CapabilityBoundingSet=CAP_NET_RAW$' '^NoNewPrivileges=yes$' \
            '^ExecStart=/usr/bin/cloudme-test-agent run --platform linux$' '^Restart=always$' \
            '^StartLimitIntervalSec=0$' '^StateDirectory=cloudme-test$' '^RuntimeDirectory=cloudme-test$' \
            '^ProtectSystem=strict$'; do
  grep -q "$want" "$work/unit.directives" || fail "unit lacks $want"
done
# Nothing outside StateDirectory= and RuntimeDirectory= is writable for the agent: no ReadWritePaths.
for unwanted in 'CMT_LAUNCHED' '^Environment' '^PassEnvironment' '^RestartPreventExitStatus' '^SuccessExitStatus' '^ReadWritePaths' \
                '^NoExecPaths' '^MemoryDenyWriteExecute' '^TemporaryFileSystem' '^StandardError=(null|close)' \
                '^StandardOutput=(null|close)'; do
  ! grep -Eq "$unwanted" "$work/unit.directives" || fail "unit has $unwanted"
done
step "unit file"

# --- run it the way systemd does -----------------------------------------------------
# What StateDirectory= and RuntimeDirectory= give the unit.
install -d -o cloudme-test -g cloudme-test -m 0700 /var/lib/cloudme-test
install -d -o cloudme-test -g cloudme-test -m 0755 /run/cloudme-test
cat >> /etc/cloudme-test/agent.conf <<EOF
CMT_TOKEN=tok
CMT_CENTER=$center
CMT_FALLBACK_URL=wss://${center#https://}/v1/ws
CMT_EXTRA_CA=$work/ca.pem
CMT_LOG_LEVEL=debug
EOF
cmd="$(sed -n 's/^ExecStart=//p' "$unit")"
# shellcheck disable=SC2086 # cmd is the unit's ExecStart word list
"${agent_env[@]}" $cmd >"$work/agent.log" 2>&1 &
agent_pid=$!
# raw_socket in hello proves that CAP_NET_RAW reached the agent (caps.Detect).
out="$(ctl "/wait?node=nLinPkg1&version=$ver&arch=amd64&platform=linux&cap=raw_socket&timeout=60")" \
  || fail "no session with raw_socket: $out"
st="/proc/$agent_pid/status"
uid="$(id -u cloudme-test)"; gid="$(id -g cloudme-test)"
[ "$(awk '/^Uid:/ {print $2 " " $3 " " $4 " " $5}' "$st")" = "$uid $uid $uid $uid" ] || fail "agent not running as cloudme-test: $(grep '^Uid:' "$st")"
[ "$(awk '/^Gid:/ {print $2 " " $3 " " $4 " " $5}' "$st")" = "$gid $gid $gid $gid" ] || fail "agent group: $(grep '^Gid:' "$st")"
for c in CapEff CapPrm CapBnd CapAmb; do
  [ "$(awk -v c="$c:" '$1 == c {print $2}' "$st")" = 0000000000002000 ] || fail "$c: $(grep "^$c:" "$st") (want only CAP_NET_RAW, 0x2000)"
done
grep -q '^NoNewPrivs:[[:space:]]*1$' "$st" || fail "$(grep NoNewPrivs "$st")"
step "session with raw_socket; uid/gid cloudme-test, only CAP_NET_RAW (CapEff 2000), no new privileges"

[ "$(stat -c '%U %a' /var/lib/cloudme-test/identity.json)" = "cloudme-test 600" ] || fail "identity.json: $(stat -c '%U %a' /var/lib/cloudme-test/identity.json 2>&1)"
[ ! -e /etc/cloudme-test/identity.json ] || fail "identity.json was written into /etc/cloudme-test"
as_agent /usr/bin/cloudme-test-agent status --platform linux >"$work/status.json" || fail "status exited $? while connected: $(cat "$work/status.json")"
grep -q '"connected": true' "$work/status.json" || fail "status: $(cat "$work/status.json")"
kill -TERM "$agent_pid"
rc=0; wait "$agent_pid" || rc=$?
agent_pid=""
[ "$rc" = 0 ] || fail "the agent exited with $rc after SIGTERM, want 0"
rc=0; as_agent /usr/bin/cloudme-test-agent status --platform linux >"$work/status.json" || rc=$?
{ [ "$rc" = 3 ] && grep -q '"phase": "stopped"' "$work/status.json"; } || fail "status after stop: exit $rc: $(cat "$work/status.json")"
# Everything the agent wrote lies in the directories the unit makes writable.
stray="$(find / \( -path /proc -o -path /sys -o -path /dev \) -prune -o -user cloudme-test -print \
  | grep -Ev '^(/var/lib/cloudme-test|/run/cloudme-test|/tmp)(/|$)' || true)"
[ -z "$stray" ] || fail "the agent owns files outside /var/lib/cloudme-test and /run/cloudme-test: $stray"
# It reads its settings and can change none of them.
as_agent cat /etc/cloudme-test/agent.conf >/dev/null || fail "the agent cannot read agent.conf"
for how in "touch /etc/cloudme-test/new" "rm -f /etc/cloudme-test/agent.conf" "ln -s /etc/passwd /etc/cloudme-test/link" \
           "sh -c 'echo CMT_TRAFFIC_DAY_MB=0 >>/etc/cloudme-test/agent.conf'"; do
  if as_agent sh -c "$how" 2>/dev/null; then fail "the agent could change its settings directory: $how"; fi
done
step "SIGTERM exits 0, status 0/3, identity.json 0600 in /var/lib, nothing written outside the unit's writable paths, settings read-only for the agent"

# --- upgrade in place keeps the owner's data --------------------------------------------------
id_before="$(cksum </var/lib/cloudme-test/identity.json)"; conf_before="$(cksum </etc/cloudme-test/agent.conf)"
install_pkg
[ "$(cksum </var/lib/cloudme-test/identity.json)" = "$id_before" ] || fail "identity.json changed by the upgrade"
[ "$(cksum </etc/cloudme-test/agent.conf)" = "$conf_before" ] || fail "agent.conf changed by the upgrade"
[ "$(stat -c '%U %a' /var/lib/cloudme-test/identity.json)" = "cloudme-test 600" ] || fail "identity.json after the upgrade: $(stat -c '%U %a' /var/lib/cloudme-test/identity.json)"
[ "$(stat -c '%U %G %a' /etc/cloudme-test/agent.conf)" = "root cloudme-test 640" ] || fail "agent.conf after the upgrade: $(stat -c '%U %G %a' /etc/cloudme-test/agent.conf)"
id cloudme-test >/dev/null || fail "user gone after the upgrade"
step "upgrade in place keeps identity.json and agent.conf"
# Only a first install is refused when a file of a script installation is there; an upgrade is not.
mkdir -p /usr/local/bin; echo stray >/usr/local/bin/cloudme-test-agent
install_pkg
rm -f /usr/local/bin/cloudme-test-agent
step "an upgrade is not refused when /usr/local/bin/cloudme-test-agent is there"

# --- links must not steer root ------------------------------------------------------------------
# The agent owns /var/lib/cloudme-test and can put links there; in /etc/cloudme-test only root
# can (an owner's mistake). The package scripts run as root: they must neither chown/chmod
# through such a link nor write through it. The victims are root's files outside the agent's reach.
victim_conf=/etc/cmt-victim-conf; victim_id=/etc/cmt-victim-id; victim_dir=/etc/cmt-victim-dir
printf 'secret\n' >"$victim_conf"; chmod 0600 "$victim_conf"
printf 'other\n' >"$victim_id"; chmod 0644 "$victim_id"
mkdir "$victim_dir"; echo keep >"$victim_dir/keep"
victims() { stat -c '%U:%G:%a' "$victim_conf" "$victim_id" "$victim_dir" "$victim_dir/keep" | tr '\n' ' '; cat "$victim_conf" "$victim_id" "$victim_dir/keep" | tr '\n' ' '; }
victims_before="$(victims)"
as_agent /bin/sh -c "rm -f /var/lib/cloudme-test/identity.json && ln -s $victim_id /var/lib/cloudme-test/identity.json \
  && ln -s $victim_dir /var/lib/cloudme-test/linkdir" || fail "could not plant the links as the agent"
rm -f /etc/cloudme-test/agent.conf && ln -s "$victim_conf" /etc/cloudme-test/agent.conf && ln -s "$victim_dir" /etc/cloudme-test/linkdir
install_pkg
[ "$(victims)" = "$victims_before" ] || fail "the upgrade followed the agent's links: before '$victims_before', after '$(victims)'"
conf=/etc/cloudme-test/agent.conf
{ [ -f "$conf" ] && [ ! -L "$conf" ]; } || fail "agent.conf is still not a regular file after the upgrade: $(ls -ld "$conf")"
[ "$(stat -c '%U %G %a' "$conf")" = "root cloudme-test 640" ] || fail "agent.conf after the upgrade: $(stat -c '%U %G %a' "$conf")"
step "upgrade does not follow links in the agent's or the settings directory; agent.conf is a regular root:cloudme-test 0640 file again"

# A link to a directory that appears in place of agent.conf after postinstall has looked: the
# default settings must then replace the link (mv -T), not be moved into that directory. A
# stand-in for install plants the link right after the default has been staged in /etc.
mkdir -p "$work/shim"
cat >"$work/shim/install" <<EOF
#!/bin/sh
/usr/bin/install "\$@" || exit \$?
for a in "\$@"; do last=\$a; done
if [ "\$last" = /etc/.cloudme-test-agent.conf.new ]; then ln -s $victim_dir /etc/cloudme-test/agent.conf; fi
EOF
chmod 0755 "$work/shim/install"
rm -f "$conf"
PATH="$work/shim:$PATH" sh "$scripts/postinstall.sh" configure 2>"$work/post.err" || fail "postinstall with a link planted during it: $(cat "$work/post.err")"
[ "$(ls -A "$victim_dir")" = keep ] || fail "postinstall moved the default settings into the directory of a link planted in place of agent.conf: $(ls -A "$victim_dir")"
{ [ -f "$conf" ] && [ ! -L "$conf" ]; } || fail "agent.conf is not a regular file after a link was planted during postinstall: $(ls -ld "$conf")"
[ "$(stat -c '%U %G %a' "$conf")" = "root cloudme-test 640" ] || fail "agent.conf after the planted link: $(stat -c '%U %G %a' "$conf")"
same "$conf" /usr/share/cloudme-test-agent/agent.conf || fail "agent.conf is not the default after the planted link"
[ ! -e /etc/.cloudme-test-agent.conf.new ] || fail "the staged default was left in /etc"
[ "$(victims)" = "$victims_before" ] || fail "the planted link changed the victims"
step "a link to a directory planted in place of agent.conf while postinstall runs is replaced, nothing is moved into the directory"

# A symbolic link in place of /etc/cloudme-test (only root can make one) is not configured ...
mv /etc/cloudme-test /etc/cmt-victim-cfg
chown root:root /etc/cmt-victim-cfg; chmod 0755 /etc/cmt-victim-cfg
ln -s /etc/cmt-victim-cfg /etc/cloudme-test
if sh "$scripts/postinstall.sh" >/dev/null 2>"$work/post.err"; then fail "postinstall configured a symbolic link as /etc/cloudme-test"; fi
[ "$(stat -c '%U:%G:%a' /etc/cmt-victim-cfg)" = "root:root:755" ] || fail "postinstall chowned through /etc/cloudme-test: $(stat -c '%U:%G:%a' /etc/cmt-victim-cfg)"
grep -q 'symbolic link' "$work/post.err" || fail "postinstall refused without saying why: $(cat "$work/post.err")"
step "postinstall refuses a symbolic link as the config directory"

# --- uninstall deletes everything (a deb is removed, not purged) ------------------------------
# /etc/cloudme-test is still that link: removing the package must remove the link, not what it points to.
remove_pkg
assert_gone
[ "$(victims)" = "$victims_before" ] || fail "the removal followed the agent's links: before '$victims_before', after '$(victims)'"
[ -f /etc/cmt-victim-cfg/agent.conf ] || fail "the removal followed the /etc/cloudme-test link into the directory it points to"
rm -rf "$victim_conf" "$victim_id" "$victim_dir" /etc/cmt-victim-cfg
step "removed: no file, user or group left; links the agent had planted were removed, not followed"

# --- install again from scratch: the default settings file comes back ---------------------------
install_pkg
[ "$(stat -c '%U %G %a' /etc/cloudme-test)" = "root cloudme-test 750" ] || fail "config dir after reinstall: $(stat -c '%U %G %a' /etc/cloudme-test)"
[ "$(stat -c '%U %G %a' /etc/cloudme-test/agent.conf)" = "root cloudme-test 640" ] || fail "agent.conf after reinstall: $(stat -c '%U %G %a' /etc/cloudme-test/agent.conf 2>&1)"
! grep -q '^CMT_TOKEN=' /etc/cloudme-test/agent.conf || fail "the reinstalled agent.conf is not the default one"
remove_pkg
assert_gone
if [ "$distro" = debian ]; then
  # The package is now removed, not purged (state rc), and dpkg has not forgotten it. Purging
  # it deletes nothing: remove has deleted everything of the package already, so what is on the
  # machine now is not the package's. A script install of the same agent (install.sh) can be
  # there, with the same user and directories; purge must leave it alone.
  [ "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>/dev/null)" = "rc " ] \
    || fail "dpkg state after remove: '$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>&1)', want rc"
  groupadd --system cloudme-test
  useradd --system --gid cloudme-test --home-dir /var/lib/cloudme-test --no-create-home --shell /usr/sbin/nologin cloudme-test
  install -d -o root -g cloudme-test -m 0750 /etc/cloudme-test
  install -d -o cloudme-test -g cloudme-test -m 0700 /var/lib/cloudme-test
  echo other-install >/etc/cloudme-test/agent.conf
  echo other-install >/var/lib/cloudme-test/identity.json
  dpkg --purge cloudme-test-agent >"$work/purge.log" 2>&1 || { cat "$work/purge.log"; fail "dpkg --purge after remove"; }
  { [ "$(cat /var/lib/cloudme-test/identity.json)" = other-install ] && [ "$(cat /etc/cloudme-test/agent.conf)" = other-install ] \
      && id cloudme-test >/dev/null && getent group cloudme-test >/dev/null; } \
    || fail "dpkg --purge after remove deleted what is not the package's: $(cat "$work/purge.log")"
  [ -z "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>/dev/null)" ] \
    || fail "dpkg still knows the package after purge: $(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent)"
  rm -rf /etc/cloudme-test /var/lib/cloudme-test
  userdel cloudme-test
  if getent group cloudme-test >/dev/null; then groupdel cloudme-test; fi
  assert_gone
  # Purging an installed package: dpkg runs remove first, so everything is deleted all the same.
  install_pkg
  dpkg --purge cloudme-test-agent >"$work/purge.log" 2>&1 || { cat "$work/purge.log"; fail "dpkg --purge of an installed package"; }
  assert_gone
  [ -z "$(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent 2>/dev/null)" ] \
    || fail "dpkg still knows the package after purging it: $(dpkg-query -W -f='${db:Status-Abbrev}' cloudme-test-agent)"
fi
step "reinstall after removal, removed again; deb: purge after remove deletes nothing, purge of an installed package deletes everything"

# --- the systemd branch of the maintainer scripts ----------------------------------------------
# With /run/systemd/system present they call systemctl. The stand-in only records the calls.
# (A real systemctl, if the image has one, is put aside meanwhile.)
[ ! -e /run/systemd/system ] || fail "this container runs systemd"
stub=1
if [ -e /usr/bin/systemctl ]; then real_systemctl="$work/systemctl.real"; mv /usr/bin/systemctl "$real_systemctl"; fi
if [ ! -d /run/systemd ]; then made_run_systemd=1; fi
# fail-daemon-reload: daemon-reload fails (a systemd that is busy or half shut down)
# shellcheck disable=SC2016  # the text of the stand-in script
printf '#!/bin/sh\necho "$*" >>%s\nif [ "$1" = daemon-reload ] && [ -e %s ]; then exit 1; fi\nexit 0\n' "$work/systemctl.log" "$work/fail-daemon-reload" >/usr/bin/systemctl
chmod 0755 /usr/bin/systemctl
mkdir -p /run/systemd/system
# calls <the calls of the maintainer scripts, one per line, in order>. The rpm file
# triggers of an image's own systemd (daemon-reload, reload-or-restart --marked)
# come after them and are not looked at.
calls() {
  got="$(head -n "$(printf '%s\n' "$1" | wc -l)" "$work/systemctl.log")"
  [ "$got" = "$1" ] || fail "systemctl calls: $(tr '\n' ';' <"$work/systemctl.log"), want $(printf '%s' "$1" | tr '\n' ';')"
}
: >"$work/systemctl.log"
install_pkg
calls "daemon-reload
enable cloudme-test.service
restart cloudme-test.service"
: >"$work/systemctl.log"
install_pkg   # an upgrade: reload and restart, never disable
! grep -q '^disable' "$work/systemctl.log" || fail "the upgrade disabled the service"
calls "daemon-reload
enable cloudme-test.service
restart cloudme-test.service"
# A failing daemon-reload must not fail the configuration of the package (set -e): the
# service is still enabled and restarted.
: >"$work/systemctl.log"; : >"$work/fail-daemon-reload"
rc=0; sh "$scripts/postinstall.sh" configure >"$work/post.out" 2>&1 || rc=$?
rm -f "$work/fail-daemon-reload"
[ "$rc" = 0 ] || fail "postinstall exited $rc when systemctl daemon-reload failed: $(cat "$work/post.out")"
calls "daemon-reload
enable cloudme-test.service
restart cloudme-test.service"
: >"$work/systemctl.log"
# Only a real removal (deb: remove; rpm: 0, the last instance going) stops the service and
# deletes the data. Every other argument is a no-op: an upgrade, an abort, an rpm with two
# instances installed (it passes the number left, here 2 or more) and a deb purge (remove
# has deleted everything before dpkg gets to it, and what is there afterwards is not the
# package's).
install -d -o cloudme-test -g cloudme-test -m 0700 /var/lib/cloudme-test
: >/var/lib/cloudme-test/state-marker
for a in 1 2 3 upgrade deconfigure failed-upgrade abort-install abort-upgrade disappear purge nonsense ""; do
  : >"$work/systemctl.log"
  sh "$scripts/preremove.sh" "$a"
  sh "$scripts/postremove.sh" "$a"
  [ ! -s "$work/systemctl.log" ] || fail "the removal scripts called systemctl for '$a': $(cat "$work/systemctl.log")"
  { [ -f /etc/cloudme-test/agent.conf ] && [ -f /var/lib/cloudme-test/state-marker ] && id cloudme-test >/dev/null; } \
    || fail "the removal scripts with '$a' deleted data or the user"
done
: >"$work/systemctl.log"
sh "$scripts/preremove.sh"; sh "$scripts/postremove.sh"   # no argument at all
[ ! -s "$work/systemctl.log" ] && [ -f /etc/cloudme-test/agent.conf ] || fail "the removal scripts without an argument did something"
: >"$work/systemctl.log"
remove_pkg
calls "disable --now cloudme-test.service
daemon-reload"
assert_gone
unstub
[ ! -e /run/systemd/system ] || fail "the fake /run/systemd/system is still there"
step "with systemd: install enables and starts, upgrade restarts, removal disables, stops and reloads"

[ "$(ctl /violations)" = "[]" ] || fail "contract violations: $(ctl /violations)"
kill -TERM "$center_pid"
rc=0; wait "$center_pid" || rc=$?
center_pid=""
[ "$rc" = 0 ] || fail "cmt-fakecenter exited with $rc (contract violation?)"
echo "in-linux-pkg ($distro): OK"
