#!/bin/sh
# Runs inside an openwrt/rootfs image (started by host-luci-owrt.sh): the status method of
# the LuCI page's rpcd plugin (luci-app-cloudme-test: /usr/libexec/rpcd/luci.cloudme-test)
# with the release's own sh, BusyBox (dd, start-stop-daemon, mktemp, head) and jshn, the
# agent's user being nobody. check-luci-rpc.sh runs the plugin against stubs; this is what
# the releases themselves make of it. The BusyBox of 23.05 and older has no setsid, and the
# plugin then reads through read_detached, which can not learn dd's exit status; the newer
# ones read through setsid. Only the plugin's STATUS and AGENT_USER lines are changed (sed
# on a copy).
# Without a status file the plugin asks procd whether the service runs (ubus call service
# list). The release's own ubusd and procd run here for that, procd not as PID 1 (it then
# only serves its ubus objects), on a socket of their own that the plugin's ubus is pointed
# at; a service cloudme-test is registered with procd (ubus call service set) with an
# instance that runs, one that does not, and none, and the plugin reads procd's real answer
# with the release's own jsonfilter.
# Usage: in-luci-owrt.sh <yes|no>   (whether this release's BusyBox has setsid)
set -eu
[ $# = 1 ] || { echo "usage: in-luci-owrt.sh <yes|no>" >&2; exit 2; }
src=/src/agent/luci/luci-app-cloudme-test/root/usr/libexec/rpcd/luci.cloudme-test
# shellcheck source=/dev/null
rel=$(. /etc/openwrt_release && echo "$DISTRIB_RELEASE")
has=no
if command -v setsid >/dev/null 2>&1; then has=yes; fi
[ "$has" = "$1" ] || { echo "FAIL OpenWrt $rel: setsid: $has, want $1"; exit 1; }
[ -f /usr/share/libubox/jshn.sh ] || { echo "FAIL OpenWrt $rel: no /usr/share/libubox/jshn.sh"; exit 1; }
id nobody >/dev/null || { echo "FAIL OpenWrt $rel: no user nobody"; exit 1; }
t=$(mktemp -d)
ubusd_pid=""
procd_pid=""
# shellcheck disable=SC2329  # runs from the EXIT trap below
cleanup() {
	# only the two processes started here (their instances end with the container)
	[ -z "$procd_pid" ] || kill "$procd_pid" 2>/dev/null || true
	[ -z "$ubusd_pid" ] || kill "$ubusd_pid" 2>/dev/null || true
	rm -rf "$t"
}
trap cleanup EXIT
chmod 0755 "$t" # nobody reads the status file below it
run="$t/run"
st="$run/status.json"
sed -e "s#^STATUS=.*#STATUS=$st#" -e "s#^AGENT_USER=.*#AGENT_USER=nobody#" "$src" >"$t/plugin"
if ! grep -q "^STATUS=$st\$" "$t/plugin" || ! grep -q '^AGENT_USER=nobody$' "$t/plugin"; then
	echo "FAIL the plugin no longer has the lines STATUS=... and AGENT_USER=..."
	exit 1
fi
# procd and ubusd of this release, on a socket of their own
real_ubus=$(command -v ubus) || { echo "FAIL OpenWrt $rel: no ubus"; exit 1; }
for b in ubusd procd jsonfilter; do
	command -v "$b" >/dev/null 2>&1 || { echo "FAIL OpenWrt $rel: no $b"; exit 1; }
done
sock="$t/ubus.sock"
# The ubusd of 25.12 exits at once without /var/run/ubus, which the boot of a router makes.
mkdir -p /var/run/ubus
ubusd -s "$sock" >"$t/ubusd.log" 2>&1 &
ubusd_pid=$!
n=0
until [ -S "$sock" ]; do
	n=$((n + 1))
	[ "$n" -le 50 ] || { echo "FAIL OpenWrt $rel: ubusd made no socket"; cat "$t/ubusd.log"; exit 1; }
	sleep 1
done
procd -s "$sock" >"$t/procd.log" 2>&1 &
procd_pid=$!
"$real_ubus" -s "$sock" -t 30 wait_for service || { echo "FAIL OpenWrt $rel: procd did not register service on ubus"; cat "$t/procd.log"; exit 1; }
mkdir "$t/bin"
printf '#!/bin/sh\nexec %s -s %s "$@"\n' "$real_ubus" "$sock" >"$t/bin/ubus"
chmod 0755 "$t/bin/ubus"
PATH="$t/bin:$PATH"
export PATH
# svc_set NAME INSTANCES: register service NAME with procd with these instances (JSON), as an
# init script's start_service does; svc_gone NAME: remove it (procd stops its instances).
svc_set() {
	ubus call service set "{\"name\":\"$1\",\"instances\":$2}" >/dev/null ||
		{ echo "FAIL OpenWrt $rel: ubus call service set $1"; exit 1; }
}
svc_gone() {
	ubus call service delete "{\"name\":\"$1\"}" >/dev/null 2>&1 || true
}
# wait_running NAME yes|no: until procd says an instance of NAME runs (or none does), 20 s at most
wait_running() {
	n=0
	while :; do
		r=$(ubus call service list "{\"name\":\"$1\"}" | jsonfilter -e "@[\"$1\"].instances[*].running" 2>/dev/null | grep -cx true) || true
		if [ "$2" = yes ] && [ "${r:-0}" -gt 0 ]; then return 0; fi
		if [ "$2" = no ] && [ "${r:-0}" = 0 ]; then return 0; fi
		n=$((n + 1))
		[ "$n" -le 20 ] || { echo "FAIL OpenWrt $rel: procd: $1 running=$2 not reached"; ubus call service list; fail=1; return 1; }
		sleep 1
	done
}

echo secret >"$t/root-only"
chmod 0600 "$t/root-only"
: >"$t/empty"
fail=0
# reset: a run directory of the agent's user with nothing in it
reset() {
	rm -rf "$run"
	mkdir "$run"
	chown nobody "$run"
}
# is NAME WANT: the plugin's answer to status, without blanks, is WANT
is() {
	got=$(sh "$t/plugin" call status 2>"$t/err" | tr -d ' \t\n')
	if [ "$got" != "$2" ]; then
		echo "FAIL OpenWrt $rel (setsid: $has): $1: got '$got', want '$2'"
		sed 's/^/     stderr: /' "$t/err"
		fail=1
	fi
}

reset
printf '{"version":"v1","node_id":"n1"}' >"$st"
chown nobody "$st"
is "a status file" '{"raw":"{\"version\":\"v1\",\"node_id\":\"n1\"}"}'
reset
is "no status file, procd does not know the service" '{"not_running":true}'
# an instance that runs: the agent, or the RAM variant's downloader, before the status file
svc_set cloudme-test '{"agent":{"command":["/bin/sleep","300"]}}'
if wait_running cloudme-test yes; then
	is "no status file, procd runs the agent" '{"starting":true}'
	printf '{"version":"v1"}' >"$st"
	chown nobody "$st"
	is "a status file while procd runs the agent" '{"raw":"{\"version\":\"v1\"}"}'
	reset
fi
svc_set cloudme-test '{"fetcher":{"command":["/bin/sleep","300"]}}'
if wait_running cloudme-test yes; then
	is "no status file, procd runs the RAM variant's downloader" '{"starting":true}'
fi
# another service that runs is not the agent's
svc_gone cloudme-test
svc_set cloudme-test-other '{"agent":{"command":["/bin/sleep","300"]}}'
if wait_running cloudme-test-other yes && wait_running cloudme-test no; then
	is "no status file, only another service runs" '{"not_running":true}'
fi
svc_gone cloudme-test-other
# an instance that ended (procd does not restart it: no respawn), and a service with none
svc_set cloudme-test '{"agent":{"command":["/bin/true"]}}'
if wait_running cloudme-test no; then
	is "no status file, the agent's instance ended" '{"not_running":true}'
fi
svc_set cloudme-test '{}'
if wait_running cloudme-test no; then
	is "no status file, the service has no instance (disabled)" '{"not_running":true}'
fi
svc_gone cloudme-test
reset
: >"$st"
chown nobody "$st"
is "an empty status file (the agent has not written its status yet)" '{"starting":true}'
reset
: >"$st"
chmod 0600 "$st"
is "an empty status file only root can read" '{"starting":true}'
reset
printf 'not-json{' >"$st"
chown nobody "$st"
is "a status file that is not JSON (the page says so)" '{"raw":"not-json{"}'
reset
head -c 100 /dev/zero >"$st"
chown nobody "$st"
is "NUL bytes only" '{"unusable":true}'
reset
printf '{"version":"v1"}' >"$st"
chmod 0600 "$st"
is "a status file the agent's user can not read" '{"unusable":true}'
reset
head -c 1000000 /dev/zero | tr '\000' x >"$st"
chown nobody "$st"
n=$(sh "$t/plugin" call status 2>"$t/err" | tr -cd x | wc -c)
[ "$n" = 65536 ] || { echo "FAIL OpenWrt $rel (setsid: $has): a huge file: $n bytes of it, want 65536"; fail=1; }
reset
ln -s "$t/root-only" "$st"
is "a link" '{"unusable":true}'
reset
ln -s "$t/empty" "$st"
is "a link to an empty file" '{"unusable":true}'
reset
mkfifo "$st"
is "a FIFO" '{"unusable":true}'
reset
mkdir "$st"
is "a directory" '{"unusable":true}'
[ "$(cat "$t/root-only")" = secret ] || { echo "FAIL the root-only file changed"; fail=1; }

[ "$fail" = 0 ] || exit 1
echo "in-luci-owrt: OpenWrt $rel (setsid: $has): OK"
