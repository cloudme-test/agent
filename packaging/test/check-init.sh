#!/usr/bin/env bash
# Runs start_service of the procd init script (the same file in both OpenWrt
# variants) against stub rc.common and procd functions that write down what they
# are called with: which command and environment the agent gets, when the downloader
# runs, what the jail mounts; and prep_dir and prep_bin against a real directory tree
# (also one that another user made first in the shared /tmp). Only the
# paths of the downloader and of ujail are redirected (sed on a copy); the logic
# under test is the shipped file.
# Usage: check-init.sh   (cwd = agent/packaging)
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
init="$here/openwrt/root/etc/init.d/cloudme-test"
t="$(mktemp -d)"
ct="/cmt-check-init.$$"   # a tree below / (not below /tmp, which others can write), for conf_ok
trap 'rm -rf "$t" "$ct"' EXIT
fail=0
bad() { echo "FAIL $*"; fail=1; }

# Two copies of the script: flash (no downloader) and RAM (a stub downloader).
sed -e "s#^FETCH=.*#FETCH=$t/no-fetch.sh#" -e "s#^UJAIL=.*#UJAIL=$t/ujail#" -e "s#^SETTINGS=.*#SETTINGS=$t/jail.conf#" -e "s#^RUNDIR=.*#RUNDIR=$t#" \
  -e "s#^VERSION_FILE=.*#VERSION_FILE=$t/package-version#" -e "s#/sbin/ujail#$t/ujail#g" -e "s#/proc/uptime#$t/uptime#" "$init" > "$t/init-flash"
sed -e "s#^FETCH=.*#FETCH=$t/fetch-stub#" -e "s#^UJAIL=.*#UJAIL=$t/ujail#" -e "s#^SETTINGS=.*#SETTINGS=$t/jail.conf#" -e "s#^RUNDIR=.*#RUNDIR=$t#" \
  -e "s#^VERSION_FILE=.*#VERSION_FILE=$t/package-version#" -e "s#/sbin/ujail#$t/ujail#g" -e "s#/proc/uptime#$t/uptime#" "$init" > "$t/init-tmp"
# ujail: one with -e (procd from 2021-11 on hands the jailed program its environment) unless a
# case removes it or puts an old one (OpenWrt 21.02) in its place
new_ujail() { printf 'ELF\n  -e <var>\timport environment variable\n' > "$t/ujail"; chmod +x "$t/ujail"; }
old_ujail() { printf 'ELF\n  -E\t\tfail if jail cannot be setup\n' > "$t/ujail"; chmod +x "$t/ujail"; }
new_ujail
echo "100.00 90.00" > "$t/uptime"   # the router was started just now, unless a case says otherwise
for f in init-flash init-tmp; do
  if ! grep -q "^FETCH=$t/" "$t/$f" || ! grep -q "^UJAIL=$t/ujail\$" "$t/$f" || ! grep -q "^SETTINGS=$t/jail.conf\$" "$t/$f" || ! grep -q "^RUNDIR=$t\$" "$t/$f" \
    || ! grep -q "^VERSION_FILE=$t/package-version\$" "$t/$f" || ! grep -q " $t/uptime " "$t/$f"; then
    echo "FAIL the init script no longer has the lines this check redirects"; exit 1
  fi
done
cat > "$t/fetch-stub" <<'EOF'
#!/bin/sh
echo "$@" >> "$CASE/fetch.calls"
exit "$(cat "$CASE/fetch.exit")"
EOF
chmod +x "$t/fetch-stub"
cat > "$t/ca.pem" <<'EOF'
stub
EOF

# The stubs. config_get reads $CASE/uci.<option>; procd_* write $P/<instance>.<param>.
cat > "$t/harness.sh" <<'EOF'
config_load() { :; }
config_get() { # VAR SECTION OPTION [DEFAULT]; its own variable is not one the callers use
	local cg_val=""
	[ -f "$CASE/uci.$3" ] && cg_val=$(cat "$CASE/uci.$3")
	[ -n "$cg_val" ] || cg_val=${4:-}
	eval "$1=\$cg_val"
}
config_get_bool() { config_get "$@"; }
procd_open_instance() { INST=$1; : > "$P/$INST.open"; }
procd_close_instance() { :; }
procd_set_param() { n=$1; shift; printf '%s\n' "$@" > "$P/$INST.$n"; }
procd_append_param() { n=$1; shift; printf '%s\n' "$@" >> "$P/$INST.$n"; }
procd_add_jail() { echo "$*" >> "$P/$INST.jail"; }
procd_add_jail_mount() { for m in "$@"; do echo "ro $m" >> "$P/$INST.mounts"; done; }
procd_add_jail_mount_rw() { for m in "$@"; do echo "rw $m" >> "$P/$INST.mounts"; done; }
procd_add_reload_trigger() { echo "$*" > "$P/trigger"; }
id() { [ ! -f "$CASE/no-user" ]; }
chown() { echo "$*" >> "$P/chown.log"; }
chmod() { echo "$*" >> "$P/chmod.log"; }
chgrp() { echo "$*" >> "$P/chgrp.log"; }
mkdir() { :; }
logger() { echo "$*" >> "$P/log"; }
date() { cat "$CASE/date"; }
. "$INIT"
# The real /etc/cloudme-test and /tmp/cloudme-test of this machine are not looked at
# here (mkdir is a stub): prep_dir's checks are tested on a real tree in case 8.
dir_ok() { return 0; }
owner_of() { echo 0; }   # as if root had just made /tmp/cloudme-test
if [ -f "$CASE/state-bad" ]; then state_ok() { return 1; }; fi
if [ -f "$CASE/conf-bad" ]; then conf_ok() { return 1; }; fi
if [ -f "$CASE/stop" ]; then stop_service $(cat "$CASE/stop"); echo $? > "$P/stop.rc"; exit 0; fi
# a reload: start is rc.common's; whether the agent runs, the case says
start() { echo start >> "$P/reload.calls"; }
agent_runs() { [ -f "$CASE/runs.agent" ]; }
if [ -f "$CASE/reload" ]; then reload_service; exit 0; fi
start_service
echo $? > "$P/rc"
service_triggers
EOF

# run VARIANT CASE-DIR: start_service with the options in CASE-DIR/uci.*; the result is in CASE-DIR/p.
run() {
  mkdir -p "$2/p"
  [ -f "$2/date" ] || echo "+0200" > "$2/date"
  [ -f "$2/fetch.exit" ] || echo 0 > "$2/fetch.exit"
  CASE="$2" P="$2/p" INIT="$t/init-$1" sh "$t/harness.sh" 2> "$2/p/terminal" || bad "$2: the harness failed"
}
newcase() { rm -rf "${t:?}/$1"; mkdir -p "$t/$1"; }
has() { grep -qxF -- "$2" "$1" 2>/dev/null || bad "$1 lacks the line '$2'"; }
lacks() { ! grep -qxF -- "$2" "$1" 2>/dev/null || bad "$1 has the line '$2'"; }
lines() { # file expected...: the file has exactly these lines
  local f=$1; shift
  [ "$(cat "$f" 2>/dev/null)" = "$(printf '%s\n' "$@")" ] || { bad "$f: want '$*', got '$(tr '\n' ' ' < "$f" 2>/dev/null)'"; }
}

# 1: defaults of the flash variant, nothing set in uci
newcase c1; run flash "$t/c1"; p="$t/c1/p"
lines "$p/agent.command" /usr/bin/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log
lines "$p/agent.env" CMT_PLATFORM=openwrt CMT_TZ_OFFSET=+0200
lines "$p/agent.respawn" 3600 5 0
lines "$p/agent.stdout" 1
lines "$p/agent.stderr" 1
lines "$p/agent.user" cloudme-test
lines "$p/agent.group" cloudme-test
lines "$p/agent.capabilities" /etc/capabilities/cloudme-test.json
lines "$p/agent.no_new_privs" 1
lines "$p/agent.file" /etc/config/cloudme-test
lines "$p/trigger" cloudme-test
lines "$p/rc" 0
[ ! -e "$p/fetcher.open" ] || bad "the flash variant has a downloader instance"
lines "$p/agent.jail" "cloudme-test log procfs requirejail"
# Ownership: /etc/cloudme-test itself is in root's /etc and may be the owner's link to a
# disk, so it is followed; the directories inside the agent's trees never are (-h),
# and nothing but /etc/cloudme-test is chmod-ed.
lines "$p/chown.log" "cloudme-test:cloudme-test /etc/cloudme-test" "-h cloudme-test:cloudme-test /tmp/cloudme-test"
lines "$p/chmod.log" "0700 /etc/cloudme-test"

# no_token PARAMS-DIR TOKEN: what procd was given (it shows that to every LuCI user, and gets it as
# an argument of a command) does not have the install token, nor does the log
no_token() { ! grep -rqF -- "$2" "$1" || bad "procd or the log was given the install token: $(grep -rnF -- "$2" "$1" | tr '\n' ' ')"; }

# 2: every option reaches the agent as the CMT_ variable of the same name; the install token only
# in the file that the jail mounts read-only
opts="token center fallback_url extra_ca channel max_concurrency traffic_day_mb traffic_month_mb active_hours mem_limit_mb clock_wait_sec upgrade_health_sec log_level"
newcase c2
for o in $opts; do echo "v-$o" > "$t/c2/uci.$o"; done
echo "ping dns http" > "$t/c2/uci.allowed_kinds"
run flash "$t/c2"; p="$t/c2/p"
for o in $opts; do [ "$o" = token ] || has "$p/agent.env" "CMT_$(echo "$o" | tr '[:lower:]' '[:upper:]')=v-$o"; done
no_token "$p" v-token
lines "$t/jail.conf" "CMT_TOKEN='v-token'"
lines "$p/agent.command" /usr/bin/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log --config "$t/jail.conf"
has "$p/agent.mounts" "ro $t/jail.conf"
lines "$p/chgrp.log" "cloudme-test $t/jail.conf.new"
has "$p/chmod.log" "0640 $t/jail.conf.new"
has "$p/agent.env" "CMT_ALLOWED_KINDS=ping,dns,http"
lacks "$p/agent.env" "CMT_LAUNCHED="
# ... and these are all the variables the agent reads from settings (CMT_TZ_OFFSET comes from date, CMT_REAL_LINE is for Macs only)
want="$(for o in $opts allowed_kinds; do echo "CMT_$o" | tr '[:lower:]' '[:upper:]'; done | sort)"
have="$(grep -o '"CMT_[A-Z_]*"' "$here/../runtime/settings/settings.go" | tr -d '"' | grep -vxE 'CMT_TZ_OFFSET|CMT_REAL_LINE' | sort -u)"
[ "$want" = "$have" ] || bad "settings.go reads $(echo "$have" | tr '\n' ' '), the init script maps $(echo "$want" | tr '\n' ' ')"
# the options of the default config file are known ones
while read -r o; do
  case " enabled $opts " in *" $o "*) ;; *) bad "root/etc/config/cloudme-test has an option the init script does not know: $o" ;; esac
done < <(sed -n "s/^[[:space:]]*option \([a-z_]*\) .*/\1/p" "$here/openwrt/root/etc/config/cloudme-test")

# 2b: a ujail that does not hand the jailed program its environment (OpenWrt 21.02): the
# same settings also go into a file of root's that the agent's group can read, which the jail
# mounts read-only and the agent reads with --config; one setting per line, quoted so that
# the agent reads back exactly the value (blanks and quotes in it too); a value of more than
# one line only goes to the environment. Written again only when it changes; with a ujail
# that passes the environment on, the file goes when there is no token.
old_ujail
newcase c2b
echo "a b'c " > "$t/c2b/uci.token"; echo "ping dns" > "$t/c2b/uci.allowed_kinds"; echo 4 > "$t/c2b/uci.max_concurrency"
printf 'x\ny\n' > "$t/c2b/uci.log_level"
run flash "$t/c2b"; p="$t/c2b/p"
lines "$p/agent.command" /usr/bin/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log --config "$t/jail.conf"
lines "$t/jail.conf" "CMT_TZ_OFFSET='+0200'" "CMT_TOKEN='a b'c '" "CMT_MAX_CONCURRENCY='4'" "CMT_ALLOWED_KINDS='ping,dns'"
no_token "$p" "a b'c "
has "$p/agent.mounts" "ro $t/jail.conf"
lines "$p/chgrp.log" "cloudme-test $t/jail.conf.new"
has "$p/chmod.log" "0640 $t/jail.conf.new"
[ ! -e "$t/jail.conf.new" ] || bad "the new settings file was left next to the old one"
lines "$p/rc" 0
# the same settings again: the file is not written again
rm -f "$p/chgrp.log"; run flash "$t/c2b"
[ ! -e "$p/chgrp.log" ] || bad "the unchanged settings file was written again"
# the RAM variant gets it too, after the pin file
newcase c2c; echo 0 > "$t/c2c/fetch.exit"; run tmp "$t/c2c"
lines "$t/c2c/p/agent.command" /tmp/cloudme-test-pkg/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log --pin-file /etc/cloudme-test/pin --config "$t/jail.conf"
# a settings file that can not be written: nothing starts (no instance at all), a log line,
# and the file of an earlier start is gone too
newcase c2d; mkdir -p "$t/jail.conf.new"; touch "$t/jail.conf.new/x"; echo tok > "$t/c2d/uci.token"
echo "CMT_TOKEN='old'" > "$t/jail.conf"; run flash "$t/c2d"; p="$t/c2d/p"
[ ! -e "$p/agent.open" ] || bad "an agent instance although the settings file could not be written"
[ ! -e "$t/jail.conf" ] || bad "the settings file of an earlier start is left after a start that could not write it"
lines "$p/rc" 1
grep -q "jail.conf" "$p/log" || bad "no log line about the settings file"
rm -rf "$t/jail.conf.new"
# ... nor when the directory of the file is not root's alone (others can write it)
echo "CMT_TOKEN='old'" > "$t/jail.conf"
chmod 0777 "$t"; newcase c2f; echo tok > "$t/c2f/uci.token"; run flash "$t/c2f"; chmod 0755 "$t"
[ ! -e "$t/jail.conf" ] || bad "the settings file of an earlier start is left after a start that could not write it (directory)"
[ ! -e "$t/c2f/p/agent.open" ] || bad "an agent instance although the directory of the settings file is not root's alone"
lines "$t/c2f/p/rc" 1
# a value of more than one line is logged
grep -q "CMT_LOG_LEVEL has more than one line" "$t/c2b/p/log" || bad "no log line about the setting of more than one line"
# disabled: the file goes
echo "x" > "$t/jail.conf"; newcase c2g; echo 0 > "$t/c2g/uci.enabled"; run flash "$t/c2g"
[ ! -e "$t/jail.conf" ] || bad "the settings file is still there when the service is disabled"
# the service's stop removes the file (start_service writes it again)
old_ujail; newcase c2h; echo tok > "$t/c2h/uci.token"; run flash "$t/c2h"
[ -f "$t/jail.conf" ] || bad "no settings file after the start"
touch "$t/c2h/stop"; run flash "$t/c2h"
[ ! -e "$t/jail.conf" ] || bad "the settings file is still there after the service's stop"
lines "$t/c2h/p/stop.rc" 0
rm -f "$t/c2h/stop"; run flash "$t/c2h"
[ -f "$t/jail.conf" ] || bad "the start after a stop did not write the settings file again"
# a ujail that passes the environment on, and no token (any more): no file, no --config
new_ujail
newcase c2e; run flash "$t/c2e"
[ ! -e "$t/jail.conf" ] || bad "the settings file is still there with a ujail that passes the environment on"
grep -q -- --config "$t/c2e/p/agent.command" && bad "--config with a ujail that passes the environment on"
# ... and with a token whose file can not be written (its directory is not root's alone): the agent
# starts without it (a registered node needs none), the log says so, and nothing has the token
echo "CMT_TOKEN='old'" > "$t/jail.conf"
chmod 0777 "$t"; newcase c2i; echo tok-secret > "$t/c2i/uci.token"; run flash "$t/c2i"; chmod 0755 "$t"
[ ! -e "$t/jail.conf" ] || bad "the token of an earlier start is left after a start that could not write the file"
lines "$t/c2i/p/agent.command" /usr/bin/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log
lines "$t/c2i/p/rc" 0
no_token "$t/c2i/p" tok-secret
grep -q "without the install token" "$t/c2i/p/log" || bad "no log line about the token that could not be handed over"

# 3: the UTC offset is handed over only when it has the form the agent parses
for tz in +0530 -0330 +0000; do
  newcase c3; echo "$tz" > "$t/c3/date"; run flash "$t/c3"; has "$t/c3/p/agent.env" "CMT_TZ_OFFSET=$tz"
done
for tz in "" UTC +05 +0530x 0530 "+05:30" "+0530 +0100"; do
  newcase c3; printf '%s\n' "$tz" > "$t/c3/date"; run flash "$t/c3"
  grep -q CMT_TZ_OFFSET "$t/c3/p/agent.env" && bad "CMT_TZ_OFFSET set for the offset '$tz'"
  [ -e "$t/c3/p/agent.open" ] || bad "no agent instance for the offset '$tz'"
done

# 4a: a start that fails early (no service user) leaves no settings copy behind; stopping only
# the downloader instance keeps it
old_ujail; newcase c4a; echo tok > "$t/c4a/uci.token"; run flash "$t/c4a"
[ -f "$t/jail.conf" ] || bad "no settings file after the start"
echo fetcher > "$t/c4a/stop"; run flash "$t/c4a"
[ -f "$t/jail.conf" ] || bad "stopping only the downloader removed the settings file"
rm -f "$t/c4a/stop"; touch "$t/c4a/no-user"; run flash "$t/c4a"
[ ! -e "$t/jail.conf" ] || bad "a start that failed early left the settings file of an earlier start"
new_ujail

# 4: disabled, and the service user missing
newcase c4; echo 0 > "$t/c4/uci.enabled"; run flash "$t/c4"
[ ! -e "$t/c4/p/agent.open" ] || bad "an agent instance although enabled is 0"
newcase c4; touch "$t/c4/no-user"; run flash "$t/c4"
[ ! -e "$t/c4/p/agent.open" ] || bad "an agent instance without the service user"
[ "$(cat "$t/c4/p/rc")" = 1 ] || bad "start_service did not fail without the service user"
grep -q 'reinstall' "$t/c4/p/log" || bad "no log line about the missing user"

# 5: the RAM variant: the downloader first, then the agent from root's directory
# /tmp/cloudme-test-pkg (not from the agent's /tmp/cloudme-test) with the pin file
newcase c5; echo 0 > "$t/c5/fetch.exit"; run tmp "$t/c5"; p="$t/c5/p"
has "$t/c5/fetch.calls" "fetch"
lines "$p/agent.command" /tmp/cloudme-test-pkg/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log --pin-file /etc/cloudme-test/pin
lines "$p/agent.respawn" 3600 5 0
[ ! -e "$p/fetcher.open" ] || bad "a downloader instance although the download worked"
newcase c5; echo 1 > "$t/c5/fetch.exit"; run tmp "$t/c5"; p="$t/c5/p"
[ ! -e "$p/agent.open" ] || bad "an agent instance without a binary"
lines "$p/fetcher.command" "$t/fetch-stub" loop
lines "$p/fetcher.respawn" 3600 30 0
lines "$p/rc" 0

# 6: the jail keeps its two writable directories and mounts a CA file only where it is needed
newcase c6; echo "$t/ca.pem" > "$t/c6/uci.extra_ca"; run flash "$t/c6"; p="$t/c6/p"
lines "$p/agent.jail" "cloudme-test log procfs requirejail"
has "$p/agent.mounts" "rw /etc/cloudme-test"
has "$p/agent.mounts" "rw /tmp/cloudme-test"
has "$p/agent.mounts" "ro $t/ca.pem"
for ca in /etc/cloudme-test/ca.pem /tmp/cloudme-test/ca.pem "$t/missing.pem"; do
  newcase c6; echo "$ca" > "$t/c6/uci.extra_ca"; run flash "$t/c6"
  lacks "$t/c6/p/agent.mounts" "ro $ca"
done

# 7: the RAM variant's jail: the only read-write mounts are the two directories of the
# agent, and its binary directory (root's, outside them) is not one of them
newcase c7; echo "$t/ca.pem" > "$t/c7/uci.extra_ca"; run tmp "$t/c7"; p="$t/c7/p"
lines "$p/agent.command" /tmp/cloudme-test-pkg/cloudme-test-agent run --platform openwrt --log-file /tmp/cloudme-test/agent.log --pin-file /etc/cloudme-test/pin
[ "$(grep '^rw ' "$p/agent.mounts" | sort)" = "$(printf 'rw /etc/cloudme-test\nrw /tmp/cloudme-test\n')" ] \
  || bad "the RAM variant has read-write mounts other than the two directories of the agent: $(grep '^rw ' "$p/agent.mounts" | tr '\n' ' ')"
if grep -q 'cloudme-test-pkg' "$p/agent.mounts"; then bad "the RAM variant mounts its binary directory"; fi

# 7a: the package version file (v1.5), when the package has it, is mounted read-only in both
# variants (the agent reports it in its hello); a package without it mounts nothing for it
echo 1.5.0-1 > "$t/package-version"
for v in flash tmp; do
  newcase c7a; echo 0 > "$t/c7a/fetch.exit"; run "$v" "$t/c7a"; has "$t/c7a/p/agent.mounts" "ro $t/package-version"
done
rm -f "$t/package-version"
newcase c7a; run flash "$t/c7a"; lacks "$t/c7a/p/agent.mounts" "ro $t/package-version"

# 7b: without ujail nothing starts, in neither variant: no agent, no downloader, a log line
rm -f "$t/ujail"
for v in flash tmp; do
  newcase c7b; run "$v" "$t/c7b"; p="$t/c7b/p"
  { [ ! -e "$p/agent.open" ] && [ ! -e "$p/fetcher.open" ]; } || bad "$v without ujail: an instance was started"
  [ ! -e "$t/c7b/fetch.calls" ] || bad "$v without ujail: the downloader ran"
  lines "$p/rc" 1
  grep -q "jail" "$p/log" || bad "$v without ujail: no log line about it"
done
new_ujail

# 8: prep_run against a real directory tree ($t/tmp stands for /tmp, root's). The agent can
# put a link in the place of /tmp/cloudme-test at any moment, also between root's mkdir and its
# chown, and chown must not follow it. The stub chown swaps the directory for a link right
# before it acts, as the agent would, and writes a mark into the link's target when it
# follows the link. Root never creates, removes or renames anything inside the directory:
# what is set aside is the whole of it, renamed into a new directory of root's in $t/tmp.
cat > "$t/prep.sh" <<'EOF'
chown() { # [-h] OWNER FILE
	_h=0
	if [ "$1" = -h ]; then _h=1; shift; fi
	echo "chown h=$_h $2" >> "$LOG"
	if [ -n "$RACE" ]; then rm -rf "$2"; ln -s "$VICTIM" "$2"; fi
	if [ -L "$2" ] && [ "$_h" = 0 ]; then echo followed > "$VICTIM/chown-followed"; fi
	return 0
}
chmod() { echo "chmod $*" >> "$LOG"; }
logger() { echo "$*" >> "$LOG.logger"; }
# mv: when MVRACE is set, the agent puts a link in the place of the directory right before
# the rename (it owns the directory, so it can rename it away; only the entry moves)
mv() {
	if [ -n "$MVRACE" ]; then command mv -- "$D" "$D.agent-moved"; ln -s "$VICTIM" "$D"; fi
	command mv "$@"
}
# ls -ln fails (when LSFAIL is set): a listing that could not be made counts as not right
if [ -n "$LSFAIL" ]; then ls() { if [ "$1" = -ln ]; then return 2; fi; command ls "$@"; }; fi
# ls as the BusyBox of the OpenWrt releases has it (when ROUTERLS is set): no line "total", nothing for an empty directory
if [ -n "$ROUTERLS" ]; then ls() { o=$(command ls "$@") || return; printf '%s\n' "$o" | sed '/^total [0-9]*$/d'; }; fi
. "$INIT"
AGENT_UID=4242
RUN=$D
CONF=$C
"${FN:-prep_run}"
EOF
prep() { # [FN]: prep_run (default) or state_ok, on $t/tmp/cloudme-test and $t/etc/cloudme-test; prints the exit status
  local rc=0
  FN="${1:-prep_run}" RACE="${RACE:-}" MVRACE="${MVRACE:-}" LSFAIL="${LSFAIL:-}" ROUTERLS="${ROUTERLS:-}" LOG="$t/prep.log" VICTIM="$t/victim" D="$t/tmp/cloudme-test" \
    C="$t/etc/cloudme-test" INIT="$t/init-flash" sh "$t/prep.sh" || rc=$?
  echo "$rc"
}
D="$t/tmp/cloudme-test"
prepcase() {
  rm -rf "${t:?}/tmp" "${t:?}/etc" "${t:?}/victim" "$t/prep.log" "$t/prep.log.logger"
  mkdir -p "$t/tmp" "$t/etc/cloudme-test" "$t/victim"; echo keep > "$t/victim/keep"; : > "$t/prep.log"
}
victim_untouched() {
  { [ "$(find "$t/victim" -mindepth 1 -printf '%f ')" = "keep " ] && [ "$(cat "$t/victim/keep")" = keep ]; } \
    || bad "$1: the target of the link was changed: $(find "$t/victim" -mindepth 1 -printf '%f ')"
}
mode_owner() { stat -c '%a %u' "$1"; }
setaside() { find "$t/tmp" -mindepth 1 -maxdepth 1 -name 'cloudme-test.untrusted.*' | head -n 1; }
tree() { (cd "$1" && find . -printf '%p %y %m %u %s %l\n' | sort); }
is() { [ "$2" = "$3" ] || bad "$1: got '$2', want '$3'"; }
prepcase
is "a new directory" "$(prep)" 0
{ [ -d "$D" ] && [ ! -L "$D" ] && [ "$(mode_owner "$D")" = "755 0" ]; } || bad "prep_run did not make a 0755 directory"
lines "$t/prep.log" "chown h=1 $D"
prepcase; ln -s "$t/victim" "$D"
is "a link in place" "$(prep)" 0
{ [ -d "$D" ] && [ ! -L "$D" ]; } || bad "prep_run kept a link in place of the directory"
victim_untouched "a link planted before prep_run"
prepcase; mkfifo "$D"
is "a FIFO in place" "$(prep)" 0
{ [ -d "$D" ] && [ ! -p "$D" ]; } || bad "a FIFO in place of the directory was not replaced by one"
prepcase; RACE=1 prep >/dev/null
[ -L "$D" ] || bad "the stub did not swap the directory for a link"
victim_untouched "a link planted between mkdir and chown"
has "$t/prep.log" "chown h=1 $D"
prepcase; ln -s "$t/victim" "$D"; RACE=1 prep >/dev/null
victim_untouched "a link planted again after prep_run removed one"
if grep -q chmod "$t/prep.log"; then bad "prep_run changes a mode (chmod follows links)"; fi

# 9: /tmp is shared: another user can make /tmp/cloudme-test (and bin/ in it) before the
# service starts, writable for everybody or with programs in it, and the agent can make its
# own bin/ writable for others. Then the whole of /tmp/cloudme-test is set aside (renamed into
# a new directory of root's in /tmp, nothing inside it entered, made or removed) and made again;
# a directory of root's or of the agent's user that others cannot write, with such a bin/, is kept.
squat() { # mode uid: a /tmp/cloudme-test made by someone, with a state.json and a bin/ program in it
  prepcase; mkdir -m "$1" "$D"; mkdir -m 755 "$D/bin"; echo prog > "$D/bin/cloudme-test-agent-v9"
  chmod 0755 "$D/bin/cloudme-test-agent-v9"; echo planted > "$D/state.json"
  chown "$2" "$D" "$D/bin" "$D/bin/cloudme-test-agent-v9" "$D/state.json"
}
moved() { # description: $D was set aside whole, untouched, and made again
  local q
  q="$(setaside)"
  [ -n "$q" ] || { bad "$1: not set aside"; return; }
  [ "$(mode_owner "$q")" = "700 0" ] || bad "$1: the set-aside directory is $(mode_owner "$q"), want 700 of root's"
  [ "$(dirname "$q")" = "$t/tmp" ] || bad "$1: set aside into $(dirname "$q"), not into /tmp itself"
  [ "$(tree "$q/cloudme-test")" = "$before" ] || bad "$1: something was changed inside the directory that was set aside"
  { [ -d "$D" ] && [ "$(mode_owner "$D")" = "755 0" ] && [ -z "$(ls -A "$D")" ]; } || bad "$1: $D was not made again, empty"
  grep -q "moved to $q" "$t/prep.log.logger" 2>/dev/null || bad "$1: setting it aside is not logged"
}
for c in "777 0" "775 0" "757 0" "1777 1234" "755 1234" "700 1234"; do
  squat "${c% *}" "${c#* }"; before="$(tree "$D")"
  is "a directory with mode/uid $c" "$(prep)" 0
  moved "a directory with mode/uid $c"
done
for c in "dir 777" "dir-uid 1234" "file 775" "file 757" "file-uid 1234" "sub 777" "bin-link" "bin-file"; do
  squat 755 4242
  case "$c" in
    "dir 777") chmod 0777 "$D/bin" ;;
    "dir-uid 1234") chown 1234 "$D/bin" ;;
    "file "*) chmod "${c#* }" "$D/bin/cloudme-test-agent-v9" ;;
    "file-uid 1234") chown 1234 "$D/bin/cloudme-test-agent-v9" ;;
    "sub 777") mkdir -m 777 "$D/bin/sub" ;;
    bin-link) rm -rf "$D/bin"; ln -s "$t/victim" "$D/bin" ;;
    bin-file) rm -rf "$D/bin"; echo x > "$D/bin" ;;
  esac
  before="$(tree "$D")"
  is "bin/ ($c)" "$(prep)" 0
  moved "bin/ ($c)"
  victim_untouched "bin/ ($c)"
done
for ROUTERLS in "" 1; do for c in "755 0" "700 4242" "755 4242" "nobin" "binlink-inside" "bin-empty"; do
  case "$c" in
    bin-empty) prepcase; mkdir -m 755 "$D" "$D/bin"; echo '{}' > "$D/status.json"; chown 4242 "$D" "$D/bin" "$D/status.json" ;; # a node that never updated itself
    nobin) prepcase; mkdir -m 755 "$D"; chown 4242 "$D" ;;
    binlink-inside) squat 755 4242; ln -s /etc/passwd "$D/bin/l" ;;
    *) squat "${c% *}" "${c#* }" ;;
  esac
  before="$(tree "$D")"
  : > "$t/prep.log"
  is "kept ($c)" "$(prep)" 0
  { [ -z "$(setaside)" ] && [ "$(tree "$D")" = "$before" ]; } || bad "a directory that is right ($c, ls of a router: ${ROUTERLS:-no}) was not kept as it is"
  case "$c" in
    "755 0") lines "$t/prep.log" "chown h=1 $D" ;;   # root's: handed to the agent
    *) [ ! -s "$t/prep.log" ] || bad "a directory of the agent's ($c) was chowned again: $(cat "$t/prep.log")" ;;
  esac
done; done
ROUTERLS=""
# the agent swaps the directory for a link right before root renames it: the link is what
# moves, nothing is followed
squat 777 4242; MVRACE=1 prep >/dev/null
victim_untouched "a link swapped in right before the rename"
q="$(setaside)"; { [ -n "$q" ] && [ -L "$q/cloudme-test" ]; } || bad "the swapped-in link was not what was set aside"
{ [ -d "$D" ] && [ ! -L "$D" ]; } || bad "$D was not made again after the swap"

# a bin/ that can not be listed is not right either
squat 755 4242; before="$(tree "$D")"; LSFAIL=1 prep >/dev/null
moved "a bin/ that ls can not list"

# 10: /etc/cloudme-test/state is the agent's own: root checks it and changes nothing there
for c in missing "700 4242" "755 4242" "700 0"; do
  prepcase
  [ "$c" = missing ] || { mkdir -m "${c% *}" "$t/etc/cloudme-test/state"; chown "${c#* }" "$t/etc/cloudme-test/state"; }
  before="$(tree "$t/etc")"
  is "state ($c)" "$(prep state_ok)" 0
  [ "$(tree "$t/etc")" = "$before" ] || bad "state_ok ($c) changed /etc/cloudme-test"
done
for c in link file fifo "777 4242" "770 4242" "700 1234"; do
  prepcase
  case "$c" in
    link) ln -s "$t/victim" "$t/etc/cloudme-test/state" ;;
    file) echo x > "$t/etc/cloudme-test/state" ;;
    fifo) mkfifo "$t/etc/cloudme-test/state" ;;
    *) mkdir -m "${c% *}" "$t/etc/cloudme-test/state"; chown "${c#* }" "$t/etc/cloudme-test/state" ;;
  esac
  before="$(tree "$t/etc")"
  is "state ($c)" "$(prep state_ok)" 1
  [ "$(tree "$t/etc")" = "$before" ] || bad "state_ok ($c) changed /etc/cloudme-test"
  victim_untouched "state ($c)"
done
# 11: /etc/cloudme-test as the owner's link to a disk: followed only when every directory above
# what it points to is root's and writable by nobody else
for c in plain good "parent 777" "parent 1234" "top 1777" below-tmp dangling; do
  prepcase; rm -rf "$ct"; mkdir -p "$ct/disk/data"; chmod 0755 "$ct" "$ct/disk"
  rm -rf "$t/etc/cloudme-test"
  case "$c" in
    plain) mkdir "$t/etc/cloudme-test" ;;
    good) ln -s "$ct/disk/data" "$t/etc/cloudme-test" ;;
    "parent 777") chmod 0777 "$ct/disk"; ln -s "$ct/disk/data" "$t/etc/cloudme-test" ;;
    "parent 1234") chown 1234 "$ct/disk"; ln -s "$ct/disk/data" "$t/etc/cloudme-test" ;;
    "top 1777") chmod 1777 "$ct"; ln -s "$ct/disk/data" "$t/etc/cloudme-test" ;;
    below-tmp) mkdir -p "$t/disk2"; ln -s "$t/disk2" "$t/etc/cloudme-test" ;;
    dangling) ln -s "$ct/nothing/here" "$t/etc/cloudme-test" ;;
  esac
  case "$c" in plain | good) want=0 ;; *) want=1 ;; esac
  is "conf_ok ($c)" "$(prep conf_ok)" "$want"
done
newcase c11; touch "$t/c11/conf-bad"; run flash "$t/c11"; p="$t/c11/p"
[ ! -e "$p/agent.open" ] || bad "an agent instance although /etc/cloudme-test points below a directory others can write"
lines "$p/rc" 1
grep -q "not starting" "$p/log" || bad "no log line about the /etc/cloudme-test link"

# start_service does not start the agent then, and says why
newcase c10; touch "$t/c10/state-bad"; run flash "$t/c10"; p="$t/c10/p"
[ ! -e "$p/agent.open" ] || bad "an agent instance although the state directory is not right"
lines "$p/rc" 1
grep -q "not starting" "$p/log" || bad "no log line about the state directory"

# 12: the ujail of OpenWrt 21.02 on a router that has been up for 24.9 to 49.7 days (and so on): the
# service is started as ever (ujail starts the agent when that time is over), and the log says what
# to do. A reload leaves an agent that runs alone then, unless it is switched off.
waits="does not start the agent: restart the router, or update OpenWrt"
for c in "old 100.00 no" "old 2147483.00 no" "old 2147484.00 yes" "old 2156040.63 yes" "old 4294967.00 yes" "old 4294968.00 no" \
         "old 6442450.00 no" "old 6442451.00 yes" "new 2156040.63 no"; do
  read -r kind up want <<< "$c"
  "${kind}_ujail"; echo "$up 90.00" > "$t/uptime"
  for v in flash tmp; do
    newcase c12; run "$v" "$t/c12"; p="$t/c12/p"
    { [ -e "$p/agent.open" ] && [ "$(cat "$p/rc")" = 0 ]; } || bad "$v, $kind ujail, up for $up s: no agent instance"
    said=no; if grep -qF "$waits" "$p/log" 2>/dev/null; then said=yes; fi
    [ "$said" = "$want" ] || bad "$v, $kind ujail, up for $up s: the log says to restart the router: $said, want $want"
    said=no; if grep -q "^cloudme-test: .*$waits" "$p/terminal"; then said=yes; fi
    [ "$said" = "$want" ] || bad "$v, $kind ujail, up for $up s: the terminal says to restart the router: $said, want $want"
  done
  for r in "1 agent" "1 nothing" "0 agent"; do
    read -r enabled runs <<< "$r"
    newcase c12r; touch "$t/c12r/reload" "$t/c12r/runs.$runs"; echo "$enabled" > "$t/c12r/uci.enabled"; run flash "$t/c12r"; p="$t/c12r/p"
    calls=start; if [ "$want $r" = "yes 1 agent" ]; then calls=""; fi
    [ "$(cat "$p/reload.calls" 2>/dev/null || true)" = "$calls" ] || bad "reload (enabled $enabled, $runs runs), $kind ujail, up for $up s: '$(cat "$p/reload.calls" 2>/dev/null || true)', want '$calls'"
    if [ -z "$calls" ]; then grep -q "old settings until then" "$p/log" || bad "a reload that waits is not in the log"; fi
  done
done
new_ujail; echo "100.00 90.00" > "$t/uptime"

[ "$fail" = 0 ] && echo "check-init: OK"
exit "$fail"
