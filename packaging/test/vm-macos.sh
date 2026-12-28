#!/usr/bin/env bash
# The macOS installer on a real macOS: a throwaway virtual machine on an Apple silicon Mac.
# Not part of CI (its hosts run Linux); run it by hand on the Mac that has the machine.
#
# Usage: vm-macos.sh <vmctl> <machine> <dist>
#   vmctl    a program that runs a command in the machine as an administrator who may use sudo
#            without a password: vmctl ssh MACHINE COMMAND, vmctl put MACHINE FILE... DEST
#   dist     dl/agent/<version>/cloudme-test-agent-<version>-macos-arm64 (cmt_testkey builds of
#            v0.1.0, v0.2.0 and v0.3.0), dl/agent/stable-macos.txt of v0.1.0,
#            dl/macos/install.sh, test-keys/release.key and tools/cmt-fakecenter for this Mac
# The fake center runs on this Mac, on its address in the machine's network, so that it
# outlives a restart of the machine.
#
# What is checked: the published command (curl | sudo sh) installs and connects; the program
# runs as _cloudmetest and never as root; the modes; a second run keeps the identity; the real
# line on and off; wrong settings; an
# upgrade the agent makes itself; an upgrade whose signature is for another platform is
# refused; a version the center turns away goes back by itself, and one it takes back too; a
# killed agent comes back; a restart of the machine; the network away and back; an account that
# was deleted by hand and a start as root; the uninstall,
# with a search of the whole disk for what is left; a new install after it.
set -euo pipefail
[ $# = 3 ] || { echo "usage: vm-macos.sh <vmctl> <machine> <dist>" >&2; exit 2; }
vmctl="$1"; vm="$2"; dist="$(cd "$3" && pwd)"
: "${CMT_SCHEMA_DIR:?set CMT_SCHEMA_DIR to agent/proto/schema}"
t1=v0.1.0; t2=v0.2.0; t3=v0.3.0
fc="$dist/tools/cmt-fakecenter"
acc=_cloudmetest; label=me.cloud.test-agent; pre=/Library/cloudme-test
state=/private/var/db/cloudme-test; logs=/private/var/log/cloudme-test
work="$(mktemp -d)"; cpid=""; steps=0
r() { "$vmctl" ssh "$vm" "$@"; }
fail() {
  echo "FAIL $*"
  echo "--- agent.log"; r "sudo tail -n 30 $logs/agent.log" 2>/dev/null || true
  echo "--- service"; r "sudo launchctl print system/$label 2>&1 | grep -E 'state|pid|last exit|runs' " 2>/dev/null || true
  tail -n 10 "$work/center.log" 2>/dev/null || true
  exit 1
}
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() { if [ -n "$cpid" ]; then kill "$cpid" 2>/dev/null || true; fi; rm -rf "$work"; }
trap cleanup EXIT
trap 'echo "FAIL line $LINENO: $BASH_COMMAND"' ERR
step() { steps=$((steps + 1)); echo "ok $steps  $*"; }

# shellcheck disable=SC2016  # expanded in the machine
echo "machine: $(r 'echo macOS $(sw_vers -productVersion) $(sw_vers -buildVersion) $(uname -m), $(csrutil status)')"
host="$(r "route -n get default | awk '\$1 == \"gateway:\" { print \$2 }'")"
"$fc" serve -listen "$host:0" -public-host "$host" -control 127.0.0.1:0 -ca-out "$work/ca.pem" -dl "$dist/dl" \
  -release-key "$dist/test-keys/release.key" -heartbeat 2 -token tok=nVm1 -token tok2=nVm2 -token tok3=nVm3 2>"$work/center.log" &
cpid=$!
line=""
for _ in $(seq 100); do
  line="$(sed -n 's|^cmt-fakecenter: center \(https://[^,]*\), control \(http://.*\)$|\1 \2|p' "$work/center.log")"
  [ -z "$line" ] || break
  kill -0 "$cpid" 2>/dev/null || fail "cmt-fakecenter exited at start"
  sleep 0.1
done
url="${line%% *}"; control="${line#* }"
[ -n "$url" ] || fail "cmt-fakecenter did not start"
ctl() { "$fc" ctl "$control$1" "${@:2}"; }
wait_node() { ctl "/wait?node=$1&version=$2&platform=macos&timeout=${3:-60}" >/dev/null; }
offer() { # <node> <version> <platform>
  ctl /offer "{\"node_id\":\"$1\",\"file\":\"agent/$2/cloudme-test-agent-$2-macos-arm64\",\"platform\":\"$3\",\"arch\":\"arm64\"}" >/dev/null
}
"$vmctl" put "$vm" "$work/ca.pem" test-ca.pem
# The command as published, with the center and CA of this test.
inst() { # prints what it said, and its exit status when that is not 0
  local rc=0
  r "curl -fsSL --cacert test-ca.pem $url/dl/macos/install.sh | sudo sh -s -- $* --base-url $url --extra-ca test-ca.pem; s=\$?; [ \$s = 0 ] || echo \"install.sh: exit status \$s\"; exit \$s" </dev/null 2>&1 || rc=$?
  [ "$rc" = 0 ] || echo "ssh: exit status $rc"
  return "$rc"
}
uninst() { r "curl -fsSL --cacert test-ca.pem $url/dl/macos/install.sh | sudo sh -s -- --uninstall" </dev/null 2>&1; }
agent_pid() { r "pgrep -U $acc -f 'cloudme-test-agent.* run '" || true; }
identity() { r "sudo shasum -a 256 $state/identity.json" | cut -d' ' -f1; }
# What the disk holds, without what macOS itself writes all the time.
disk() {
  # find ends with 1 when a file goes away while it looks
  r "sudo find -x /System/Volumes/Data \\( -path '*/com.apple.*' -o -path '*/.Spotlight-V100' -o -path '*/.fseventsd' -o -path '/System/Volumes/Data/private/var/db/uuidtext' \
     -o -path '/System/Volumes/Data/private/var/db/diagnostics' -o -path '*/Biome' \\) -prune -o -print 2>/dev/null; true" | LC_ALL=C sort
}

r "sudo launchctl print system/$label" >/dev/null 2>&1 && fail "the machine has an agent already"
disk >"$work/disk.before"
[ "$(wc -l <"$work/disk.before")" -gt 10000 ] || fail "the list of the disk is too short (Full Disk Access for ssh is needed)"

out="$(inst --token tok)" || fail "install: $out"
printf '%s\n' "$out"
grep -q "connected as node nVm1" <<<"$out" || fail "the install did not connect"
wait_node nVm1 "$t1" 30 || fail "no session of $t1"
[ "$(r "ps -axo user=,command= | grep '[c]loudme-test-agent.* run ' | awk '{print \$1}' | sort -u")" = "$acc" ] || fail "the agent does not run as $acc only"
uid="$(r "id -u $acc")"; { [ "$uid" -ge 450 ] && [ "$uid" -le 499 ]; } || fail "uid $uid"
modes="$(r "sudo stat -f '%Su:%Sg %OLp %N' $pre $pre/bin $pre/bin/cloudme-test-agent $pre/etc $pre/etc/agent.conf $pre/run $state $state/identity.json $logs /Library/LaunchDaemons/$label.plist")"
diff <(printf '%s\n' "$modes") - <<EOT || fail "owners and modes"
root:wheel 755 $pre
root:wheel 755 $pre/bin
root:wheel 755 $pre/bin/cloudme-test-agent
root:$acc 750 $pre/etc
root:$acc 640 $pre/etc/agent.conf
$acc:$acc 755 $pre/run
$acc:$acc 700 $state
$acc:$acc 600 $state/identity.json
$acc:$acc 755 $logs
root:wheel 644 /Library/LaunchDaemons/$label.plist
EOT
! r "sudo grep -E '^[[:space:]]*CMT_TOKEN' $pre/etc/agent.conf" || fail "the token is left"
r "$pre/bin/cloudme-test-agent status" | grep -q '"connected": true' || fail "status without sudo"
q="$(r "sudo xattr -lr $pre $state /Library/LaunchDaemons/$label.plist" || true)"
! grep -q com.apple.quarantine <<<"$q" || fail "a quarantine flag: $q"
step "install with the published command: connected, runs as $acc (uid $uid), modes, token gone, no quarantine flag; status works without sudo"

id1="$(identity)"
r "echo CMT_MAX_CONCURRENCY=3 | sudo tee -a $pre/etc/agent.conf" >/dev/null
r "sudo pmset -c sleep 10"
power="$(r "pmset -g custom")"
out="$(inst)" || fail "second run: $out"
powerafter="$(r "pmset -g custom")"
r "sudo pmset -c sleep 0"
grep -q "connected as node nVm1" <<<"$out" || fail "second run: $out"
{ [ "$(identity)" = "$id1" ] && r "sudo grep -qx CMT_MAX_CONCURRENCY=3 $pre/etc/agent.conf"; } || fail "the second run lost the identity or a setting"
[ "$power" = "$powerafter" ] || fail "the installer changed the power settings"
grep -q "goes to sleep after 10 min" <<<"$out" || fail "no word about sleep: $out"
[ "$(grep -c '^ sleep  *10' <<<"$power")" = 1 ] || fail "the machine does not take the sleep setting: $power"
step "second run: same identity, the owner's setting kept; it names the sleep setting and does not change it"

# The real line, without a VPN on this machine: on, kept, off.
line_is() { r "$pre/bin/cloudme-test-agent status" | sed -n 's/^ *"real_line": "\(.*\)",*$/\1/p'; }
[ -z "$(line_is)" ] || fail "status names a real line that nobody asked for"
out="$(inst --real-line)" || fail "--real-line: $out"
{ grep -q "connected as node nVm1" <<<"$out" && grep -q "real line: on; turn it off" <<<"$out" && [ "$(line_is)" = en0 ]; } || fail "--real-line: '$(line_is)', $out"
out="$(inst)" || fail "a run without the option: $out"
{ grep -qx "cloudme-test: real line: on, as before; turn it off with --no-real-line" <<<"$out" && [ "$(line_is)" = en0 ]; } || fail "the real line was not kept: $out"
out="$(inst --no-real-line)" || fail "--no-real-line: $out"
{ grep -q "real line: off; " <<<"$out" && [ -z "$(line_is)" ] && [ "$(identity)" = "$id1" ] && r "sudo grep -qx CMT_MAX_CONCURRENCY=3 $pre/etc/agent.conf"; } || fail "--no-real-line: '$(line_is)', $out"
# Settings that can not be used: said at once, and the agent notices the correction by itself.
r "echo CMT_CHANNEL=nonsense | sudo tee -a $pre/etc/agent.conf" >/dev/null
if out="$(inst)"; then fail "settings that can not be used: $out"; fi
grep -q "cannot use its settings: .*CMT_CHANNEL" <<<"$out" || fail "settings that can not be used: $out"
r "sudo sed -i '' '/^CMT_CHANNEL=/d' $pre/etc/agent.conf"; sleep 5; wait_node nVm1 "$t1" 60 || fail "not connected after the settings were corrected"
step "the real line: on (en0), kept by a run without the option, off; wrong settings are named and their correction is noticed"

# The test builds let downloads from the addresses of this file through.
r "echo $host | sudo tee $pre/etc/test-allow-downloads" >/dev/null
offer nVm1 "$t2" linux || fail "offer with another platform's signature"
sleep 15
{ r "sudo test ! -e $state/bin/cloudme-test-agent-$t2" && wait_node nVm1 "$t1" 30; } || fail "an upgrade signed for another platform was taken"
r "sudo grep -i signature $logs/agent.log | tail -n 1" | grep -q . || fail "the log does not name the signature"
step "an upgrade whose signature does not fit is refused: still $t1"

ctl /reject-version "{\"version\":\"$t3\",\"on\":true}" >/dev/null
offer nVm1 "$t3" macos || fail "offer $t3"
for _ in $(seq 20); do sleep 2; if r "pgrep -U $acc -f 'agent-$t3 run '" >/dev/null; then break; fi; done
r "pgrep -U $acc -f 'agent-$t3 run '" >/dev/null || fail "$t3 was never started"
wait_node nVm1 "$t1" 240 || fail "did not go back to $t1 from a version the center turns away"
step "a new version that cannot connect ($t3) goes back to $t1 by itself"
offer nVm1 "$t2" macos || fail "offer $t2"
wait_node nVm1 "$t2" 90 || fail "no session of $t2"
r "pgrep -U $acc -f '^$state/bin/cloudme-test-agent-$t2 run '" >/dev/null || fail "$t2 does not run from $state/bin"
[ "$(identity)" = "$id1" ] || fail "the upgrade changed the identity"
step "upgrade to $t2, made by the agent itself"

ctl /rollback "{\"node_id\":\"nVm1\",\"version\":\"$t1\"}" >/dev/null || fail "rollback order"
wait_node nVm1 "$t1" 90 || fail "did not go back to $t1"
step "taken back to $t1 by the center"

p="$(agent_pid)"; r "sudo kill -9 $p"
sleep 2
wait_node nVm1 "$t1" 60 || fail "did not come back after kill -9"
[ "$(agent_pid)" != "$p" ] || fail "the same process after kill -9"
step "a killed agent comes back"

boot="$(r 'sysctl -n kern.boottime')"
r 'sudo shutdown -r now' >/dev/null 2>&1 || true
for _ in $(seq 60); do sleep 3; b="$(r 'sysctl -n kern.boottime' 2>/dev/null || true)"; if [ -n "$b" ] && [ "$b" != "$boot" ]; then break; fi; done
[ "$b" != "$boot" ] || fail "the machine did not restart"
wait_node nVm1 "$t1" 120 || fail "not connected after a restart"
[ "$(identity)" = "$id1" ] || fail "another identity after the restart"
step "after a restart of the machine: connected again, same identity"

# The interface goes away for 40 seconds and comes back by itself (the command survives the ssh
# session). What counts is a connection made after that, from the agent's own log.
connects() { r "sudo cat $logs/agent.log.1 $logs/agent.log 2>/dev/null | grep -c 'msg=connected'" || true; }
before="$(connects)"
r "sudo sh -c 'nohup sh -c \"sleep 1; ifconfig en0 down; sleep 40; ifconfig en0 up\" >/dev/null 2>&1 &'" || fail "network away"
sleep 41
t0=$SECONDS
for _ in $(seq 60); do if r true >/dev/null 2>&1; then break; fi; sleep 2; done
after="$before"
for _ in $(seq 90); do after="$(connects)"; if [ "${after:-0}" -gt "$before" ]; then break; fi; sleep 2; done
[ "${after:-0}" -gt "$before" ] || fail "no new connection after the network came back"
back=$((SECONDS - t0))
sleep 2
r "$pre/bin/cloudme-test-agent status" | grep -q '"connected": true' || fail "status after the network came back"
step "network away for 40 s and back: connected again $back s after it was back"

# The account was deleted by hand. What lies in its directories may have a second name of a file of
# root's among it (every user can make one): the repair must not give that file away.
rootfile=/private/etc/cmt-test-root-only; third=_cmtthird
lose_account() { # <name of the account that gets the number, or "">
  local n; n="$(r "id -u $acc")"
  r "sudo launchctl bootout system/$label" >/dev/null 2>&1 || true; sleep 3
  r "sudo dscl . -delete /Users/$acc && sudo dscl . -delete /Groups/$acc" || fail "the test could not delete the account"
  if [ -n "$1" ]; then r "sudo dscl . -create /Users/$1 && sudo dscl . -create /Users/$1 UniqueID $n && sudo dscl . -create /Users/$1 PrimaryGroupID 20 && sudo dscl . -create /Users/$1 UserShell /usr/bin/false && sudo dscl . -create /Users/$1 NFSHomeDirectory /var/empty"; fi
  r "echo secret | sudo tee $rootfile >/dev/null; sudo chmod 600 $rootfile; sudo mkdir -p $state/bin; sudo ln $rootfile $state/linked; sudo ln $rootfile $state/bin/linked; sudo ln $rootfile $logs/linked"
}
settled() { # <what>
  [ "$(r "sudo stat -f '%Su:%Sg %OLp' $rootfile")" = "root:wheel 600" ] || fail "$1: a file of root's was given away: $(r "sudo stat -f '%Su:%Sg %OLp' $rootfile")"
  local o; o="$(r "sudo find -x $state $logs $pre/run ! -user $acc 2>/dev/null; sudo find -x $state/bin $state/linked $logs/linked ! -type d 2>/dev/null; true")"
  [ -z "$o" ] || fail "$1: left or not the account's: $o"
  r "sudo rm -f $rootfile"
}
# The repair ends in the moment in which the old directory is out of its place and no new one is there:
# by Ctrl-C it puts the directory back itself, killed outright the next run does. A pause in a copy of
# the installer makes that moment long enough to hit.
awk '{ print } /mv -- "\$STATE_DIR" "\$old"/ { print "echo $$ >/tmp/cut.pid; sleep 4"; n++ } END { exit n != 1 }' "$dist/dl/macos/install.sh" >"$work/cut.sh" || fail "the test did not find the place for the pause"
"$vmctl" put "$vm" "$work/cut.sh" cut.sh
cut_off() { # <signal>: prints what the run said and its exit status
  local p rc=0
  r "sudo rm -f /tmp/cut.pid"
  # In the foreground of a session of its own: what a shell starts in the background ignores Ctrl-C.
  r "sudo sh cut.sh --base-url $url --extra-ca test-ca.pem >cut.out 2>&1" </dev/null & p=$!
  r "for i in \$(seq 120); do [ -s /tmp/cut.pid ] && break; sleep 0.5; done; sudo kill -$1 \$(cat /tmp/cut.pid)" </dev/null
  wait "$p" || rc=$?
  r "cat cut.out"; echo "exit $rc"
}
id1="$(identity)"
lose_account ""
out="$(cut_off INT)"
{ [ "$(identity)" = "$id1" ] && [ "$(r "sudo stat -f '%Su:%Sg %OLp' $state")" = "root:wheel 700" ]; } || fail "Ctrl-C during the repair: the identity is lost: $out"
{ grep -q "the node's identity is kept" <<<"$out" && grep -qx "exit 130" <<<"$out" && [ -z "$(r "sudo find $pre -maxdepth 1 -name '.install.*'")" ]; } || fail "Ctrl-C during the repair: $out"
out="$(cut_off KILL)"
{ ! r "sudo test -e $state" && r "sudo sh -c 'test -f $pre/.install.*/old-state/identity.json'"; } || fail "the test did not cut the repair off: $out"
r "sudo rm -f /tmp/cut.pid cut.sh cut.out"
out="$(inst)" || fail "repair of a lost account: $out"
{ grep -q "connected as node nVm1" <<<"$out" && [ "$(identity)" = "$id1" ]; } || fail "a lost account: not the same node: $out"
settled "a lost account"
lose_account "$third"
if out="$(inst)"; then fail "a key another account could read was used again: $out"; fi
{ grep -q "could read this node's key" <<<"$out" && ! r "id $acc" >/dev/null 2>&1; } || fail "a number that is another account's: $out"
out="$(inst --token tok3)" || fail "a new token after that: $out"
{ grep -q "connected as node nVm3" <<<"$out" && [ "$(identity)" != "$id1" ]; } || fail "a new node after that: $out"
settled "a number of another account"
r "sudo dscl . -delete /Users/$third"
# Files of root's, as a start by hand as root left them with v2.2.0 (later versions refuse that).
id1="$(identity)"
r "sudo launchctl bootout system/$label; sleep 3; sudo find -x $state $logs -type f -exec chown root:wheel {} +"
[ "$(r "sudo stat -f %Su $state/identity.json")" = root ] || fail "the test did not make a key of root's"
out="$(inst)" || fail "repair of files of root's: $out"
{ grep -q "connected as node nVm3" <<<"$out" && [ "$(identity)" = "$id1" ]; } || fail "files of root's: not the same node: $out"
o="$(r "sudo find -x $state $logs ! -user $acc 2>/dev/null; true")"; [ -z "$o" ] || fail "files of root's: not the account's: $o"
uid="$(r "id -u $acc")"
step "a lost account, also when the repair was cut off, and a start by hand as root repaired, same node; no file of root's given away; a key another account could read is not used again"

r "sudo find -x /System/Volumes/Data -user $uid 2>/dev/null; true" | LC_ALL=C sort >"$work/owned"
echo "files of the account before the uninstall: $(wc -l <"$work/owned" | tr -d ' '), outside its directories: $(grep -vcE "^/System/Volumes/Data(/Library/cloudme-test|$state|$logs)" "$work/owned" || true)"
grep -vE "^/System/Volumes/Data(/Library/cloudme-test|$state|$logs)" "$work/owned" || true
out="$(uninst)" || fail "uninstall: $out"
printf '%s\n' "$out"
# Everything of the account but the folders macOS itself made for its temporary files, empty and (with
# System Integrity Protection) for nobody to delete.
left="$(r "sudo find -x /System/Volumes/Data \\( -user $uid -o -group $uid \\) ! \\( -type d -path '/System/Volumes/Data/private/var/folders/*' \\) 2>/dev/null; true")"
[ -z "$left" ] || fail "files of the account are left: $left"
folders="$(r "sudo find -x /private/var/folders -mindepth 2 -maxdepth 2 -type d -user $uid 2>/dev/null; true")"
for f in $folders; do # one for each time the account was made; their names have no blanks
  r "sudo xattr -p com.apple.rootless $f" </dev/null >/dev/null || fail "$f is left and is not protected by macOS"
  grep -qF "$f" <<<"$out" || fail "the uninstall does not name $f"
done
disk >"$work/disk.after"
new="$(LC_ALL=C comm -13 "$work/disk.before" "$work/disk.after" | grep -iE 'cloudme|cloud\.me|me\.cloud|test-agent' || true)"
[ -z "$new" ] || fail "left on the disk: $new"
r "dscl . -list /Users; dscl . -list /Groups" | grep -q "$acc" && fail "the account or the group is left"
r "sudo launchctl print system/$label" >/dev/null 2>&1 && fail "the service is left"
r "sudo launchctl print-disabled system" | grep -q "$label" && fail "launchd still has a setting for the service"
[ -z "$(agent_pid 2>/dev/null)" ] || fail "a process is left"
step "uninstall: no file, account, group, service or process left (whole disk searched)${folders:+, but what macOS protects: $(tr '\n' ' ' <<<"$folders")}"

out="$(inst --token tok2)" || fail "install again: $out"
grep -q "connected as node nVm2" <<<"$out" || fail "install again: $out"
[ "$(identity)" != "$id1" ] || fail "the old identity came back"
out="$(uninst)" || fail "second uninstall: $out"
step "installed again as a new node, and removed again"

[ "$(ctl /violations)" = "[]" ] || fail "contract violations: $(ctl /violations)"
echo "vm-macos: OK ($steps steps)"
