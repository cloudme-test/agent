#!/usr/bin/env bash
# Runs the OpenWrt installer (openwrt-install.sh) against a pretend router: a temporary
# root directory and stubs of uci, opkg and apk, usign, uclient-fetch, jsonfilter, df,
# id, chown and procd's init script of the agent. It checks what the installer does and
# in which order, not what the packages do: option and argument checks, the feed and key
# files for opkg and apk, the choice of the variant, the settings written before the
# agent starts, the extra CA kept outside the agent's directory, the swap of the two
# variants (identity and settings kept, only plain files taken from the agent's
# directory), the wait for the agent with a stale, a missing or a FIFO status file, the
# one-time token, and the uninstall. Where the installer touches the agent's files it first
# waits until no process of the agent's user is left: a pretend /proc lists pretend agent
# processes (real sleep processes, see fakeagent) that outlive procd's stop for a while, or
# for good. A failed swap puts the old variant back and starts it; the saved copy of the
# identity survives a signal and a double failure. The absolute paths in the script are
# redirected into the temporary directory (sed on a copy); the logic under test is the
# shipped file.
# A real OpenWrt image is the job of the QEMU system test.
# Usage: check-openwrt-install.sh   (cwd = agent/packaging)
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
src="$here/openwrt-install.sh"
[ -f "$src" ] || { echo "FAIL no $src"; exit 1; }
t="$(mktemp -d)"
R="$t/r"  # the pretend root
C="$t/c"  # the case: stub state, logs, the pretend download tree
# reap_fakes ends the processes that fakeagent (below) started: the watcher first, so that it
# does not log the end of the pretend agent into the next case.
reap_fakes() {
  local p
  [ -f "$C/fake.pids" ] || return 0
  while read -r p; do kill "$p" 2>/dev/null || true; done < "$C/fake.pids"
}
ld="/cmt-check-owrt.$$"   # a "disk" below / (not below /tmp, which others can write)
trap 'reap_fakes; rm -rf "$t" "$ld"' EXIT
fail=0
bad() { echo "FAIL $*"; fail=1; }

# ---- the script itself: nothing internal in a published file, and no recursive chown
# Internal host names and addresses are caught by the private publish scan (scripts/release); this
# public test only rejects generic leaks.
if grep -nE '192\.168\.|10\.0\.2\.|@gmail|@qq\.com|plan P[0-9]|Task [0-9]|[Rr]uling|design [0-9]' "$src"; then
  bad "openwrt-install.sh names something that must not be in the published script (see above)"
fi
if grep -nE 'chown +(-[A-Za-z]*R|--recursive)' "$src"; then bad "openwrt-install.sh chowns recursively"; fi
# shellcheck disable=SC2016 # a pattern for grep, not an expansion
if grep -nE '/etc/cloudme-test/extra-ca|\$CONF_DIR/extra-ca' "$src"; then bad "openwrt-install.sh keeps the extra CA in the agent's directory"; fi
head -n 1 "$src" | grep -qx '#!/bin/sh' || bad "openwrt-install.sh must start with #!/bin/sh"
# The last line is the one call of main, in braces: a download cut inside them is a syntax
# error, so a cut right after the word main does not run main without its arguments.
[ "$(tail -n 1 "$src")" = '{ main "$@"; }' ] || bad "openwrt-install.sh must end with the single call in braces: { main \"\$@\"; }"
[ "$(grep -c 'main "\$@"' "$src")" = 1 ] || bad "openwrt-install.sh must call main once"
# Before the last line the script may only set variables and define functions: a download
# that stops early must run nothing.
cat > "$t/outside.awk" <<'EOF'
/^[a-z_]+\(\) \{.*\}$/ { next }
/^[a-z_]+\(\) \{/ { infn = 1; next }
infn { if ($0 ~ /^}/) infn = 0; next }
/^[ \t]/ || /^#/ || NF == 0 { next }
/^[A-Za-z_]+=/ { next }
/^(set -eu|export PATH|umask 022|\{ main "\$@"; \})$/ { next }
/^'$/ { next }
{ print "outside a function: " $0 }
EOF
awk -f "$t/outside.awk" "$src" > "$t/outside" || true
if [ -s "$t/outside" ]; then cat "$t/outside"; bad "openwrt-install.sh runs code outside its functions"; fi

# ---- the copy under test: paths into the pretend root, stubs first on PATH
sed -e "s#^PATH=.*#PATH=$t/bin:/usr/bin:/bin#" -e "s#^PROC_DIR=.*#PROC_DIR=$R/proc#" \
    -e "s#/etc/#$R/etc/#g" -e "s#/tmp/cloudme-test#$R/tmp/cloudme-test#g" -e "s#/var/opkg-lists#$R/var/opkg-lists#g" -e "s#/var/run/cloudme-test-jail#$R/var/run/cloudme-test-jail#g" \
    -e "s#/sbin/ujail#$R/sbin/ujail#g" -e "s#/proc/uptime#$t/uptime#" \
    "$src" > "$t/install.sh"
for want in "^PATH=$t/bin:" "^CONF_DIR=$R/etc/cloudme-test\$" "^RUN_DIR=$R/tmp/cloudme-test\$" "^INIT=$R/etc/init.d/cloudme-test\$" \
            "^UCI_FILE=$R/etc/config/cloudme-test\$" "^OPKG_LISTS=$R/var/opkg-lists\$" "^CA_FILE=$R/etc/cloudme-test-extra-ca.pem\$"; do
  grep -q "$want" "$t/install.sh" || { echo "FAIL the installer no longer has a line that matches $want"; exit 1; }
done
# A copy that finds no setsid, as on OpenWrt 23.05 and older (the reader then detaches with
# start-stop-daemon -b).
sed 's/command -v setsid /command -v cmt-test-no-setsid /' "$t/install.sh" > "$t/install-nosetsid.sh"
grep -q 'command -v cmt-test-no-setsid ' "$t/install-nosetsid.sh" || { echo "FAIL the installer no longer looks for setsid"; exit 1; }
# The installer reads the process table from PROC_DIR: point it at the pretend /proc.
grep -q " $t/uptime " "$t/install.sh" || bad "the installer does not read /proc/uptime"
grep -q "^PROC_DIR=$R/proc\$" "$t/install.sh" || bad "the installer has no PROC_DIR line to point at the pretend /proc"

mkdir -p "$t/bin"
cat > "$t/bin/uclient-fetch" <<'EOF'
#!/bin/sh
# uclient-fetch -q -T SEC -O FILE URL: URL=<base>/dl/<path> is served from $CMT_C/www/<path>
out=""; url=""
while [ $# -gt 0 ]; do
	case "$1" in -O) out=$2; shift 2 ;; -T) shift 2 ;; -q) shift ;; *) url=$1; shift ;; esac
done
echo "fetch $url" >> "$CMT_C/fetch.log"
f="$CMT_C/www/${url#*/dl/}"
[ -f "$f" ] && cp "$f" "$out"
EOF
cat > "$t/bin/usign" <<'EOF'
#!/bin/sh
# usign -F -p FILE: the fingerprint
[ "$1 $2" = "-F -p" ] || exit 2
if [ -f "$CMT_C/usign.out" ]; then cat "$CMT_C/usign.out"; else echo 0123456789abcdef; fi
EOF
cat > "$t/bin/uci" <<'EOF'
#!/bin/sh
# A pretend uci: the config file is $CMT_R/etc/config/cloudme-test, one KEY=VALUE per line
# (KEY[]=VALUE for list entries), where KEY is cloudme-test.main[.option]. Every user of a
# router can read the arguments of a command: uci.log has them all.
db="$CMT_R/etc/config/cloudme-test"
echo "uci $*" >> "$CMT_C/uci.log"
[ "$1" = -q ] && shift
cmd=$1; shift
case "$cmd" in
batch)
	# lines "set KEY='VALUE'" on standard input
	while IFS= read -r l; do
		case "$l" in "set "*"='"*"'") ;; *) echo "uci stub: unsupported batch line: $l" >&2; exit 2 ;; esac
		k=${l#set }; k=${k%%=*}; v=${l#*=\'}; v=${v%\'}
		touch "$db"
		awk -v k="$k" 'index($0, k "=") != 1' "$db" > "$db.n" && cat "$db.n" > "$db" && rm -f "$db.n"
		printf '%s=%s\n' "$k" "$v" >> "$db"
	done ;;
set)
	k=${1%%=*}; v=${1#*=}
	touch "$db"
	# rewritten in place, as uci commit keeps the file's mode
	awk -v k="$k" 'index($0, k "=") != 1' "$db" > "$db.n" && cat "$db.n" > "$db" && rm -f "$db.n"
	printf '%s=%s\n' "$k" "$v" >> "$db" ;;
get)
	[ -f "$db" ] || exit 1
	r=$(awk -v k="$1" 'index($0, k "=") == 1 { print substr($0, length(k) + 2); f = 1; exit } END { exit !f }' "$db") || exit 1
	printf '%s\n' "$r" ;;
delete)
	[ -f "$db" ] || exit 1
	awk -v k="$1" 'index($0, k "=") != 1 && index($0, k "[]=") != 1' "$db" > "$db.n" && cat "$db.n" > "$db" && rm -f "$db.n" ;;
add_list)
	printf '%s[]=%s\n' "${1%%=*}" "${1#*=}" >> "$db" ;;
commit) echo "uci commit $*" >> "$CMT_C/events.log" ;;
*) exit 2 ;;
esac
EOF
cat > "$t/bin/jsonfilter" <<'EOF'
#!/bin/sh
# jsonfilter -s JSON -e @.key (all the installer uses); jq stands in for the real one
[ "$1" = -s ] && [ "$3" = -e ] || exit 2
k=${4#@.}
printf '%s' "$2" | jq -r --arg k "$k" 'if type == "object" and has($k) then .[$k] else empty end' 2>/dev/null
EOF
cat > "$t/bin/start-stop-daemon" <<'EOF'
#!/bin/sh
# start-stop-daemon -S -c USER -p PIDFILE -x PROGRAM -- ARGS: runs PROGRAM (as the test's own user
# here; the call is noted in ssd.log). The pid file must not exist. $CMT_C/ssd-swap, when there,
# runs first: the agent putting something else in the place of the status file between the
# installer's check and the read.
# start-stop-daemon -S -b -m -c USER -p PIDFILE -x PROGRAM -- ARGS (the reader without setsid):
# the same, in the background (stdio /dev/null), with the pid of PROGRAM written to PIDFILE; the
# call and the mode of the directory of PIDFILE are noted in ssd.log
if [ "$1 $2 $3" = "-S -b -m" ]; then
	[ "$4 $6 $8 ${10}" = "-c -p -x --" ] || { echo "start-stop-daemon stub: unsupported call: $*" >&2; exit 2; }
	u=$5 pidf=$7 prog=$9; shift 10
	[ ! -e "$pidf" ] || { echo "start-stop-daemon stub: the pid file $pidf exists" >&2; exit 1; }
	echo "detached $u $prog $* dir=$(stat -c %a "${pidf%/*}")" >> "$CMT_C/ssd.log"
	[ -f "$CMT_C/ssd-swap" ] && sh "$CMT_C/ssd-swap"
	"$prog" "$@" </dev/null >/dev/null 2>&1 &
	echo "$!" > "$pidf"
	exit 0
fi
[ "$1 $2 $4 $6 $8" = "-S -c -p -x --" ] || { echo "start-stop-daemon stub: unsupported call: $*" >&2; exit 2; }
u=$3 pidf=$5 prog=$7; shift 8
[ ! -e "$pidf" ] || { echo "start-stop-daemon stub: the pid file $pidf exists" >&2; exit 1; }
echo "$u $prog $*" >> "$CMT_C/ssd.log"
[ -f "$CMT_C/ssd-swap" ] && sh "$CMT_C/ssd-swap"
exec "$prog" "$@"
EOF
cat > "$t/bin/df" <<'EOF'
#!/bin/sh
# df -k /overlay and df -k /: the free space (KiB) is in $CMT_C/df-overlay and df-root
case "$2" in
/overlay) [ -f "$CMT_C/no-overlay" ] && exit 1; f=$(cat "$CMT_C/df-overlay") ;;
/) [ -f "$CMT_C/no-root" ] && exit 1; f=$(cat "$CMT_C/df-root" 2>/dev/null || echo 0) ;;
*) exit 1 ;;
esac
printf 'Filesystem           1K-blocks      Used Available Use%% Mounted on\n'
printf '/dev/x                  100000      1000 %9s   1%% %s\n' "$f" "$2"
EOF
cat > "$t/bin/id" <<'EOF'
#!/bin/sh
# id -u: root unless the case says otherwise; id -u cloudme-test: no such user (the installer then
# goes by the default uid 377) unless the case gives the user another uid in $CMT_C/agent-uid
if [ "$1" = -u ] && [ $# = 1 ]; then
	if [ -f "$CMT_C/not-root" ]; then echo 1000; else echo 0; fi
elif [ "$1" = -u ] && [ "$2" = cloudme-test ]; then
	[ -f "$CMT_C/agent-uid" ] || exit 1
	cat "$CMT_C/agent-uid"
else
	exec /usr/bin/id "$@"
fi
EOF
# cp and rm only note when they run while a pretend agent process is in the process table (the
# installer must have waited for it to leave), then do their job. fail-cp-keep: a copy into the
# directory of the saved copy fails, as when RAM is full.
cat > "$t/bin/cp" <<'EOF'
#!/bin/sh
"$CMT_T/alive" && echo cp-while-agent-running >> "$CMT_C/events.log"
if [ -f "$CMT_C/fail-cp-keep" ]; then
	for last; do :; done
	case "$last" in */cloudme-test-keep.*) echo "cp: write error: No space left on device" >&2; exit 1 ;; esac
fi
PATH=/usr/bin:/bin
exec cp "$@"
EOF
cat > "$t/bin/rm" <<'EOF'
#!/bin/sh
case "$*" in *cloudme-test/status.json*) "$CMT_T/alive" && echo rm-status-while-agent-running >> "$CMT_C/events.log" ;; esac
PATH=/usr/bin:/bin
exec rm "$@"
EOF
# alive: succeeds while a pretend process of the agent's user (uid 377, or the uid in $CMT_C/agent-uid)
# is in the pretend /proc; processes of other users do not count.
cat > "$t/alive" <<'EOF'
#!/bin/sh
uid=377
[ -f "$CMT_C/agent-uid" ] && uid=$(cat "$CMT_C/agent-uid")
grep -qE "^Uid:[[:space:]]+$uid[[:space:]]" "$CMT_R"/proc/[0-9]*/task/*/status 2>/dev/null
EOF
# fakeagent UID LIFE: a pretend agent process of user UID, as procd's stop leaves it: a real sleep
# process with an entry (Tgid, State, Uid lines) in the pretend /proc. After LIFE seconds it
# leaves on its own (event agent-exit); SIGKILL ends it sooner (event agent-killed). LIFE "stuck":
# SIGKILL ends the real process too, but its entry stays, like a process the kernel cannot finish.
# Returns once the entry is there; a watcher keeps running in the background.
cat > "$t/fakeagent" <<'EOF'
#!/bin/sh
if [ "$1" != --run ]; then
	ready="$CMT_C/fake.ready.$$"
	"$0" --run "$ready" "$@" </dev/null >/dev/null 2>&1 &
	i=0
	while [ ! -e "$ready" ] && [ "$i" -lt 200 ]; do sleep 0.05; i=$((i + 1)); done
	[ -e "$ready" ]
	exit $?
fi
ready=$2; uid=$3; life=$4
case "$life" in stuck) sec=60 ;; *) sec=$life ;; esac
sleep "$sec" &
a=$!
echo "$$" >> "$CMT_C/fake.pids"; echo "$a" >> "$CMT_C/fake.pids"
d="$CMT_R/proc/$a/task/$a"
mkdir -p "$d"
printf 'Name:\tcloudme-test\nState:\tS (sleeping)\nTgid:\t%s\nPid:\t%s\nUid:\t%s\t%s\t%s\t%s\n' "$a" "$a" "$uid" "$uid" "$uid" "$uid" > "$d/status"
: > "$ready"
wait "$a"
rc=$?
if [ "$rc" = 0 ]; then echo agent-exit >> "$CMT_C/events.log"; else echo agent-killed >> "$CMT_C/events.log"; fi
[ "$life" = stuck ] || rm -rf "$CMT_R/proc/$a"
EOF
# mktemp: fail-mktemp-keep makes the one for the saved copy fail (the others are the real one)
cat > "$t/bin/mktemp" <<'EOF'
#!/bin/sh
if [ -f "$CMT_C/fail-mktemp-keep" ]; then
	case "$*" in *cloudme-test-keep.*) echo "mktemp: Permission denied" >&2; exit 1 ;; esac
fi
PATH=/usr/bin:/bin
exec mktemp "$@"
EOF
cat > "$t/bin/chown" <<'EOF'
#!/bin/sh
echo "chown $*" >> "$CMT_C/chown.log"
[ ! -f "$CMT_C/fail-chown" ]
EOF
# logger and logread: the pretend system log is $CMT_C/syslog
cat > "$t/bin/logger" <<'EOF'
#!/bin/sh
# logger -t TAG MESSAGE
[ "$1" = -t ] || exit 2
echo "user.notice $2: $3" >> "$CMT_C/syslog"
EOF
cat > "$t/bin/logread" <<'EOF'
#!/bin/sh
cat "$CMT_C/syslog" 2>/dev/null
EOF
# opkg and apk: the packages are marker files; the two agent packages bring (and, when
# removed, take away) the init script and, like the real post-install and post-remove
# scripts, make or delete /etc/cloudme-test and the settings.
cat > "$t/bin/pm" <<'EOF'
#!/bin/sh
name=${0##*/}
echo "$name $*" >> "$CMT_C/events.log"
case "$name $1" in
"opkg update")
	# Writes the list of this feed into lists_dir (of /etc/opkg.conf, else /var/opkg-lists).
	# fail-update: another feed can not be reached (exit 1); fail-our-feed: this one can not
	# (exit 1, no list); bad-sig-our-feed: its list fails the signature check, and opkg deletes
	# it and still exits 0
	lists=$CMT_R/var/opkg-lists
	if [ -f "$CMT_R/etc/opkg.conf" ]; then lists=$(awk '$1 == "lists_dir" { d = $NF } END { print d }' "$CMT_R/etc/opkg.conf"); fi
	mkdir -p "$lists"
	rc=0
	if [ -f "$CMT_C/fail-update" ]; then echo "*** Failed to download the package list from https://mirror.example/other/Packages.gz"; rc=1; fi
	if [ -f "$CMT_C/fail-our-feed" ]; then
		echo "*** Failed to download the package list from $(sed -n 's/^src\/gz cloudme_test //p' "$CMT_R/etc/opkg/customfeeds.conf")/Packages.gz"; rc=1
	elif [ -f "$CMT_C/bad-sig-our-feed" ]; then
		echo "Signature check failed."; echo "Remove wrong Signature file."; rm -f "$lists/cloudme_test"
	else
		echo "Updated list of available packages in $lists/cloudme_test"; echo "Package: cloudme-test-agent" > "$lists/cloudme_test"
	fi
	exit "$rc" ;;
"apk update")
	# apk names each index it could not load in a warning and exits with their number.
	# fail-update: another feed; fail-our-feed: this one
	feed=$(grep '/dl/openwrt/apk/' "$CMT_R/etc/apk/repositories.d/customfeeds.list" 2>/dev/null | head -n 1)
	rc=0
	if [ -f "$CMT_C/fail-update" ]; then echo "WARNING: updating and opening https://mirror.example/other/packages.adb: network error"; rc=$((rc + 1)); fi
	if [ -f "$CMT_C/fail-our-feed" ]; then echo "WARNING: updating and opening $feed: network error"; rc=$((rc + 1)); fi
	echo "OK: 123 distinct packages available"; exit "$rc" ;;
"apk policy")
	# the feeds a package comes from: this one, unless it was not loaded (fail-our-feed, no-policy)
	echo "$2 policy:"
	if [ ! -f "$CMT_C/fail-our-feed" ] && [ ! -f "$CMT_C/no-policy" ]; then
		echo "  0.1.0-r1:"
		echo "    $(grep '/dl/openwrt/apk/' "$CMT_R/etc/apk/repositories.d/customfeeds.list" | head -n 1)"
	fi
	exit 0 ;;
"opkg list-installed") [ -f "$CMT_C/inst/$2" ] && echo "$2 - 1.0.0-1"; exit 0 ;;
"apk info") [ "$2" = -e ] && [ -f "$CMT_C/inst/$3" ]; exit $? ;;
"opkg install" | "apk add")
	"$CMT_T/alive" && echo pm-while-agent-running >> "$CMT_C/events.log"
	# signal-on-install holds a signal name: the installer receives it while the package is being installed (once)
	if [ -f "$CMT_C/signal-on-install" ] && [ "$2" = cloudme-test-agent-tmp ]; then
		sig=$(cat "$CMT_C/signal-on-install"); rm -f "$CMT_C/signal-on-install"; kill -"$sig" "$PPID"
	fi
	if [ -f "$CMT_C/fail-install-$2" ]; then echo "Collected errors: cannot install $2" >&2; exit 255; fi
	: > "$CMT_C/inst/$2"
	case "$2" in
	cloudme-test-agent | cloudme-test-agent-tmp)
		cp "$CMT_T/init.stub" "$CMT_R/etc/init.d/cloudme-test"; chmod +x "$CMT_R/etc/init.d/cloudme-test"
		# like the real script: a link of the owner's is left as it is
		[ -L "$CMT_R/etc/cloudme-test" ] || mkdir -p "$CMT_R/etc/cloudme-test/state"
		[ -f "$CMT_R/etc/config/cloudme-test" ] || printf 'cloudme-test.main=agent\ncloudme-test.main.enabled=1\ncloudme-test.main.token=\n' > "$CMT_R/etc/config/cloudme-test" ;;
	esac
	exit 0 ;;
"opkg remove" | "apk del")
	"$CMT_T/alive" && echo pm-while-agent-running >> "$CMT_C/events.log"
	# fail-remove-PKG: the removal fails before it does anything; fail-remove-half-PKG: it fails after
	# the package and its files are gone
	if [ -f "$CMT_C/fail-remove-$2" ]; then echo "Collected errors: cannot remove $2" >&2; exit 255; fi
	rm -f "$CMT_C/inst/$2"
	case "$2" in
	cloudme-test-agent | cloudme-test-agent-tmp)
		rm -f "$CMT_R/etc/init.d/cloudme-test"
		rm -rf "$CMT_R/etc/cloudme-test" "$CMT_R/tmp/cloudme-test" "$CMT_R/etc/config/cloudme-test" "$CMT_R/etc/cloudme-test-extra-ca.pem" ;;
	esac
	if [ -f "$CMT_C/fail-remove-half-$2" ]; then echo "Collected errors: $2 postrm failed" >&2; exit 255; fi
	exit 0 ;;
esac
exit 2
EOF
ln -s pm "$t/bin/opkg"; ln -s pm "$t/bin/apk"
cat > "$t/init.stub" <<'EOF'
#!/bin/sh
echo "init $1" >> "$CMT_C/events.log"
case "$1" in
stop)
	# agent-linger holds "UID LIFE" (see fakeagent): the agent was sent SIGTERM, as procd's stop does,
	# and keeps running; this stop leaves such a process behind (once)
	if [ -f "$CMT_C/agent-linger" ]; then
		set -- $(cat "$CMT_C/agent-linger"); rm -f "$CMT_C/agent-linger"
		"$CMT_T/fakeagent" "$1" "$2"
	fi ;;
start)
	# signal-on-start holds a signal name: the installer receives it as the service is started (once)
	if [ -f "$CMT_C/signal-on-start" ]; then sig=$(cat "$CMT_C/signal-on-start"); rm -f "$CMT_C/signal-on-start"; kill -"$sig" "$PPID"; fi
	cp "$CMT_R/etc/config/cloudme-test" "$CMT_C/uci-at-start"
	# the real init script hands the token to the agent in a file (with an old ujail, jail-conf-all,
	# every setting), which the jail keeps open: jail-view is a second name of that file
	mkdir -p "$CMT_R/var/run"; rm -f "$CMT_R/var/run/cloudme-test-jail.conf" "$CMT_C/jail-view"
	tok=$(sed -n 's/^cloudme-test.main.token=//p' "$CMT_R/etc/config/cloudme-test")
	if [ -n "$tok" ] || [ -f "$CMT_C/jail-conf-all" ]; then
		{
			if [ -f "$CMT_C/jail-conf-all" ]; then echo "CMT_TZ_OFFSET='+0000'"; fi
			if [ -n "$tok" ]; then echo "CMT_TOKEN='$tok'"; fi
			if [ -f "$CMT_C/jail-conf-all" ]; then echo "CMT_LOG_LEVEL='info'"; fi
		} > "$CMT_R/var/run/cloudme-test-jail.conf"
		chmod 0640 "$CMT_R/var/run/cloudme-test-jail.conf"
		ln "$CMT_R/var/run/cloudme-test-jail.conf" "$CMT_C/jail-view"
	fi
	[ -f "$CMT_R/etc/cloudme-test/identity.json" ] && echo identity-present-at-start >> "$CMT_C/events.log"
	[ -e "$CMT_R/tmp/cloudme-test/status.json" ] && echo stale-status-present >> "$CMT_C/events.log"
	mkdir -p "$CMT_R/tmp/cloudme-test"
	[ -f "$CMT_C/agent-status" ] && cp "$CMT_C/agent-status" "$CMT_R/tmp/cloudme-test/status.json"
	if [ -f "$CMT_C/agent-fifo" ]; then rm -f "$CMT_R/tmp/cloudme-test/status.json"; mkfifo "$CMT_R/tmp/cloudme-test/status.json"; fi
	# on-start: a script the service's start runs (once per start)
	[ -f "$CMT_C/on-start" ] && sh "$CMT_C/on-start"
	# agent-on-start holds "UID LIFE" (see fakeagent): the service's start leaves an agent process
	if [ -f "$CMT_C/agent-on-start" ]; then
		set -- $(cat "$CMT_C/agent-on-start")
		"$CMT_T/fakeagent" "$1" "$2"
	fi
	# jail-broken: procd's ujail can not start the agent, as on OpenWrt 21.02 with a program
	# without a dynamic section: each jail logs its errors (syslog, and procd's copy of its
	# stderr under the agent's name) and the agent never runs. The file holds the process ids
	# of the jails (the start and procd's restarts); jail-other: the same from another service.
	if [ -f "$CMT_C/jail-broken" ]; then
		for p in $(cat "$CMT_C/jail-broken"); do
			for m in "failed to load the .dynamic section from /usr/bin/cloudme-test-agent" "failed to load dependencies"; do
				echo "user.err : jail: $m" >> "$CMT_C/syslog"
				printf 'daemon.err cloudme-test-agent[%s]: jail: %s\033[31m\n' "$p" "$m" >> "$CMT_C/syslog"
			done
		done
	fi
	if [ -f "$CMT_C/jail-other" ]; then
		printf '%s\n' "daemon.err other-svc[7]: jail: failed to load dependencies" "daemon.err other-svc[8]: jail: failed to load dependencies" >> "$CMT_C/syslog"
	fi ;;
esac
exit 0
EOF
chmod +x "$t"/bin/* "$t/init.stub" "$t/alive" "$t/fakeagent"

CONNECTED='{"version":"v0.1.0","node_id":"n-123","platform":"openwrt","phase":"connected","connected":true,"updated_unix_ms":1}'
db="$R/etc/config/cloudme-test"
renv=()

# newcase DISTRIB_ARCH [FREE_KIB]: a router that has nothing of ours installed
newcase() {
  reap_fakes
  rm -rf "${R:?}" "${C:?}"
  mkdir -p "$R/etc/init.d" "$R/etc/opkg" "$R/etc/config" "$R/tmp" "$R/var/opkg-lists" "$R/proc/self" "$C/www/keys" "$C/inst"
  printf "DISTRIB_ID='OpenWrt'\nDISTRIB_ARCH='%s'\n" "$1" > "$R/etc/openwrt_release"
  echo "${2:-20000}" > "$C/df-overlay"
  : > "$C/events.log"
  printf 'untrusted comment: test key\nRWQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==\n' > "$C/www/keys/cloudme-test-opkg.pub"
  printf -- '-----BEGIN PUBLIC KEY-----\nMFkwEwYHKoZIzj0CAQ\n-----END PUBLIC KEY-----\n' > "$C/www/keys/cloudme-test-apk.pem"
  printf -- '-----BEGIN CERTIFICATE-----\nMIIBtest\n-----END CERTIFICATE-----\n' > "$t/ca.pem"
  echo ROOT-SECRET > "$t/secret"
  renv=()
}
# run ARGS...: the installer; its exit status is in $rc, its output in $C/out. A hang
# (a FIFO opened, a prompt) is cut off after a minute and counts as a failure.
run() {
  rc=0
  env CMT_T="$t" CMT_C="$C" CMT_R="$R" CMT_INSTALL_WAIT_SEC="${WAIT:-3}" "${renv[@]}" timeout 60 sh "${INSTALLER:-$t/install.sh}" "$@" > "$C/out" 2>&1 || rc=$?
  [ "$rc" != 124 ] || bad "the installer hung: $*"
}
rc_is() { [ "$rc" = "$1" ] || bad "$2: exit $rc, want $1; output: $(tr '\n' '|' < "$C/out")"; }
fake_agent() { env CMT_T="$t" CMT_C="$C" CMT_R="$R" "$t/fakeagent" "$@"; } # UID LIFE: see fakeagent
out_has() { grep -qF -- "$1" "$C/out" || bad "$2: the output lacks '$1'; output: $(tr '\n' '|' < "$C/out")"; }
out_lacks() { ! grep -qF -- "$1" "$C/out" || bad "$2: the output has '$1'"; }
has() { grep -qxF -- "$2" "$1" 2>/dev/null || bad "$3: $1 lacks the line '$2'"; }
lacks() { ! grep -qxF -- "$2" "$1" 2>/dev/null || bad "$3: $1 has the line '$2'"; }
count() { [ "$(grep -cxF -- "$2" "$1" 2>/dev/null || true)" = "$3" ] || bad "$4: $1 has '$2' $(grep -cxF -- "$2" "$1" 2>/dev/null || true) times, want $3"; }
ev() { cat "$C/events.log"; }
event() { has "$C/events.log" "$1" "$2"; }
no_event() { lacks "$C/events.log" "$1" "$2"; }
order() { # events that must have happened in this order (first occurrence of each)
  local prev=0 e n
  for e in "$@"; do
    n=$(grep -nxF -- "$e" "$C/events.log" | head -n 1 | cut -d: -f1 || true)
    if [ -z "$n" ] || [ "$n" -le "$prev" ]; then bad "event '$e' is missing or out of order; events: $(ev | tr '\n' '|')"; return 0; fi
    prev=$n
  done
}
untouched() { # NAME [FILES]: nothing was changed in the pretend root: only FILES (default 1: openwrt_release) exist
  [ "$(find "$R" -type f | wc -l | tr -d ' ')" = "${2:-1}" ] || bad "$1: the installer changed files: $(find "$R" -type f | tr '\n' ' ')"
  [ ! -s "$C/events.log" ] || bad "$1: the installer ran tools: $(ev | tr '\n' '|')"
}
keepdir() { find "$R/tmp" -maxdepth 1 -name 'cloudme-test-keep.*' 2>/dev/null | head -n 1 || true; } # the saved copy of a swap, if one is left
no_keep() { [ -z "$(keepdir)" ] || bad "$1: a saved copy is left behind: $(keepdir)"; }
# swap_setup: a connected flash install whose agent has an identity, traffic counters and a setting of its own
swap_setup() {
  newcase mipsel_24kc 20000
  echo "$CONNECTED" > "$C/agent-status"
  run --token T1; rc_is 0 "$1 setup"
  echo SECRET-IDENTITY > "$R/etc/cloudme-test/identity.json"; echo '{"day":1}' > "$R/etc/cloudme-test/state/traffic.json"
  echo 'cloudme-test.main.traffic_month_mb=777' >> "$db"
  : > "$C/events.log"
}
swap_kept() { # NAME: the swap left the identity, the counters and the setting where they were
  [ "$(cat "$R/etc/cloudme-test/identity.json" 2>/dev/null)" = SECRET-IDENTITY ] || bad "$1: the identity is not where it was"
  [ "$(cat "$R/etc/cloudme-test/state/traffic.json" 2>/dev/null)" = '{"day":1}' ] || bad "$1: the traffic counters are not where they were"
  has "$db" "cloudme-test.main.traffic_month_mb=777" "$1: the owner's setting"
}

# ---- 1. arguments: refused with status 2 before anything happens
newcase mipsel_24kc
nl=$'\n'
refused() { # DESCRIPTION ARGS...: exit status 2, nothing touched
  local d=$1; shift
  run "$@"; rc_is 2 "$d"
}
refused "unknown option name" --set bogus=1
refused "--set without =" --set token
refused "--set allowed_kinds with a ;" --set 'allowed_kinds=ping;rm'
refused "--set value with a newline" --set "max_concurrency=4${nl}enabled=0"
refused "--set name with a newline" --set "enabled${nl}x=1"
refused "--set name with a blank (the whitelist must not match it)" --set "enabled token=x"
refused "--set name with a blank, one word" --set "enabled 1=x"
refused "--set with a control character" --set "token=$(printf 'a\rb')"
refused "--set token with a quote" --set "token=a'b"
refused "--set without a name" --set "=x"
refused "token with a newline" --token "a${nl}b"
refused "token with a blank" --token "a b"
refused "--token without a value" --token
refused "--token-file without a value" --token-file
refused "missing token file" --token-file "$t/missing"
printf '\nTOK\n' > "$t/token"; refused "token file with an empty first line" --token-file "$t/token"
echo 'a b' > "$t/token"; refused "token file with a blank in the token" --token-file "$t/token"
echo TOK > "$t/token"; refused "--token and --token-file" --token TOK --token-file "$t/token"
refused "--mode fast" --mode fast
refused "--mode without a value" --mode
refused "unknown option" --bogus
refused "http base" --base-url http://x.example
refused "base with a query" --base-url 'https://x.example/?a=b'
refused "base with a blank" --base-url 'https://x y'
refused "missing extra CA" --extra-ca "$t/missing.pem"
refused "extra CA without a certificate" --extra-ca "$t/secret"
run --help; rc_is 0 "--help"; out_has "--uninstall" "--help"
untouched "bad arguments"

# ---- 2. --print-arch reads DISTRIB_ARCH; the test variable is for --print-arch only
newcase mipsel_24kc
run --print-arch; rc_is 0 "print-arch"; [ "$(cat "$C/out")" = mipsle_softfloat ] || bad "print-arch: $(cat "$C/out")"
renv=(CMT_TEST_DISTRIB_ARCH=riscv64_riscv64); run --print-arch; [ "$(cat "$C/out")" = riscv64 ] || bad "print-arch with CMT_TEST_DISTRIB_ARCH: $(cat "$C/out")"
printf "DISTRIB_ARCH='arm_xscale'\n" > "$R/etc/openwrt_release"
renv=(); run --print-arch; rc_is 1 "unsupported architecture"; out_has "unsupported router architecture arm_xscale" "unsupported architecture"
rm -f "$R/etc/openwrt_release"; run --print-arch; rc_is 1 "not OpenWrt"; out_has "not OpenWrt" "not OpenWrt"

# ---- 3. not root, unsupported architecture, not OpenWrt: nothing is changed
newcase mipsel_24kc; : > "$C/not-root"; run --token T; rc_is 1 "not root"; out_has "run as root" "not root"; untouched "not root"
newcase arm_xscale; run --token T; rc_is 1 "unsupported architecture install"; out_has "unsupported router architecture" "unsupported install"; untouched "unsupported install"
newcase mipsel_24kc; rm -f "$R/etc/openwrt_release"; run --token T; rc_is 1 "not OpenWrt install"; untouched "not OpenWrt install" 0

# ---- 4. a fresh opkg install on a router with room: the flash variant, the feed and the
#         key, the settings written before the agent starts, the token forgotten
newcase mipsel_24kc 20000
echo "$CONNECTED" > "$C/agent-status"
renv=(CMT_TEST_DISTRIB_ARCH=x86_64) # the test variable must not steer an install
run --token TOK123
rc_is 0 "fresh install"; out_has "connected as node n-123" "fresh install"
has "$R/etc/opkg/customfeeds.conf" "src/gz cloudme_test https://www.cloud.me/dl/openwrt/ipk/mipsle_softfloat" "feed line"
[ "$(cat "$R/etc/opkg/cloudme-test.keyid")" = 0123456789abcdef ] || bad "keyid file: $(cat "$R/etc/opkg/cloudme-test.keyid")"
cmp -s "$C/www/keys/cloudme-test-opkg.pub" "$R/etc/opkg/keys/0123456789abcdef" || bad "the opkg key is not in /etc/opkg/keys/<fingerprint>"
has "$C/fetch.log" "fetch https://www.cloud.me/dl/keys/cloudme-test-opkg.pub" "key url"
event "opkg install cloudme-test-agent" "flash variant"; no_event "opkg install cloudme-test-agent-tmp" "flash variant"
order "opkg update" "opkg install cloudme-test-agent" "uci commit cloudme-test" "init stop" "init enable" "init start"
no_event stale-status-present "fresh install"
has "$C/uci-at-start" "cloudme-test.main.token=TOK123" "token in the settings at start"
has "$C/uci-at-start" "cloudme-test.main.enabled=1" "enabled at start"
lacks "$C/uci-at-start" "cloudme-test.main.center=https://www.cloud.me" "default center is not written"
[ "$(grep -c '^cloudme-test.main.token=' "$db")" = 0 ] || bad "the token is still in the settings after the agent connected: $(cat "$db")"
# the token is never an argument of a command, and the file the jail holds has it no more
no_token_args() { ! grep -qF -- "$1" "$C/uci.log" "$C/events.log" || bad "$2: the token is an argument of a command: $(grep -hF -- "$1" "$C/uci.log" "$C/events.log" | tr '\n' '|')"; }
no_token_args TOK123 "fresh install"
{ [ -f "$C/jail-view" ] && [ ! -s "$C/jail-view" ]; } || bad "the used token is still in the file the jail holds: $(cat "$C/jail-view" 2>&1)"
[ "$(stat -c '%a %i' "$R/var/run/cloudme-test-jail.conf")" = "640 $(stat -c %i "$C/jail-view")" ] || bad "the jail's file was not changed in place, or its mode: $(stat -c '%a %i' "$R/var/run/cloudme-test-jail.conf")"
[ ! -e "$R/etc/cloudme-test-extra-ca.pem" ] || bad "an extra CA appeared without --extra-ca"

# the token from a file: the same, and no command has it as an argument
newcase mipsel_24kc 20000
echo "$CONNECTED" > "$C/agent-status"
printf ' TOKF789 \r\nsecond line\n' > "$t/token"; chmod 0600 "$t/token"
run --token-file "$t/token"
rc_is 0 "token file"; out_has "connected as node n-123" "token file"; out_lacks "can read" "token file"
has "$C/uci-at-start" "cloudme-test.main.token=TOKF789" "token file: the token in the settings at start"
no_token_args TOKF789 "token file"
[ "$(grep -c '^cloudme-test.main.token=' "$db")" = 0 ] || bad "token file: the token is still in the settings"
[ "$(wc -l < "$t/token")" = 2 ] || bad "token file: the owner's file was changed"
chmod 0644 "$t/token"; run --token-file "$t/token"
rc_is 0 "token file others can read"; out_has "every user of this router can read $t/token" "token file others can read"

# ---- 5. a second run: the feed line stays one, the installed variant is kept although the
#         flash has less room now, nothing is removed
echo 3000 > "$C/df-overlay"; : > "$C/events.log"
run
rc_is 0 "rerun"; out_has "keeping the installed flash variant" "rerun"
count "$R/etc/opkg/customfeeds.conf" "src/gz cloudme_test https://www.cloud.me/dl/openwrt/ipk/mipsle_softfloat" 1 "rerun"
no_event "opkg remove cloudme-test-agent" "rerun"; no_event "opkg install cloudme-test-agent-tmp" "rerun"
# a token given as an option is no argument of a command either; with an old ujail the other settings stay in the jail's file
: > "$C/jail-conf-all"
run --set token=TOK456; rc_is 0 "token as an option"; has "$C/uci-at-start" "cloudme-test.main.token=TOK456" "token as an option"; no_token_args TOK456 "token as an option"
[ "$(cat "$C/jail-view")" = "$(printf "CMT_TZ_OFFSET='+0000'\nCMT_LOG_LEVEL='info'")" ] || bad "the jail's file after the token was used: $(cat "$C/jail-view")"
rm -f "$C/jail-conf-all"
# a customfeeds.conf without a final newline still gets its line on a line of its own
printf 'src/gz other https://mirror.example/x' > "$R/etc/opkg/customfeeds.conf"
run; rc_is 0 "no final newline"
has "$R/etc/opkg/customfeeds.conf" "src/gz other https://mirror.example/x" "no final newline"
has "$R/etc/opkg/customfeeds.conf" "src/gz cloudme_test https://www.cloud.me/dl/openwrt/ipk/mipsle_softfloat" "no final newline"

# the feed has a new key: the one an earlier run put there is not trusted any more; keys of others stay
echo 'untrusted comment: of another feed' > "$R/etc/opkg/keys/00000000000000aa"
echo fedcba9876543210 > "$C/usign.out"
run; rc_is 0 "new feed key"
[ "$(cd "$R/etc/opkg/keys" && echo *)" = "00000000000000aa fedcba9876543210" ] || bad "new feed key: /etc/opkg/keys holds $(cd "$R/etc/opkg/keys" && echo *)"
[ "$(cat "$R/etc/opkg/cloudme-test.keyid")" = fedcba9876543210 ] || bad "new feed key: keyid file $(cat "$R/etc/opkg/cloudme-test.keyid")"
run; rc_is 0 "same feed key"; [ -f "$R/etc/opkg/keys/fedcba9876543210" ] || bad "the feed key was deleted by a run with the same key"
run --uninstall; rc_is 0 "new feed key: uninstall"
[ "$(cd "$R/etc/opkg/keys" && echo *)" = 00000000000000aa ] || bad "new feed key: the uninstall left $(cd "$R/etc/opkg/keys" && echo *)"

# ---- 6. little flash: the RAM variant; another base, an extra CA and --set values
newcase mipsel_24kc 5000
echo "$CONNECTED" > "$C/agent-status"
run --token TOK9 --base-url https://test.example:8443/ --extra-ca "$t/ca.pem" --set clock_wait_sec=5 --set traffic_month_mb=30720 \
    --set allowed_kinds=ping,dns --set log_level=debug
rc_is 0 "RAM variant"; out_has "5000 KiB free" "RAM variant"
event "opkg install cloudme-test-agent-tmp" "RAM variant"; no_event "opkg install cloudme-test-agent" "RAM variant"
has "$R/etc/opkg/customfeeds.conf" "src/gz cloudme_test https://test.example:8443/dl/openwrt/ipk/mipsle_softfloat" "feed of another base"
has "$C/fetch.log" "fetch https://test.example:8443/dl/keys/cloudme-test-opkg.pub" "key of another base"
for l in "cloudme-test.main.center=https://test.example:8443" "cloudme-test.main.fallback_url=wss://test.example:8443/v1/ws" \
         "cloudme-test.main.dl_base=https://test.example:8443/dl" "cloudme-test.main.extra_ca=$R/etc/cloudme-test-extra-ca.pem" \
         "cloudme-test.main.clock_wait_sec=5" "cloudme-test.main.traffic_month_mb=30720" "cloudme-test.main.log_level=debug" \
         "cloudme-test.main.allowed_kinds[]=ping" "cloudme-test.main.allowed_kinds[]=dns" "cloudme-test.main.token=TOK9"; do
  has "$C/uci-at-start" "$l" "settings at start"
done
cmp -s "$t/ca.pem" "$R/etc/cloudme-test-extra-ca.pem" || bad "the extra CA is not in /etc/cloudme-test-extra-ca.pem"
[ "$(stat -c %a "$R/etc/cloudme-test-extra-ca.pem")" = 644 ] || bad "extra CA mode $(stat -c %a "$R/etc/cloudme-test-extra-ca.pem")"
[ -z "$(find "$R/etc/cloudme-test" -type f)" ] || bad "the installer wrote into the agent's directory: $(find "$R/etc/cloudme-test" -type f)"
[ ! -e "$R/etc/cloudme-test-extra-ca.pem.new" ] || bad "a half-written extra CA was left behind"
# a second --set of a list option replaces it, and --mode auto on the next run keeps the RAM variant
run --set allowed_kinds=http
rc_is 0 "list option again"; count "$db" "cloudme-test.main.allowed_kinds[]=http" 1 "list option again"; lacks "$db" "cloudme-test.main.allowed_kinds[]=ping" "list option again"
out_has "keeping the installed RAM variant" "rerun of the RAM variant"

# ---- 7. a planted extra-ca path is not followed: the CA goes to a root-owned file even
#         when the agent's directory holds a link of that name
newcase mipsel_24kc 5000
echo "$CONNECTED" > "$C/agent-status"
mkdir -p "$R/etc/cloudme-test"; ln -s "$t/secret" "$R/etc/cloudme-test/extra-ca.pem"
run --base-url https://test.example --extra-ca "$t/ca.pem"
rc_is 0 "planted extra-ca link"; [ "$(cat "$t/secret")" = ROOT-SECRET ] || bad "a link in the agent's directory was written through"

# ---- 8. apk: the key file, the repository line, apk add, and the LuCI page
newcase aarch64_cortex-a53 20000
mkdir -p "$R/etc/apk"; echo "$CONNECTED" > "$C/agent-status"
run --token T --luci
rc_is 0 "apk install"
has "$R/etc/apk/repositories.d/customfeeds.list" "https://www.cloud.me/dl/openwrt/apk/arm64/packages.adb" "apk repository line"
cmp -s "$C/www/keys/cloudme-test-apk.pem" "$R/etc/apk/keys/cloudme-test-apk.pem" || bad "the apk key is not in /etc/apk/keys/cloudme-test-apk.pem"
order "apk update" "apk add cloudme-test-agent" "apk add luci-app-cloudme-test" "uci commit cloudme-test" "init start"
no_event "opkg update" "apk install"
[ ! -e "$R/etc/opkg/cloudme-test.keyid" ] || bad "apk install wrote an opkg key id"
run; rc_is 0 "apk rerun"; count "$R/etc/apk/repositories.d/customfeeds.list" "https://www.cloud.me/dl/openwrt/apk/arm64/packages.adb" 1 "apk rerun"

# ---- 9. feed problems stop the install before any package is touched
newcase mipsel_24kc; rm -f "$C/www/keys/cloudme-test-opkg.pub"
run --token T; rc_is 1 "no key"; out_has "cannot download the feed key" "no key"; no_event "opkg install cloudme-test-agent" "no key"
newcase mipsel_24kc; echo "../../x" > "$C/usign.out"
run --token T; rc_is 1 "bad fingerprint"; out_has "invalid feed key fingerprint" "bad fingerprint"; [ ! -e "$R/etc/x" ] || bad "a fingerprint with a path was used"
# The update: this feed must have been loaded. A feed of others that is down (common on
# routers) only gives a warning, with the package manager's output.
newcase mipsel_24kc; : > "$C/fail-our-feed"
run --token T; rc_is 1 "our feed fails"; out_has "opkg update failed for the Cloud.me Test feed" "our feed fails"
out_has "Failed to download the package list" "our feed fails (the output of opkg is shown)"
no_event "opkg install cloudme-test-agent" "our feed fails"
newcase mipsel_24kc; echo "$CONNECTED" > "$C/agent-status"; : > "$C/fail-update"
run --token T; rc_is 0 "another feed fails"; out_has "the Cloud.me Test feed was loaded" "another feed fails"
out_has "mirror.example/other" "another feed fails (the output of opkg is shown)"; event "opkg install cloudme-test-agent" "another feed fails"
newcase mipsel_24kc; : > "$C/fail-update"; : > "$C/fail-our-feed"
run --token T; rc_is 1 "both feeds fail"; out_has "opkg update failed for the Cloud.me Test feed" "both feeds fail"; no_event "opkg install cloudme-test-agent" "both feeds fail"
# opkg deletes a list whose signature is wrong and exits 0; a list an earlier update left does not count
newcase mipsel_24kc; : > "$C/bad-sig-our-feed"; echo 'Package: old' > "$R/var/opkg-lists/cloudme_test"
run --token T; rc_is 1 "bad signature"; out_has "opkg update failed for the Cloud.me Test feed" "bad signature"
no_event "opkg install cloudme-test-agent" "bad signature"
# the lists are where lists_dir of /etc/opkg.conf says (extroot setups move them to the flash)
newcase mipsel_24kc; echo "$CONNECTED" > "$C/agent-status"
printf 'dest root /\nlists_dir ext %s\n' "$R/var/lists2" > "$R/etc/opkg.conf"
run --token T; rc_is 0 "lists_dir"; [ -s "$R/var/lists2/cloudme_test" ] || bad "lists_dir: no list of the feed in $R/var/lists2"
run --uninstall; rc_is 0 "uninstall with lists_dir"; [ ! -e "$R/var/lists2/cloudme_test" ] || bad "the uninstall left the list in lists_dir"
# apk: a warning that names this feed's index, or no sign of the feed in apk policy, stops the install
newcase aarch64_cortex-a53; mkdir -p "$R/etc/apk"; : > "$C/fail-our-feed"
run --token T; rc_is 1 "apk: our feed fails"; out_has "apk update failed for the Cloud.me Test feed" "apk: our feed fails"
out_has "network error" "apk: our feed fails (the output of apk is shown)"; no_event "apk add cloudme-test-agent" "apk: our feed fails"
newcase aarch64_cortex-a53; mkdir -p "$R/etc/apk"; echo "$CONNECTED" > "$C/agent-status"; : > "$C/fail-update"
run --token T; rc_is 0 "apk: another feed fails"; out_has "the Cloud.me Test feed was loaded" "apk: another feed fails"
out_has "mirror.example/other" "apk: another feed fails (the output of apk is shown)"; event "apk add cloudme-test-agent" "apk: another feed fails"
newcase aarch64_cortex-a53; mkdir -p "$R/etc/apk"; : > "$C/fail-update"; : > "$C/no-policy"
run --token T; rc_is 1 "apk: another feed fails, this one is not offered"; out_has "was not loaded" "apk: this feed not offered"
no_event "apk add cloudme-test-agent" "apk: this feed not offered"
newcase mipsel_24kc; : > "$C/no-overlay"; : > "$C/no-root"
run --token T; rc_is 1 "no free space figure"; out_has "cannot tell how much flash space is free" "no free space figure"
newcase mipsel_24kc; : > "$C/no-overlay"; echo 20000 > "$C/df-root"; echo "$CONNECTED" > "$C/agent-status"
run --token T; rc_is 0 "no /overlay: the root file system counts"; event "opkg install cloudme-test-agent" "no /overlay"

# ---- 10. swapping the variants: identity and settings kept; only plain files taken from
#          the agent's directory; the agent is stopped first
newcase mipsel_24kc 20000
echo "$CONNECTED" > "$C/agent-status"
run --token T1; rc_is 0 "swap setup"
echo 'cloudme-test.main.traffic_month_mb=777' >> "$db"
ae="$R/etc/cloudme-test"
echo SECRET-IDENTITY > "$ae/identity.json"
ln "$t/secret" "$ae/state/traffic.json"           # a second name for a file of root's
mkfifo "$ae/state/bootstrap.json"                  # would block a reader for good
echo junk > "$ae/junk"; ln -s "$t/secret" "$ae/evil"; mkdir "$ae/dir"; echo x > "$ae/dir/f"
: > "$C/events.log"; : > "$C/chown.log"
run --mode tmp
rc_is 0 "flash to RAM"
event "opkg install cloudme-test-agent-tmp" "swap"
order "init stop" "opkg remove cloudme-test-agent" "opkg install cloudme-test-agent-tmp" "uci commit cloudme-test" "init start"
[ "$(cat "$ae/identity.json")" = SECRET-IDENTITY ] || bad "the identity did not survive the swap"
[ "$(stat -c %a "$ae/identity.json")" = 600 ] || bad "identity.json mode $(stat -c %a "$ae/identity.json"), want 600"
has "$C/chown.log" "chown -h cloudme-test:cloudme-test $ae/identity.json" "identity handed to the agent"
for n in state/traffic.json state/bootstrap.json junk evil dir; do [ ! -e "$ae/$n" ] && [ ! -L "$ae/$n" ] || bad "$n was carried over"; done
! grep -rq ROOT-SECRET "$ae" || bad "a hard link to a file of root's was copied into the agent's directory"
has "$db" "cloudme-test.main.traffic_month_mb=777" "owner's settings after the swap"
has "$db" "cloudme-test.main.enabled=1" "enabled after the swap"
[ "$(cat "$t/secret")" = ROOT-SECRET ] || bad "the root file was changed"
# and back, now with plain state files; a link in place of state/ keeps its files out
echo '{"day":1}' > "$ae/state/traffic.json"; echo '{"boot":1}' > "$ae/state/bootstrap.json"
: > "$C/chown.log"
run --mode flash
rc_is 0 "RAM to flash"; event "opkg install cloudme-test-agent" "swap back"; event "opkg remove cloudme-test-agent-tmp" "swap back"
[ "$(cat "$ae/state/traffic.json")" = '{"day":1}' ] || bad "traffic.json did not survive"
[ "$(cat "$ae/state/bootstrap.json")" = '{"boot":1}' ] || bad "bootstrap.json did not survive"
[ "$(stat -c %a "$ae/state/traffic.json")" = 600 ] || bad "traffic.json mode $(stat -c %a "$ae/state/traffic.json")"
for n in identity.json state/traffic.json state/bootstrap.json; do has "$C/chown.log" "chown -h cloudme-test:cloudme-test $ae/$n" "$n handed to the agent"; done
! grep -q -- ' -R\| -[a-zA-Z]*R' "$C/chown.log" || bad "a recursive chown: $(cat "$C/chown.log")"
mkdir -p "$t/elsewhere"; echo '{"x":1}' > "$t/elsewhere/traffic.json"; rm -rf "$ae/state"; ln -s "$t/elsewhere" "$ae/state"
run --mode tmp
rc_is 0 "state is a link"; [ "$(cat "$ae/identity.json")" = SECRET-IDENTITY ] || bad "the identity did not survive with state/ a link"
[ ! -L "$ae/state" ] && [ ! -e "$ae/state/traffic.json" ] || bad "state/ was carried over as a link"
[ "$(cat "$t/elsewhere/traffic.json")" = '{"x":1}' ] || bad "what the link pointed to was changed"

# the extra CA, which removing a package deletes with the settings that name it, is there again after a
# swap, after one that failed, and through the commands of the notice when nothing can be installed
for how in works fails double; do
  newcase mipsel_24kc 20000
  echo "$CONNECTED" > "$C/agent-status"
  run --token T --base-url https://test.example --extra-ca "$t/ca.pem"; rc_is 0 "extra CA and swap ($how): setup"
  [ "$how" = works ] || : > "$C/fail-install-cloudme-test-agent-tmp"
  [ "$how" != double ] || : > "$C/fail-install-cloudme-test-agent"
  run --mode tmp --base-url https://test.example
  if [ "$how" = works ]; then rc_is 0 "extra CA and swap"; else rc_is 1 "extra CA and swap ($how)"; fi
  if [ "$how" = double ]; then
    sed -n 's/^cloudme-test:   //p' "$C/out" | grep '^cp ' > "$t/restore.sh"
    env PATH="$t/bin:/usr/bin:/bin" CMT_T="$t" CMT_C="$C" CMT_R="$R" sh "$t/restore.sh" > /dev/null 2>&1 || bad "extra CA and swap (double): the restore commands fail"
  else
    no_keep "extra CA and swap ($how)"
  fi
  cmp -s "$t/ca.pem" "$R/etc/cloudme-test-extra-ca.pem" || bad "extra CA and swap ($how): the certificate is gone"
  [ "$(stat -c %a "$R/etc/cloudme-test-extra-ca.pem" 2>&1)" = 644 ] || bad "extra CA and swap ($how): mode $(stat -c %a "$R/etc/cloudme-test-extra-ca.pem" 2>&1)"
  has "$db" "cloudme-test.main.extra_ca=$R/etc/cloudme-test-extra-ca.pem" "extra CA and swap ($how)"
done

# ---- 10b. /etc/cloudme-test as the owner's link to a disk: a swap keeps the link and what the agent
#           has behind it, an uninstall removes the agent's files there and nothing else. The
#           package stub removes only the link, as the packages before this did.
if [ "$(id -u)" = 0 ]; then
lt="$ld/disk/cmt"
link_setup() { # NAME: swap_setup, with the agent's directory on the disk, which has files of the owner's too
  swap_setup "$1"
  rm -rf "$ld"; mkdir -p "$ld/disk"; chmod 0755 "$ld" "$ld/disk"
  mv "$R/etc/cloudme-test" "$lt"; ln -s "$lt" "$R/etc/cloudme-test"
  echo VERSION=v9 > "$lt/pin"; echo VERSION=v9 > "$lt/pin.back"; echo '{}' > "$lt/state/release-chain.json"; echo half > "$lt/state/.traffic.json.tmp123"; echo half > "$lt/.identity.json.tmp9"
  mkdir "$lt/photos"; echo mine > "$lt/photos/identity.json"; echo mine > "$lt/notes.txt"
  : > "$C/chown.log"
}
owners_kept() { # NAME: the owner's files behind the link are as they were
  { [ "$(cat "$lt/photos/identity.json" 2>&1)" = mine ] && [ "$(cat "$lt/notes.txt" 2>&1)" = mine ]; } || bad "$1: the owner's files on the disk were touched"
}
link_kept() { [ "$(readlink "$R/etc/cloudme-test")" = "$lt" ] || bad "$1: /etc/cloudme-test is not the owner's link any more: $(ls -ld "$R/etc/cloudme-test")"; }
only_owners() { # NAME: nothing of the agent's is left there, the directory is root's again
  [ "$(cd "$lt" && find . -mindepth 1 | sort | tr '\n' ' ')" = "./notes.txt ./photos ./photos/identity.json " ] || bad "$1: left on the disk: $(cd "$lt" && find . -mindepth 1 | tr '\n' ' ')"
  has "$C/chown.log" "chown -h root:root $lt" "$1"
}
link_setup "link swap"
run --mode tmp
rc_is 0 "link swap"; event "opkg install cloudme-test-agent-tmp" "link swap"
link_kept "link swap"; swap_kept "link swap"; owners_kept "link swap"; no_keep "link swap"
event identity-present-at-start "link swap: the agent was started without its identity"
for f in pin pin.back state/release-chain.json state/.traffic.json.tmp123 .identity.json.tmp9; do [ ! -e "$lt/$f" ] || bad "link swap: $f was carried over"; done
[ "$(stat -c %a "$lt") $(stat -c %a "$lt/state") $(stat -c %a "$lt/identity.json")" = "700 700 600" ] || bad "link swap: modes $(stat -c '%n %a' "$lt" "$lt/state" "$lt/identity.json" | tr '\n' ' ')"
for f in "$lt" "$lt/state" "$R/etc/cloudme-test/identity.json"; do has "$C/chown.log" "chown -h cloudme-test:cloudme-test $f" "link swap: handed to the agent"; done
: > "$C/chown.log"
run --uninstall
rc_is 0 "link uninstall"; out_has "the directory itself is yours and stays" "link uninstall"
[ ! -L "$R/etc/cloudme-test" ] && [ ! -e "$R/etc/cloudme-test" ] || bad "link uninstall: the link is left"
only_owners "link uninstall"; owners_kept "link uninstall"
# a swap that fails, before or after the old package is gone, has the link again too
for how in install-cloudme-test-agent-tmp remove-cloudme-test-agent remove-half-cloudme-test-agent; do
  link_setup "link, fail-$how"; : > "$C/fail-$how"
  run --mode tmp
  rc_is 1 "link, fail-$how"; [ -f "$C/inst/cloudme-test-agent" ] || bad "link, fail-$how: the old variant is not back"
  link_kept "link, fail-$how"; swap_kept "link, fail-$how"; owners_kept "link, fail-$how"; no_keep "link, fail-$how"
done
# nothing can be installed any more: the saved copy stays, and what the notice says makes the link again
link_setup "link, double failure"
: > "$C/fail-install-cloudme-test-agent-tmp"; : > "$C/fail-install-cloudme-test-agent"
run --mode tmp
rc_is 1 "link, double failure"
sed -n 's/^cloudme-test:   //p' "$C/out" | grep -v 'init.d/cloudme-test\|ps w' > "$t/restore.sh"
mkdir -p "$R/etc/cloudme-test/state"   # the package, installed later by the owner
env PATH="$t/bin:/usr/bin:/bin" CMT_T="$t" CMT_C="$C" CMT_R="$R" sh "$t/restore.sh" > /dev/null 2>&1 || bad "link, double failure: the restore commands fail: $(cat "$t/restore.sh")"
link_kept "link, double failure"; swap_kept "link, double failure"; owners_kept "link, double failure"
# the disk is not mounted, or others can write above the directory (the agent does not start then
# either): the swap changes nothing, the uninstall takes the link and says what it leaves
for how in "not there" "others can write"; do
  link_setup "link, $how"
  if [ "$how" = "not there" ]; then mv "$lt" "$ld/away"; else chmod 0777 "$ld/disk"; fi
  run --mode tmp
  rc_is 1 "link, $how"; out_has "Nothing was changed" "link, $how"; no_event "init stop" "link, $how: the agent was stopped for nothing"
  no_event "opkg remove cloudme-test-agent" "link, $how"; link_kept "link, $how"; no_keep "link, $how"
  run --uninstall
  rc_is 0 "link, $how: uninstall"; out_has "is not removed" "link, $how: uninstall"
  [ ! -L "$R/etc/cloudme-test" ] || bad "link, $how: the uninstall left the link"
  if [ "$how" = "not there" ]; then mv "$ld/away" "$lt"; fi
  [ "$(cat "$lt/identity.json" 2>&1)" = SECRET-IDENTITY ] || bad "link, $how: the uninstall removed something there"
  owners_kept "link, $how"
done
# what somebody put in the place of state/ is not followed
link_setup "link, state is a link"
rm -rf "$lt/state" "$t/elsewhere3"; mkdir "$t/elsewhere3"; echo keep > "$t/elsewhere3/traffic.json"; ln -s "$t/elsewhere3" "$lt/state"
run --uninstall
rc_is 0 "link, state is a link"; [ "$(cat "$t/elsewhere3/traffic.json" 2>&1)" = keep ] || bad "link, state is a link: it was followed"
rm -rf "$ld"
else
  echo "check-openwrt-install: skipped the link to a disk (needs root)"
fi

# ---- 11. a swap whose new package fails to install puts the old variant back with its data,
#          starts it again, and keeps no copy of the identity around
swap_setup "failed swap"
: > "$C/fail-install-cloudme-test-agent-tmp"
run --mode tmp
rc_is 1 "failed swap"; out_has "putting cloudme-test-agent back" "failed swap"
[ -f "$C/inst/cloudme-test-agent" ] && [ ! -f "$C/inst/cloudme-test-agent-tmp" ] || bad "the old variant is not back: $(ls "$C/inst")"
swap_kept "failed swap"
order "init stop" "opkg remove cloudme-test-agent" "opkg install cloudme-test-agent-tmp" "opkg install cloudme-test-agent" "init start"
has "$C/uci-at-start" "cloudme-test.main.traffic_month_mb=777" "the old variant was started without its settings"
event identity-present-at-start "failed swap: the old variant was started without its identity"
no_keep "failed swap"

# the removal of the old variant fails before it did anything: nothing to put back, but the agent
# was stopped, so it is started again
swap_setup "failed removal"
: > "$C/fail-remove-cloudme-test-agent"
run --mode tmp
rc_is 1 "failed removal"; out_has "removing cloudme-test-agent failed" "failed removal"
order "init stop" "opkg remove cloudme-test-agent" "init start"
no_event "opkg install cloudme-test-agent-tmp" "failed removal"; no_event "opkg install cloudme-test-agent" "failed removal: the old variant is still installed"
[ -f "$C/inst/cloudme-test-agent" ] && [ ! -f "$C/inst/cloudme-test-agent-tmp" ] || bad "failed removal: $(ls "$C/inst")"
swap_kept "failed removal"
event identity-present-at-start "failed removal: the agent was started without its identity"
no_keep "failed removal"

# ... and after it has deleted the package and its files: the old variant is installed again
swap_setup "half-failed removal"
: > "$C/fail-remove-half-cloudme-test-agent"
run --mode tmp
rc_is 1 "half-failed removal"; out_has "removing cloudme-test-agent failed" "half-failed removal"
order "init stop" "opkg remove cloudme-test-agent" "opkg install cloudme-test-agent" "init start"
no_event "opkg install cloudme-test-agent-tmp" "half-failed removal"
swap_kept "half-failed removal"
event identity-present-at-start "half-failed removal: the agent was started without its identity"
no_keep "half-failed removal"

# the new package fails and the old one can not be put back: the saved copy stays, and the message names it
swap_setup "double failure"
: > "$C/fail-install-cloudme-test-agent-tmp"; : > "$C/fail-install-cloudme-test-agent"
run --mode tmp
rc_is 1 "double failure"
kd=$(keepdir)
[ -n "$kd" ] || bad "double failure: the saved copy was deleted"
if [ -n "$kd" ]; then
  out_has "$kd" "double failure"; out_has "cp $kd/identity.json" "double failure (how to restore)"
  [ "$(cat "$kd/identity.json" 2>/dev/null)" = SECRET-IDENTITY ] || bad "double failure: the saved identity is missing or wrong"
  [ "$(cat "$kd/state/traffic.json" 2>/dev/null)" = '{"day":1}' ] || bad "double failure: the saved traffic counters are missing or wrong"
  has "$kd/uci" "cloudme-test.main.traffic_month_mb=777" "double failure: the saved settings"
  [ "$(stat -c %a "$kd")" = 700 ] || bad "double failure: the saved copy has mode $(stat -c %a "$kd"), want 700"
  [ "$(stat -c %a "$kd/identity.json")" = 600 ] || bad "double failure: the saved identity has mode $(stat -c %a "$kd/identity.json"), want 600"
  # The commands the notice gives: first the agent is stopped and checked for leftovers, then
  # each file is removed and copied anew and handed over with chown -h, a state file only
  # into a real state directory. Run by root once the agent is installed again, they must not
  # follow a link the agent left in place of a file or of state/.
  sed -n 's/^cloudme-test:   //p' "$C/out" > "$t/notice"
  [ "$(head -n 1 "$t/notice")" = "$R/etc/init.d/cloudme-test stop" ] || bad "double failure: the notice does not start with stopping the agent: $(tr '\n' '|' < "$t/notice")"
  grep -qxF "ps w | grep '[c]loudme-test-agent'" "$t/notice" || bad "double failure: the notice does not say how to check that no agent process is left"
  [ "$(tail -n 1 "$t/notice")" = "$R/etc/init.d/cloudme-test start" ] || bad "double failure: the notice does not end with starting the agent"
  ! grep -E "chown +[^-]" "$t/notice" || bad "double failure: the notice has a chown without -h"
  grep -F "$kd/" "$t/notice" > "$t/restore.sh"
  ae="$R/etc/cloudme-test"
  mkdir -p "$ae" "$t/stdir"; ln -s "$t/secret" "$ae/identity.json"; ln -s "$t/stdir" "$ae/state"   # what the agent left
  : > "$C/chown.log"
  env PATH="$t/bin:/usr/bin:/bin" CMT_T="$t" CMT_C="$C" CMT_R="$R" sh "$t/restore.sh" > /dev/null 2>&1 || true
  [ "$(cat "$t/secret")" = ROOT-SECRET ] || bad "double failure: the restore commands of the notice wrote through a link in place of identity.json"
  { [ -f "$ae/identity.json" ] && [ ! -L "$ae/identity.json" ] && [ "$(cat "$ae/identity.json")" = SECRET-IDENTITY ]; } \
    || bad "double failure: the restore commands did not put the identity back as a plain file"
  [ -z "$(ls -A "$t/stdir")" ] || bad "double failure: the restore commands wrote through a link in place of state/: $(ls -A "$t/stdir")"
  has "$C/chown.log" "chown -h cloudme-test:cloudme-test $ae/identity.json" "double failure: the restored identity handed over with chown -h"
  has "$db" "cloudme-test.main.traffic_month_mb=777" "double failure: the restore commands put the settings back"
  rm -f "$ae/state"; mkdir "$ae/state"   # a real state directory: the counters go back too
  env PATH="$t/bin:/usr/bin:/bin" CMT_T="$t" CMT_C="$C" CMT_R="$R" sh "$t/restore.sh" > /dev/null 2>&1 || true
  [ "$(cat "$ae/state/traffic.json" 2>/dev/null)" = '{"day":1}' ] || bad "double failure: the restore commands did not put the traffic counters back into a real state directory"
  rm -rf "$ae" "$t/stdir"
fi
out_lacks "identity is lost" "double failure"
[ -z "$(ls "$C/inst")" ] || bad "double failure: packages are installed: $(ls "$C/inst")"
# a saved copy that can not be put back completely is not deleted
swap_setup "restore fails"
: > "$C/fail-chown"
run --mode tmp
rc_is 0 "restore fails"; event "opkg install cloudme-test-agent-tmp" "restore fails"
kd=$(keepdir)
[ -n "$kd" ] || bad "restore fails: the saved copy was deleted although the files could not be handed to the agent"
if [ -n "$kd" ]; then out_has "saved in $kd" "restore fails"; [ "$(cat "$kd/identity.json" 2>/dev/null)" = SECRET-IDENTITY ] || bad "restore fails: the saved identity is missing"; fi
# ... and the uninstall takes a saved copy away too
run --uninstall; rc_is 0 "uninstall after a failed swap"; no_keep "uninstall after a failed swap"

# a signal during the swap does not stop the installer in the middle: HUP, INT and TERM are
# ignored until the identity is back (a dropped SSH session, Ctrl-C during a slow download)
for sig in HUP INT TERM; do
  swap_setup "signal $sig"
  echo "$sig" > "$C/signal-on-install"
  run --mode tmp
  [ ! -e "$C/signal-on-install" ] || bad "signal $sig: the stub never sent it"
  rc_is 0 "signal $sig during the swap"; out_has "connected as node n-123" "signal $sig"
  event "opkg install cloudme-test-agent-tmp" "signal $sig"
  swap_kept "signal $sig"
  no_keep "signal $sig"
done
# ... but one that arrives after the swap ends the installer as before (the traps are back)
swap_setup "signal after the swap"
echo TERM > "$C/signal-on-start"
run --mode tmp
rc_is 143 "TERM after the swap"; out_lacks "connected as node" "TERM after the swap"
swap_kept "TERM after the swap"; no_keep "TERM after the swap"

# ---- 11b. procd's stop only sends SIGTERM: the agent keeps running for a while, and the
#           installer touches its files only when no process of the agent's user is left
no_agent_touched() { # NAME: nothing the installer did overlapped a running agent
  no_event cp-while-agent-running "$1"; no_event pm-while-agent-running "$1"; no_event rm-status-while-agent-running "$1"
}
# the agent leaves by itself, a couple of seconds after the stop
swap_setup "lingering agent"
echo "377 2" > "$C/agent-linger"
run --mode tmp
rc_is 0 "lingering agent"; event "opkg install cloudme-test-agent-tmp" "lingering agent"
order "init stop" "agent-exit" "opkg remove cloudme-test-agent" "opkg install cloudme-test-agent-tmp" "init start"
no_event agent-killed "lingering agent: it was not given the time to leave"; no_agent_touched "lingering agent"
swap_kept "lingering agent"; no_keep "lingering agent"
# it does not leave within the wait: it is killed, and the swap goes on
swap_setup "agent that stays"
echo "377 30" > "$C/agent-linger"; renv=(CMT_INSTALL_STOP_SEC=2)
run --mode tmp
rc_is 0 "agent that stays"; out_has "killing it" "agent that stays"
order "init stop" "agent-killed" "opkg remove cloudme-test-agent" "opkg install cloudme-test-agent-tmp" "init start"
no_agent_touched "agent that stays"; swap_kept "agent that stays"; no_keep "agent that stays"
# it survives even SIGKILL: the swap is given up before anything of the agent's is touched
swap_setup "agent that survives"
echo "377 stuck" > "$C/agent-linger"; renv=(CMT_INSTALL_STOP_SEC=2)
run --mode tmp
rc_is 1 "agent that survives"; out_has "still there after SIGKILL" "agent that survives"; out_has "nothing was changed" "agent that survives"
event agent-killed "agent that survives: it was not killed"
count "$C/events.log" "init stop" 2 "agent that survives: the service is told to stop once more before the kill (procd must not respawn it)"
no_event "opkg remove cloudme-test-agent" "agent that survives"; no_event "opkg remove cloudme-test-agent-tmp" "agent that survives"
no_event "opkg install cloudme-test-agent-tmp" "agent that survives"; no_event "init start" "agent that survives"
no_event cp-while-agent-running "agent that survives"
[ -f "$C/inst/cloudme-test-agent" ] && [ ! -f "$C/inst/cloudme-test-agent-tmp" ] || bad "agent that survives: the packages changed: $(ls "$C/inst")"
swap_kept "agent that survives"; no_keep "agent that survives"
[ -f "$R/etc/cloudme-test/identity.json" ] && [ ! -L "$R/etc/cloudme-test/identity.json" ] || bad "agent that survives: identity.json was touched"
# the same for the uninstall: nothing is removed while the agent may still be at work
renv=(CMT_INSTALL_STOP_SEC=2); echo "377 stuck" > "$C/agent-linger"
run --uninstall
rc_is 1 "uninstall with an agent that survives"; out_has "still there after SIGKILL" "uninstall with an agent that survives"
no_event "opkg remove cloudme-test-agent" "uninstall with an agent that survives"
swap_kept "uninstall with an agent that survives"
# the user has another uid: the processes of that uid are waited for, those of 377 and of others are not
swap_setup "other uid"
echo 4242 > "$C/agent-uid"; echo "4242 2" > "$C/agent-linger"
fake_agent 377 60; fake_agent 1000 60   # processes of other users: not waited for, not killed
run --mode tmp
rc_is 0 "other uid"; order "init stop" "agent-exit" "opkg remove cloudme-test-agent" "opkg install cloudme-test-agent-tmp" "init start"
no_event agent-killed "other uid: a process of another user was killed"; no_event cp-while-agent-running "other uid"
swap_kept "other uid"
# a rerun (no swap) waits too before it removes the old status file and starts the service again
swap_setup "rerun"
echo "377 2" > "$C/agent-linger"
run
rc_is 0 "rerun with a lingering agent"; out_has "connected as node n-123" "rerun with a lingering agent"
order "init stop" "agent-exit" "init start"
no_event rm-status-while-agent-running "rerun with a lingering agent"; no_event stale-status-present "rerun with a lingering agent"
# the uninstall waits for it too before it removes anything
swap_setup "uninstall with a lingering agent"
echo "377 2" > "$C/agent-linger"
run --uninstall
rc_is 0 "uninstall with a lingering agent"
order "init stop" "agent-exit" "opkg remove cloudme-test-agent"; no_agent_touched "uninstall with a lingering agent"
# no process table to read: there is no telling that the agent is gone, so nothing is touched
swap_setup "no process table"
rmdir "$R/proc/self"
run --mode tmp
rc_is 1 "no process table"; out_has "cannot read the process table" "no process table"; out_has "nothing was changed" "no process table"
no_event "opkg remove cloudme-test-agent" "no process table"; no_event "opkg install cloudme-test-agent-tmp" "no process table"
swap_kept "no process table"; no_keep "no process table: the saved copy was not deleted again"
# the copy can not be made (RAM is full): nothing is removed, and the agent that was stopped runs again
swap_setup "no copy"
: > "$C/fail-cp-keep"
run --mode tmp
rc_is 1 "no copy"; out_has "nothing was changed" "no copy"
order "init stop" "init start"
no_event "opkg remove cloudme-test-agent" "no copy"; no_event "opkg install cloudme-test-agent-tmp" "no copy"
[ -f "$C/inst/cloudme-test-agent" ] && [ ! -f "$C/inst/cloudme-test-agent-tmp" ] || bad "no copy: the packages changed: $(ls "$C/inst")"
swap_kept "no copy"; no_keep "no copy"
# no directory can be made for the copy: the agent is not even stopped
swap_setup "no directory for the copy"
: > "$C/fail-mktemp-keep"
run --mode tmp
rc_is 1 "no directory for the copy"; out_has "cannot make a directory for the saved copy" "no directory for the copy"
no_event "init stop" "no directory for the copy: the agent was stopped for nothing"
no_event "opkg remove cloudme-test-agent" "no directory for the copy"
swap_kept "no directory for the copy"

# ---- 12. the wait: a stale status is not taken for the new agent's, a FIFO is never opened
newcase mipsel_24kc 20000
mkdir -p "$R/tmp/cloudme-test"
echo '{"phase":"need_token","connected":false}' > "$R/tmp/cloudme-test/status.json"   # an old instance
echo "$CONNECTED" > "$C/agent-status"
run --token T; rc_is 0 "stale need_token"; out_has "connected as node n-123" "stale need_token"; no_event stale-status-present "stale need_token"
newcase mipsel_24kc 20000
mkdir -p "$R/tmp/cloudme-test"
echo "$CONNECTED" > "$R/tmp/cloudme-test/status.json"                                  # an old instance that was connected
WAIT=2 run --token KEEP; rc_is 0 "stale connected"
out_lacks "connected as node" "stale connected"; out_has "has not connected yet" "stale connected"; out_has "token is still stored" "stale connected"
[ ! -e "$R/tmp/cloudme-test/status.json" ] || bad "the stale status file was not removed"
has "$db" "cloudme-test.main.token=KEEP" "token kept when the agent did not connect"
has "$R/var/run/cloudme-test-jail.conf" "CMT_TOKEN='KEEP'" "token kept for the agent when it did not connect"
out_has "uci commit cloudme-test; $R/etc/init.d/cloudme-test reload" "stale connected (how to remove the token)"
newcase mipsel_24kc 20000
mkdir -p "$R/tmp/cloudme-test"; ln -s "$t/secret" "$R/tmp/cloudme-test/status.json"   # a link in place of the status file
WAIT=2 run --token T; rc_is 0 "status link"; out_has "has not connected yet" "status link"; [ "$(cat "$t/secret")" = ROOT-SECRET ] || bad "status link target changed"
newcase mipsel_24kc 20000
: > "$C/agent-fifo"
WAIT=2 run --token T; rc_is 0 "status FIFO"; out_has "has not connected yet" "status FIFO"
# The status is read as the agent's user, at most 16 KiB.
newcase mipsel_24kc 20000
echo "$CONNECTED" > "$C/agent-status"
run --token T; rc_is 0 "status read"; out_has "connected as node n-123" "status read"
[ "$(stat -c %a "$db")" = 600 ] || bad "the settings file (it holds the token) is $(stat -c %a "$db"), want 600"
grep -q "^cloudme-test /bin/dd if=$R/tmp/cloudme-test/status.json bs=16384 count=1\$" "$C/ssd.log" \
  || bad "the status is not read as cloudme-test with dd: $(cat "$C/ssd.log" 2>/dev/null)"
# The agent puts a FIFO in the place of a status file that says "connected" after the check and
# before the read: the read is given up after 3 seconds, nothing hangs, nothing is believed.
newcase mipsel_24kc 20000
echo "$CONNECTED" > "$C/agent-status"
printf 'rm -f %s && mkfifo %s\n' "$R/tmp/cloudme-test/status.json" "$R/tmp/cloudme-test/status.json" > "$C/ssd-swap"
start=$(date +%s)
WAIT=2 run --token T; rc_is 0 "status swapped for a FIFO"; out_has "has not connected yet" "status swapped for a FIFO"
out_lacks "connected as node" "status swapped for a FIFO"
[ $(($(date +%s) - start)) -le 20 ] || bad "status swapped for a FIFO: the wait took $(($(date +%s) - start)) s"
newcase mipsel_24kc 20000
mkdir -p "$t/elsewhere2"; echo "$CONNECTED" > "$t/elsewhere2/status.json"; ln -s "$t/elsewhere2" "$R/tmp/cloudme-test"   # a link in place of the directory
WAIT=2 run --token T; rc_is 0 "run dir link"; out_has "has not connected yet" "run dir link"
[ -f "$t/elsewhere2/status.json" ] || bad "a link in place of the run directory was followed when the status file was removed"
newcase mipsel_24kc 20000
node='{"phase":"connected","connected":true,"node_id":"n-\u001b[31m9"}'; echo "$node" > "$C/agent-status"
run --token T; rc_is 0 "control characters"; out_has "connected as node n-31m9" "control characters"; ! grep -q $'\033' "$C/out" || bad "an escape character reached the terminal"

# Without setsid (OpenWrt 23.05 and older) the status is read by a detached dd as the agent's user:
# into a file in a directory of root's that the agent's user can only pass through, gone afterwards;
# a FIFO is given up after 3 seconds and its reader killed.
newcase mipsel_24kc 20000
echo "$CONNECTED" > "$C/agent-status"
INSTALLER="$t/install-nosetsid.sh" run --token T; rc_is 0 "status read without setsid"; out_has "connected as node n-123" "status read without setsid"
grep -qE "^detached cloudme-test /bin/dd if=$R/tmp/cloudme-test/status.json of=$R/tmp/cloudme-test-read\.[A-Za-z0-9]+/out bs=16384 count=1 dir=711\$" "$C/ssd.log" \
  || bad "without setsid the status is not read by a detached dd as cloudme-test: $(cat "$C/ssd.log" 2>/dev/null)"
[ -z "$(ls -d "$R"/tmp/cloudme-test-read.* 2>/dev/null)" ] || bad "without setsid: the reader's directory was left behind"
[ "$(grep -c '^cloudme-test.main.token=' "$db")" = 0 ] || bad "status read without setsid: the token is still in the settings"
newcase mipsel_24kc 20000
echo "$CONNECTED" > "$C/agent-status"; id -u > "$C/agent-uid"
printf 'rm -f %s && mkfifo %s\n' "$R/tmp/cloudme-test/status.json" "$R/tmp/cloudme-test/status.json" > "$C/ssd-swap"
start=$(date +%s)
WAIT=2 INSTALLER="$t/install-nosetsid.sh" run --token T; rc_is 0 "status FIFO without setsid"; out_has "has not connected yet" "status FIFO without setsid"
out_lacks "connected as node" "status FIFO without setsid"
[ $(($(date +%s) - start)) -le 20 ] || bad "status FIFO without setsid: the wait took $(($(date +%s) - start)) s"
if grep -las -- "if=$R/tmp/cloudme-test/status.json" /proc/[0-9]*/cmdline >/dev/null; then bad "status FIFO without setsid: a reader is still blocked on the FIFO"; fi
[ -z "$(ls -d "$R"/tmp/cloudme-test-read.* 2>/dev/null)" ] || bad "status FIFO without setsid: the reader's directory was left behind"

# ---- 13. the agent's own verdicts
newcase mipsel_24kc 20000
echo '{"phase":"token_rejected","connected":false}' > "$C/agent-status"
run --token OLDTOKEN; rc_is 1 "token_rejected"; out_has "was rejected" "token_rejected"
[ "$(grep -c '^cloudme-test.main.token=.' "$db")" = 0 ] || bad "a rejected token was left in the settings"
[ ! -s "$C/jail-view" ] || bad "a rejected token was left in the file the jail holds"
newcase mipsel_24kc 20000
echo '{"phase":"need_token","connected":false}' > "$C/agent-status"
run; rc_is 1 "need_token"; out_has "no install token" "need_token"
newcase mipsel_24kc 20000
echo '{"phase":"identity_error","connected":false}' > "$C/agent-status"
run --token T; rc_is 1 "identity_error"; out_has "cannot use" "identity_error"

# ---- 14. uninstall: opkg
newcase mipsel_24kc 5000
echo "$CONNECTED" > "$C/agent-status"
run --token T --base-url https://test.example --extra-ca "$t/ca.pem" --luci; rc_is 0 "uninstall setup"
echo '# kept' >> "$R/etc/opkg/customfeeds.conf"; : > "$R/var/opkg-lists/cloudme_test"; : > "$R/var/opkg-lists/cloudme_test.sig"
mkdir -p "$R/tmp/cloudme-test-keep.OLD"; echo x > "$R/tmp/cloudme-test-keep.OLD/identity.json"   # the saved copy of a swap that failed
mkdir -p "$R/var/run"; echo "CMT_TOKEN='T'" > "$R/var/run/cloudme-test-jail.conf"   # the init script's copy of the settings for an old ujail
: > "$C/events.log"
run --uninstall
rc_is 0 "uninstall"; out_has "removed" "uninstall"
order "init stop" "init disable" "opkg remove luci-app-cloudme-test" "opkg remove cloudme-test-agent-tmp"
lacks "$R/etc/opkg/customfeeds.conf" "src/gz cloudme_test https://test.example/dl/openwrt/ipk/mipsle_softfloat" "uninstall"
has "$R/etc/opkg/customfeeds.conf" "# kept" "uninstall keeps other lines"
for f in "$R/etc/opkg/keys/0123456789abcdef" "$R/etc/opkg/cloudme-test.keyid" "$R/etc/cloudme-test-extra-ca.pem" "$R/etc/config/cloudme-test" \
         "$R/etc/cloudme-test" "$R/tmp/cloudme-test" "$R/var/opkg-lists/cloudme_test" "$R/var/opkg-lists/cloudme_test.sig" "$R/tmp/cloudme-test-keep.OLD" \
         "$R/var/run/cloudme-test-jail.conf"; do
  [ ! -e "$f" ] || bad "uninstall left $f"
done
[ -z "$(ls "$C/inst")" ] || bad "uninstall left packages: $(ls "$C/inst")"
run --uninstall; rc_is 0 "uninstall twice"
# directories of somebody else (a /tmp/cloudme-test another user made, one that others can
# write, a "saved copy" another user made) are neither entered nor removed; links are unlinked
if [ "$(id -u)" = 0 ]; then
  newcase mipsel_24kc
  mkdir -p "$R/tmp/cloudme-test" "$R/tmp/cloudme-test-keep.OTHER" "$R/etc/cloudme-test"
  echo x > "$R/tmp/cloudme-test/f"; echo x > "$R/tmp/cloudme-test-keep.OTHER/f"; echo x > "$R/etc/cloudme-test/f"
  chown 1234 "$R/tmp/cloudme-test" "$R/tmp/cloudme-test-keep.OTHER"; chmod 0777 "$R/etc/cloudme-test"
  run --uninstall; rc_is 0 "uninstall with directories of somebody else"
  for f in "$R/tmp/cloudme-test/f" "$R/tmp/cloudme-test-keep.OTHER/f" "$R/etc/cloudme-test/f"; do
    [ -e "$f" ] || bad "uninstall removed $f, in a directory of somebody else or one that others can write"
  done
  out_has "it was left alone" "uninstall with directories of somebody else"
  newcase mipsel_24kc; mkdir -p "$t/victim3/sub"; echo keep > "$t/victim3/sub/f"
  ln -s "$t/victim3/sub" "$R/tmp/cloudme-test"; ln -s "$t/victim3/sub" "$R/etc/cloudme-test"; ln -s "$t/victim3/sub" "$R/tmp/cloudme-test-keep.LINK"
  run --uninstall; rc_is 0 "uninstall with links"
  { [ "$(cat "$t/victim3/sub/f")" = keep ] && [ ! -L "$R/tmp/cloudme-test" ] && [ ! -L "$R/etc/cloudme-test" ]; } || bad "uninstall followed a link or kept it"
fi
# a key id file that is not a fingerprint is not used as a path
newcase mipsel_24kc; mkdir -p "$R/etc/opkg/keys"; echo "../hostile" > "$R/etc/opkg/cloudme-test.keyid"; : > "$R/etc/hostile"
run --uninstall; rc_is 0 "uninstall with a bad key id"; [ -e "$R/etc/hostile" ] || bad "uninstall removed a file named by a bad key id"
# ... and apk
newcase aarch64_cortex-a53 20000
mkdir -p "$R/etc/apk"; echo "$CONNECTED" > "$C/agent-status"
run --token T; rc_is 0 "apk uninstall setup"
echo 'https://mirror.example/other/packages.adb' >> "$R/etc/apk/repositories.d/customfeeds.list"
run --uninstall; rc_is 0 "apk uninstall"
event "apk del cloudme-test-agent" "apk uninstall"
[ ! -e "$R/etc/apk/keys/cloudme-test-apk.pem" ] || bad "apk uninstall left the key"
lacks "$R/etc/apk/repositories.d/customfeeds.list" "https://www.cloud.me/dl/openwrt/apk/arm64/packages.adb" "apk uninstall"
has "$R/etc/apk/repositories.d/customfeeds.list" "https://mirror.example/other/packages.adb" "apk uninstall keeps other lines"

# ---- 14b. procd's ujail can not start the agent: the installer does not wait the whole time
#          for an agent that never runs, but stops and disables the service, says why (what
#          ujail logged, the OpenWrt release and procd-ujail) and fails, the token untouched.
#          Not when the agent runs or has written its status, nor for jail errors from before
#          the service was started.
newcase mipsel_24kc 20000
printf "DISTRIB_ID='OpenWrt'\nDISTRIB_ARCH='mipsel_24kc'\nDISTRIB_DESCRIPTION='OpenWrt 21.02.4 r16554'\n" > "$R/etc/openwrt_release"
: > "$C/inst/procd-ujail"
echo "101 102" > "$C/jail-broken"
start=$(date +%s)
WAIT=40 run --token KEEPME; rc_is 1 "jail broken"
[ $(($(date +%s) - start)) -le 20 ] || bad "jail broken: the installer took $(($(date +%s) - start)) s, it must give up early"
out_has "procd could not start the agent in its jail (ujail)" "jail broken"
out_has "  jail: failed to load the .dynamic section from /usr/bin/cloudme-test-agent" "jail broken"
out_has "  jail: failed to load dependencies" "jail broken"
[ "$(grep -c 'jail: failed to load dependencies' "$C/out")" = 1 ] || bad "jail broken: the log lines are not shown once each: $(tr '\n' '|' < "$C/out")"
! grep -q $'\033' "$C/out" || bad "jail broken: an escape character from the log reached the terminal"
out_has "this router (OpenWrt 21.02.4 r16554, procd-ujail 1.0.0-1) cannot run the agent" "jail broken"
out_has "has been stopped and disabled" "jail broken"
out_lacks "has not connected yet" "jail broken"
[ "$(sed -n '/^init start$/,$p' "$C/events.log" | grep -E '^init (start|stop|disable|enable)$' | tr '\n' ' ')" = "init start init stop init disable " ] \
  || bad "jail broken: the service was not stopped and then disabled after its start: $(ev | tr '\n' '|')"
has "$db" "cloudme-test.main.token=KEEPME" "jail broken: the token is left where it is"
# one jail failed, no restart has (yet): no verdict on the jail
newcase mipsel_24kc 20000
echo 101 > "$C/jail-broken"
WAIT=10 run --token T; rc_is 0 "one jail error"; out_has "has not connected yet" "one jail error"
no_event "init disable" "one jail error"
# the jails of another service fail: no verdict on ours
newcase mipsel_24kc 20000
: > "$C/jail-other"
WAIT=10 run --token T; rc_is 0 "another service's jail"; out_has "has not connected yet" "another service's jail"
no_event "init disable" "another service's jail"
# the agent runs (its process is there, no status yet): no verdict on the jail
newcase mipsel_24kc 20000
echo "101 102" > "$C/jail-broken"
echo "377 30" > "$C/agent-on-start"
WAIT=10 run --token T; rc_is 0 "jail errors, agent running"; out_has "has not connected yet" "jail errors, agent running"
no_event "init disable" "jail errors, agent running"
reap_fakes
# the agent wrote its status: no verdict on the jail
newcase mipsel_24kc 20000
echo "101 102" > "$C/jail-broken"
echo '{"phase":"connecting","connected":false}' > "$C/agent-status"
WAIT=10 run --token T; rc_is 0 "jail errors, status written"; out_has "has not connected yet" "jail errors, status written"
no_event "init disable" "jail errors, status written"
# what ujail says when it did start the agent (at level info) is no error: an agent that ran and
# exited is not taken for one the jail could not start
newcase mipsel_24kc 20000
printf 'printf "%%s\\n" "daemon.info cloudme-test-agent[1]: jail: exec-ing /usr/bin/cloudme-test-agent" "daemon.info cloudme-test-agent[1]: jail: jail (2) exited with exit: 1" >> "%s"\n' "$C/syslog" > "$C/on-start"
WAIT=10 run --token T; rc_is 0 "jail info lines"; out_has "has not connected yet" "jail info lines"
no_event "init disable" "jail info lines"
# jail errors from before the start of the service do not count
newcase mipsel_24kc 20000
printf 'daemon.err cloudme-test-agent[1]: jail: failed to load dependencies\ndaemon.err cloudme-test-agent[2]: jail: failed to load dependencies\n' > "$C/syslog"
WAIT=10 run --token T; rc_is 0 "old jail errors"; out_has "has not connected yet" "old jail errors"
no_event "init disable" "old jail errors"

# ---- 14b. the ujail of OpenWrt 21.02 on a router that has been up for 24.9 to 49.7 days does not
#           start the agent before the router is restarted: a new installation says so instead of
#           waiting; a node that runs is left alone, and nothing is changed
router() { # UJAIL UPTIME: the router's ujail (old: without -e) and how long it has been up
  mkdir -p "$R/sbin"
  if [ "$1" = old ]; then echo ELF > "$R/sbin/ujail"; else echo "ELF import environment variable" > "$R/sbin/ujail"; fi
  chmod +x "$R/sbin/ujail"; echo "$2 90.00" > "$t/uptime"
}
newcase mipsel_24kc 20000; router old 2156040.63
start=$(date +%s)
WAIT=40 run --token T; rc_is 0 "old ujail"
[ $(($(date +%s) - start)) -le 15 ] || bad "old ujail: the installer waited $(($(date +%s) - start)) s for an agent that can not start"
event "opkg install cloudme-test-agent" "old ujail"; event "init enable" "old ujail"; event "init start" "old ujail"
out_has "Now restart the router, and the node starts: the router has been running" "old ujail"; out_has "the install token works for 24 hours" "old ujail"
out_lacks "waiting for the agent to connect" "old ujail"; has "$db" "cloudme-test.main.token=T" "old ujail: the token is left for the start"
newcase mipsel_24kc 20000; router old 2156040.63; fake_agent 377 30
run --set log_level=debug; rc_is 1 "old ujail, a node that runs"; out_has "restart the router (or update OpenWrt), then run this installer again" "old ujail, a node that runs"
[ ! -s "$C/events.log" ] || bad "old ujail, a node that runs: the installer ran tools: $(ev | tr '\n' '|')"
[ ! -e "$db" ] || bad "old ujail, a node that runs: the settings were written"
reap_fakes
for c in "old 100.00" "old 2147483.00" "old 4294968.00" "new 2156040.63"; do
  newcase mipsel_24kc 20000; read -r kind up <<< "$c"; router "$kind" "$up"; echo "$CONNECTED" > "$C/agent-status"
  run --token T; rc_is 0 "$c"; out_has "connected as node" "$c"; out_lacks "restart the router" "$c"
done
rm -f "$t/uptime"

# ---- 15. a download cut right after the word main of the last line runs nothing (with a
#          bare `main "$@"` as the last line it ran main without arguments: an --uninstall
#          became an install)
swap_setup "cut after main"
sed '$s/main.*/main/' "$t/install.sh" > "$t/cut.sh"
[ "$(tail -n 1 "$t/cut.sh")" != "$(tail -n 1 "$t/install.sh")" ] || bad "cut after main: the cut did not change the last line"
rc=0; env CMT_T="$t" CMT_C="$C" CMT_R="$R" CMT_INSTALL_WAIT_SEC=3 timeout 60 sh "$t/cut.sh" --uninstall > "$C/out" 2>&1 || rc=$?
[ "$rc" != 0 ] && [ "$rc" != 124 ] || bad "cut after main: exit $rc, want the shell's syntax error"
! grep -q '^cloudme-test:' "$C/out" || bad "cut after main: the installer ran: $(tr '\n' '|' < "$C/out")"
[ ! -s "$C/events.log" ] || bad "cut after main: the installer ran tools: $(ev | tr '\n' '|')"
[ -f "$C/inst/cloudme-test-agent" ] || bad "cut after main: the package is gone"
swap_kept "cut after main"

if [ "$fail" != 0 ]; then echo "check-openwrt-install: FAILED"; exit 1; fi
echo "check-openwrt-install: OK"
