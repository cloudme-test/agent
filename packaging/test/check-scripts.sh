#!/usr/bin/env bash
# Runs the maintainer scripts of the OpenWrt packages (postinst, prerm, postrm; the
# same files in both variants) against a pretend root directory with stub uci, ubus,
# chown and /lib/functions.sh: when the service is enabled, started or restarted,
# what is created, what is deleted. Only the absolute paths in the scripts are
# redirected into a temporary directory (sed on a copy); the logic under test is the
# shipped file.
# Usage: check-scripts.sh   (cwd = agent/packaging)
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
src="$here/openwrt/scripts"
t="$(mktemp -d)"
trap 'rm -rf "$t"' EXIT
fail=0
bad() { echo "FAIL $*"; fail=1; }
for s in postinst prerm postrm; do
  sed -e "s#/etc/#$t/etc/#g" -e "s#/tmp/cloudme-test#$t/tmp/cloudme-test#g" -e "s#/lib/functions.sh#$t/lib/functions.sh#g" -e "s#/var/run/cloudme-test-jail#$t/var/run/cloudme-test-jail#g" \
    "$src/$s" > "$t/$s"
  grep -q "$t/etc/" "$t/$s" || { echo "FAIL $s no longer has a path this check redirects"; exit 1; }
done
mkdir -p "$t/bin" "$t/victim"
cat > "$t/bin/ubus" <<'EOF'
#!/bin/sh
# procd answers unless the case says it is not running
[ ! -f "$CMT_T/no-procd" ]
EOF
cat > "$t/bin/uci" <<'EOF'
#!/bin/sh
# uci -q get cloudme-test.main.<option>: the content of $CMT_T/uci.<option>
[ -f "$CMT_T/uci.${3##*.}" ] && cat "$CMT_T/uci.${3##*.}"
EOF
cat > "$t/bin/chown" <<'EOF'
#!/bin/sh
echo "$*" >> "$CMT_T/chown.log"
EOF
cat > "$t/bin/id" <<'EOF'
#!/bin/sh
# id -u cloudme-test: 377 when the case has the user's uid ($CMT_T/have-uid), else no such user
if [ "$*" = "-u cloudme-test" ]; then
  if [ -f "$CMT_T/have-uid" ]; then echo 377; exit 0; fi
  exit 1
fi
exec /usr/bin/id "$@"
EOF
chmod +x "$t/bin/ubus" "$t/bin/uci" "$t/bin/chown" "$t/bin/id"
# postrm reads the processes of the agent's user from a pretend /proc
sed -i "s#^PROC_DIR=/proc\$#PROC_DIR=$t/proc#" "$t/postrm"
grep -q "^PROC_DIR=$t/proc\$" "$t/postrm" || { echo "FAIL postrm no longer has the line PROC_DIR=/proc"; exit 1; }

# reset: an empty pretend root, with the init script stub that writes down how it is called
reset() {
  rm -rf "${t:?}/etc" "${t:?}/lib" "${t:?}/tmp" "${t:?}/ids.log" "${t:?}/init.calls" "${t:?}/chown.log" "${t:?}/no-procd" \
    "${t:?}"/uci.* "${t:?}/have-user" "${t:?}/victim" "${t:?}/have-uid" "${t:?}/proc" "${t:?}/early"
  mkdir -p "$t/etc/init.d" "$t/etc/config" "$t/lib" "$t/tmp" "$t/victim"
  cat > "$t/etc/init.d/cloudme-test" <<'EOF'
#!/bin/sh
echo "$1" >> "$CMT_T/init.calls"
echo "Command failed: Not found" >&2
echo "cloudme-test: $1: restart the router" >&2
EOF
  chmod +x "$t/etc/init.d/cloudme-test"
  cat > "$t/lib/functions.sh" <<'EOF'
group_exists() { [ -f "$CMT_T/have-user" ]; }
user_exists() { [ -f "$CMT_T/have-user" ]; }
group_add() { echo "group_add $*" >> "$CMT_T/ids.log"; }
user_add() { echo "user_add $*" >> "$CMT_T/ids.log"; }
EOF
}
run() { # script: its exit status is printed
  PATH="$t/bin:$PATH" CMT_T="$t" sh "$t/$1" >/dev/null 2>&1 && echo 0 || echo $?
}
calls() { tr '\n' ' ' < "$t/init.calls" 2>/dev/null || true; }
is() { [ "$2" = "$3" ] || bad "$1: got '$2', want '$3'"; }

# postinst 1: a fresh install with nothing to start the agent with: enable only
reset
is "postinst exit status" "$(run postinst)" 0
is "postinst without token or identity" "$(calls)" "enable "
[ -d "$t/etc/cloudme-test/state" ] || bad "postinst did not create the state directory"
is "mode of the config directory" "$(stat -c %a "$t/etc/cloudme-test")" 700
# the settings hold the install token: root's only
reset; echo "config agent 'main'" > "$t/etc/config/cloudme-test"; chmod 0644 "$t/etc/config/cloudme-test"; run postinst >/dev/null
is "mode of the settings file" "$(stat -c %a "$t/etc/config/cloudme-test")" 600
is "user and group" "$(tr '\n' ',' < "$t/ids.log")" "group_add cloudme-test 377,user_add cloudme-test 377 377 cloudme-test /var/run/cloudme-test /bin/false,"
grep -qx "cloudme-test:cloudme-test $t/etc/cloudme-test" "$t/chown.log" || bad "the config directory is not given to the service user"
# an empty token and an empty identity file are nothing
reset; : > "$t/uci.token"; mkdir -p "$t/etc/cloudme-test"; : > "$t/etc/cloudme-test/identity.json"
run postinst >/dev/null
is "postinst with an empty token and an empty identity" "$(calls)" "enable "
# postinst 2: a token, or an identity from an earlier installation: restart
reset; echo "tok-123" > "$t/uci.token"; run postinst >/dev/null
is "postinst with a token" "$(calls)" "enable restart "
reset; mkdir -p "$t/etc/cloudme-test"; echo '{"node_id":"n"}' > "$t/etc/cloudme-test/identity.json"; run postinst >/dev/null
is "postinst with an identity" "$(calls)" "enable restart "
# what the init script has to say reaches the terminal of whoever installs the package, and nothing else
is "postinst on the terminal" "$(PATH="$t/bin:$PATH" CMT_T="$t" sh "$t/postinst" 2>&1)" "cloudme-test: restart: restart the router"
# postinst 3: no procd (a container): nothing is started, the exit status is 0
reset; echo "tok-123" > "$t/uci.token"; touch "$t/no-procd"
is "postinst exit status without procd" "$(run postinst)" 0
is "postinst without procd" "$(calls)" "enable "
# postinst 4: the user exists already; no init script yet (exit 0, nothing else); image build
reset; touch "$t/have-user"; run postinst >/dev/null
[ ! -e "$t/ids.log" ] || bad "postinst added a user that exists"
reset; rm "$t/etc/init.d/cloudme-test"; echo "tok-123" > "$t/uci.token"
is "postinst exit status without an init script" "$(run postinst)" 0
reset; echo "tok-123" > "$t/uci.token"
PATH="$t/bin:$PATH" CMT_T="$t" IPKG_INSTROOT=/some/root sh "$t/postinst" >/dev/null 2>&1 || bad "postinst failed during an image build"
{ [ ! -e "$t/init.calls" ] && [ ! -e "$t/ids.log" ] && [ ! -e "$t/etc/cloudme-test" ]; } || bad "postinst did something during an image build"
# postinst 5: in a /etc/cloudme-test that is there (an upgrade; the agent may still run) root
# changes nothing: a link the agent left in place of the state directory stays (the init
# script then refuses to start), nothing is created or chowned through it, nothing is removed
reset; mkdir -p "$t/etc/cloudme-test"; ln -s "$t/victim" "$t/etc/cloudme-test/state"; echo id > "$t/etc/cloudme-test/identity.json"
before="$(cd "$t/etc/cloudme-test" && find . -printf '%p %y %l\n' | sort)"
run postinst >/dev/null
[ "$(cd "$t/etc/cloudme-test" && find . -printf '%p %y %l\n' | sort)" = "$before" ] || bad "postinst changed something inside an existing /etc/cloudme-test"
[ -z "$(ls -A "$t/victim")" ] || bad "something was created through the link"
! grep -q "victim\|cloudme-test/state" "$t/chown.log" || bad "postinst changed an owner inside an existing /etc/cloudme-test: $(cat "$t/chown.log")"
is "mode of an existing config directory" "$(stat -c %a "$t/etc/cloudme-test")" 700
# a link in place of /etc/cloudme-test (the owner's, to a disk) is chowned through only when every
# directory above its target is root's and writable by nobody else
ctp="/cmt-check-scripts.$$"; rm -rf "$ctp"; mkdir -p "$ctp/disk/data"; chmod 0755 "$ctp" "$ctp/disk"
for c in good "parent 777" below-tmp; do
  reset; rm -rf "$t/etc/cloudme-test"
  case "$c" in
    good) ln -s "$ctp/disk/data" "$t/etc/cloudme-test" ;;
    "parent 777") chmod 0777 "$ctp/disk"; ln -s "$ctp/disk/data" "$t/etc/cloudme-test" ;;
    below-tmp) mkdir -p "$t/disk2"; ln -s "$t/disk2" "$t/etc/cloudme-test" ;;
  esac
  rc=0; PATH="$t/bin:$PATH" CMT_T="$t" sh "$t/postinst" >/dev/null 2>"$t/postinst.err" || rc=$?
  is "postinst exit status ($c link)" "$rc" 0
  if [ "$c" = good ]; then
    grep -qx "cloudme-test:cloudme-test $t/etc/cloudme-test" "$t/chown.log" || bad "postinst did not hand over a /etc/cloudme-test link below root's directories"
  else
    ! grep -q "$t/etc/cloudme-test" "$t/chown.log" 2>/dev/null || bad "postinst chowned through a /etc/cloudme-test link below a directory others can write ($c)"
    grep -q "left as it is" "$t/postinst.err" || bad "postinst did not say why it left the link ($c)"
  fi
  chmod 0755 "$ctp/disk"
done
rm -rf "$ctp" "$t/disk2"
# ... and a new one gets its state directory, made while the directory is still root's
reset; run postinst >/dev/null
{ [ -d "$t/etc/cloudme-test/state" ] && [ "$(stat -c %a "$t/etc/cloudme-test/state")" = 700 ]; } || bad "a new /etc/cloudme-test has no 0700 state directory"
grep -qx "cloudme-test:cloudme-test $t/etc/cloudme-test/state" "$t/chown.log" || bad "the new state directory is not given to the service user"

# prerm: stop and disable; nothing during an image build or without the init script
reset
is "prerm exit status" "$(run prerm)" 0
is "prerm" "$(calls)" "stop disable "
reset; PATH="$t/bin:$PATH" CMT_T="$t" IPKG_INSTROOT=/some/root sh "$t/prerm" >/dev/null 2>&1
[ ! -e "$t/init.calls" ] || bad "prerm acted during an image build"
reset; rm "$t/etc/init.d/cloudme-test"
is "prerm exit status without an init script" "$(run prerm)" 0

# postrm: removing the package deletes identity, state, logs, settings and the user ...
seed() {
  reset
  mkdir -p "$t/etc/cloudme-test/state" "$t/tmp/cloudme-test" "$t/tmp/cloudme-test-pkg"
  echo id > "$t/etc/cloudme-test/identity.json"; echo log > "$t/tmp/cloudme-test/agent.log"; echo cfg > "$t/etc/config/cloudme-test"
  echo new > "$t/etc/config/cloudme-test-opkg"; echo new > "$t/etc/config/cloudme-test.apk-new"
  mkdir -p "$t/var/run"; echo "CMT_TOKEN='t'" > "$t/var/run/cloudme-test-jail.conf"
  echo ca > "$t/etc/cloudme-test-extra-ca.pem"; echo ca > "$t/etc/cloudme-test-extra-ca.pem.new"
  echo bin > "$t/tmp/cloudme-test-pkg/cloudme-test-agent"
  for f in passwd shadow group; do printf 'root:x:0\ncloudme-test:x:377\ncloudme-tester:x:1\n' > "$t/etc/$f"; done
}
seed; rm "$t/etc/init.d/cloudme-test"
is "postrm exit status" "$(run postrm)" 0
for f in etc/cloudme-test tmp/cloudme-test tmp/cloudme-test-pkg etc/config/cloudme-test etc/config/cloudme-test-opkg etc/config/cloudme-test.apk-new var/run/cloudme-test-jail.conf \
  etc/cloudme-test-extra-ca.pem etc/cloudme-test-extra-ca.pem.new; do
  [ ! -e "$t/$f" ] || bad "postrm left $f"
done
# the trees are renamed into a directory of root's next to them and removed there: nothing is left
[ -z "$(find "$t/etc" "$t/tmp" -maxdepth 1 -name '*.removing.*')" ] || bad "postrm left a directory it moved aside: $(find "$t/etc" "$t/tmp" -maxdepth 1 -name '*.removing.*')"
# the user is gone already: the agent's processes are still found, by the uid the packages give it (377)
seed; rm "$t/etc/init.d/cloudme-test"; mkdir -p "$t/proc/4002/task/4002"
printf 'Name:\tx\nState:\tS (sleeping)\nTgid:\t4002\nUid:\t377\t377\t377\t377\n' > "$t/proc/4002/task/4002/status"
start=$(date +%s); ( sleep 2; rm -rf "${t:?}/proc/4002" ) &
is "postrm exit status (no user, an agent left)" "$(CMT_REMOVE_WAIT_SEC=10 run postrm)" 0
[ $(($(date +%s) - start)) -ge 2 ] || bad "postrm did not wait for a process of uid 377 when the user was gone"
wait 2>/dev/null || true
for f in passwd shadow group; do
  is "postrm $f" "$(tr '\n' ' ' < "$t/etc/$f")" "root:x:0 cloudme-tester:x:1 "
done
# ... except when the init script is there (a newer version or the other variant took over), or during an image build
seed; run postrm >/dev/null
for f in etc/cloudme-test/identity.json tmp/cloudme-test/agent.log tmp/cloudme-test-pkg/cloudme-test-agent etc/config/cloudme-test etc/config/cloudme-test-opkg etc/config/cloudme-test.apk-new var/run/cloudme-test-jail.conf etc/cloudme-test-extra-ca.pem; do [ -e "$t/$f" ] || bad "postrm deleted $f although the init script is there"; done
grep -q '^cloudme-test:' "$t/etc/passwd" || bad "postrm deleted the user although the init script is there"
seed; rm "$t/etc/init.d/cloudme-test"
PATH="$t/bin:$PATH" CMT_T="$t" IPKG_INSTROOT=/some/root sh "$t/postrm" >/dev/null 2>&1
[ -e "$t/etc/cloudme-test/identity.json" ] || bad "postrm deleted the identity during an image build"
# a link in place of the config directory is removed, not followed
seed; rm "$t/etc/init.d/cloudme-test"; rm -rf "$t/etc/cloudme-test"; echo keep > "$t/victim/file"; ln -s "$t/victim" "$t/etc/cloudme-test"
run postrm >/dev/null
{ [ ! -e "$t/etc/cloudme-test" ] && [ ! -L "$t/etc/cloudme-test" ]; } || bad "the link was kept"
[ "$(cat "$t/victim/file" 2>/dev/null)" = keep ] || bad "postrm deleted what the link points to"
# ... but the agent's own files behind the owner's link to a disk go, and nothing else there, when
# every directory above is root's and writable by nobody else; else what is there is left, and that is said
if [ "$(id -u)" = 0 ]; then
  ctp="/cmt-check-scripts.$$"
  for c in good "parent 777"; do
    seed; rm "$t/etc/init.d/cloudme-test"
    rm -rf "$ctp"; mkdir -p "$ctp/disk"; chmod 0755 "$ctp" "$ctp/disk"; mv "$t/etc/cloudme-test" "$ctp/disk/cmt"; ln -s "$ctp/disk/cmt" "$t/etc/cloudme-test"
    for f in pin pin.back .pin.back.tmp3 state/traffic.json state/bootstrap.json state/release-chain.json state/.bootstrap.json.tmp77 .pin.tmp1; do echo x > "$ctp/disk/cmt/$f"; done
    mkdir "$ctp/disk/cmt/photos"; echo mine > "$ctp/disk/cmt/photos/pin"; echo mine > "$ctp/disk/cmt/notes.txt"; echo mine > "$ctp/disk/identity.json"
    [ "$c" = good ] || chmod 0777 "$ctp/disk"
    before="$(cd "$ctp/disk" && find . | sort)"
    rc=0; PATH="$t/bin:$PATH" CMT_T="$t" sh "$t/postrm" >/dev/null 2>"$t/postrm.err" || rc=$?
    is "postrm exit status ($c link)" "$rc" 0
    { [ ! -e "$t/etc/cloudme-test" ] && [ ! -L "$t/etc/cloudme-test" ]; } || bad "postrm kept the owner's link ($c)"
    if [ "$c" = good ]; then
      is "postrm behind the owner's link" "$(cd "$ctp/disk" && find . | sort | tr '\n' ' ')" ". ./cmt ./cmt/notes.txt ./cmt/photos ./cmt/photos/pin ./identity.json "
      is "the owner's files behind the link" "$(cat "$ctp/disk/cmt/notes.txt" "$ctp/disk/cmt/photos/pin" "$ctp/disk/identity.json" | tr '\n' ' ')" "mine mine mine "
      grep -qx -- "-h root:root $ctp/disk/cmt" "$t/chown.log" || bad "postrm did not give the directory on the disk back to root"
    else
      is "postrm behind a link others could change" "$(cd "$ctp/disk" && find . | sort)" "$before"
      grep -q "was not removed" "$t/postrm.err" || bad "postrm did not say what it left behind the link"
    fi
  done
  rm -rf "$ctp"
fi
# the binary directory of the RAM variant is root's: removed with what is in it. A link or a
# file in its place is unlinked and never followed; a directory of somebody else is not entered.
seed; rm "$t/etc/init.d/cloudme-test"; rm -rf "$t/tmp/cloudme-test-pkg"; echo keep > "$t/victim/file"; ln -s "$t/victim" "$t/tmp/cloudme-test-pkg"
run postrm >/dev/null
{ [ ! -e "$t/tmp/cloudme-test-pkg" ] && [ ! -L "$t/tmp/cloudme-test-pkg" ]; } || bad "the link in place of the binary directory was kept"
[ "$(cat "$t/victim/file" 2>/dev/null)" = keep ] || bad "postrm deleted what the link in place of the binary directory points to"
seed; rm "$t/etc/init.d/cloudme-test"; rm -rf "$t/tmp/cloudme-test-pkg"; echo x > "$t/tmp/cloudme-test-pkg"
run postrm >/dev/null
[ ! -e "$t/tmp/cloudme-test-pkg" ] || bad "a file in place of the binary directory was kept"
if [ "$(id -u)" = 0 ]; then
  seed; rm "$t/etc/init.d/cloudme-test"; chown 377:377 "$t/tmp/cloudme-test-pkg"
  run postrm >/dev/null
  [ "$(cat "$t/tmp/cloudme-test-pkg/cloudme-test-agent" 2>/dev/null)" = bin ] || bad "postrm removed a binary directory that belongs to somebody else"
else
  echo "check-scripts: skipped the binary directory of somebody else (chown needs root)"
fi

# postrm and the agent's processes: prerm's stop only sends SIGTERM, so nothing of the agent
# is deleted while a process of its user (uid 377 here) is left. fakeproc puts one into the
# pretend /proc; gone_when removes it again once the condition holds, and records it when
# the agent's files were already deleted by then.
fakeproc() { # pid
  mkdir -p "$t/proc/$1/task/$1"
  printf 'Name:\tcloudme-test-ag\nState:\tS (sleeping)\nTgid:\t%s\nUid:\t377\t377\t377\t377\n' "$1" > "$t/proc/$1/task/$1/status"
}
gone_when() { # pid shell-condition
  ( while ! eval "$2"; do sleep 0.1; done
    [ -e "$t/etc/cloudme-test/identity.json" ] || echo "deleted while the agent ran" > "$t/early"
    rm -rf "${t:?}/proc/$1" ) &
}
removed_all() { # description
  for f in etc/cloudme-test tmp/cloudme-test etc/config/cloudme-test; do [ ! -e "$t/$f" ] || bad "$1: postrm left $f"; done
  ! grep -q '^cloudme-test:' "$t/etc/passwd" || bad "$1: postrm left the user"
  [ ! -e "$t/early" ] || bad "$1: $(cat "$t/early")"
}
# an agent that exits by itself 2 s after the stop
seed; rm "$t/etc/init.d/cloudme-test"; touch "$t/have-uid"; fakeproc 4001
start=$(date +%s); gone_when 4001 "[ \$(date +%s) -ge $((start + 2)) ]"
is "postrm exit status (agent exits)" "$(CMT_REMOVE_WAIT_SEC=10 run postrm)" 0
removed_all "an agent that exits in time"
[ $(($(date +%s) - start)) -ge 2 ] || bad "postrm did not wait for the agent to exit"
wait
# an agent that does not exit: killed (SIGKILL) once the wait is over, then everything goes
seed; rm "$t/etc/init.d/cloudme-test"; touch "$t/have-uid"
sleeper=$(sh -c 'sleep 300 >/dev/null 2>&1 & echo $!')   # not a job of this shell: no "Killed" notice
fakeproc "$sleeper"
gone_when "$sleeper" "! kill -0 $sleeper 2>/dev/null || grep -q '^State:.*Z' /proc/$sleeper/status 2>/dev/null"
is "postrm exit status (agent killed)" "$(CMT_REMOVE_WAIT_SEC=1 run postrm)" 0
removed_all "an agent that has to be killed"
if kill -0 "$sleeper" 2>/dev/null && ! grep -q '^State:.*Z' "/proc/$sleeper/status" 2>/dev/null; then bad "postrm did not kill the agent that stayed"; fi
wait 2>/dev/null || true
# one that SIGKILL does not end: the agent's files and user stay, the rest goes, exit 0
seed; rm "$t/etc/init.d/cloudme-test"; touch "$t/have-uid"; fakeproc 999999
rc=0; PATH="$t/bin:$PATH" CMT_T="$t" CMT_REMOVE_WAIT_SEC=0 sh "$t/postrm" >/dev/null 2>"$t/postrm.err" || rc=$?
is "postrm exit status (agent never ends)" "$rc" 0
{ [ -e "$t/etc/cloudme-test/identity.json" ] && [ -e "$t/tmp/cloudme-test/agent.log" ]; } || bad "postrm deleted the agent's files while one of its processes was left"
grep -q '^cloudme-test:' "$t/etc/passwd" || bad "postrm deleted the user while one of its processes was left"
[ ! -e "$t/etc/config/cloudme-test" ] || bad "postrm kept the settings"
grep -q "still there after SIGKILL" "$t/postrm.err" || bad "postrm did not say why it kept the agent's files: $(cat "$t/postrm.err")"
# /tmp/cloudme-test that another user made, or one that others can write, is not entered;
# a file or a link in place of either directory is unlinked, never followed
if [ "$(id -u)" = 0 ]; then
  seed; rm "$t/etc/init.d/cloudme-test"; chown 1234 "$t/tmp/cloudme-test"
  run postrm >/dev/null
  [ "$(cat "$t/tmp/cloudme-test/agent.log" 2>/dev/null)" = log ] || bad "postrm removed a /tmp/cloudme-test that belongs to somebody else"
fi
for d in tmp/cloudme-test etc/cloudme-test; do
  seed; rm "$t/etc/init.d/cloudme-test"; chmod 0777 "$t/$d"
  run postrm >/dev/null
  [ -d "$t/$d" ] || bad "postrm removed a $d that others can write"
  seed; rm "$t/etc/init.d/cloudme-test"; rm -rf "${t:?}/$d"; mkdir -p "$t/victim/sub"; echo keep > "$t/victim/sub/file"
  ln -s "$t/victim/sub" "$t/$d"
  run postrm >/dev/null
  { [ ! -e "$t/$d" ] && [ ! -L "$t/$d" ] && [ "$(cat "$t/victim/sub/file")" = keep ]; } || bad "postrm did not just unlink a link in place of $d"
  seed; rm "$t/etc/init.d/cloudme-test"; rm -rf "${t:?}/$d"; echo x > "$t/$d"
  run postrm >/dev/null
  [ ! -e "$t/$d" ] || bad "postrm left a file in place of $d"
done

[ "$fail" = 0 ] && echo "check-scripts: OK"
exit "$fail"
