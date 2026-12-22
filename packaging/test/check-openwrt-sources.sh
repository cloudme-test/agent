#!/usr/bin/env bash
# Static checks of the OpenWrt package sources (package.json, root/ and scripts/
# of the flash variant openwrt/ and the RAM variant openwrt-tmp/ of the agent
# package). The files both variants share must be byte-identical: the packaging
# accepts only regular files, so they are copies, not symbolic links.
# Usage: check-openwrt-sources.sh   (cwd = agent/packaging)
set -euo pipefail
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail=0
bad() { echo "$*"; fail=1; }
init=root/etc/init.d/cloudme-test
shared=(root/etc/init.d/cloudme-test root/etc/config/cloudme-test root/etc/capabilities/cloudme-test.json
        root/lib/upgrade/keep.d/cloudme-test scripts/postinst scripts/prerm scripts/postrm)
for d in openwrt openwrt-tmp; do
  jq -e '.name and .description and .license and .section' "$d/package.json" >/dev/null || bad "$d/package.json incomplete"
  jq -e '.maintainer == "Cloud.me Test <support@cloud.me>"' "$d/package.json" >/dev/null || bad "$d/package.json: wrong maintainer"
  [ -x "$d/$init" ] || bad "$d: init script not executable"
  sh -n "$d/$init" || bad "$d: init script has a syntax error"
  # The init script is written for ash with rc.common's functions (not defined here).
  shellcheck -s dash "$d/$init" || bad "shellcheck $d/$init"
  jq -e . "$d/root/etc/capabilities/cloudme-test.json" >/dev/null || bad "$d: capabilities file is not JSON"
  jq -e '[.bounding, .effective, .ambient, .permitted, .inheritable] | all(. == ["CAP_NET_RAW"])' \
    "$d/root/etc/capabilities/cloudme-test.json" >/dev/null || bad "$d: the capabilities file must name CAP_NET_RAW and nothing else"
  for s in postinst prerm postrm; do
    if [ -x "$d/scripts/$s" ]; then
      sh -n "$d/scripts/$s" || bad "$d/scripts/$s has a syntax error"
      shellcheck -s sh "$d/scripts/$s" || bad "shellcheck $d/scripts/$s"
    else
      bad "$d/scripts/$s missing or not executable"
    fi
  done
  # What the process manager must do for the agent (it exits on purpose after an
  # upgrade or a rollback and has to come back every time).
  grep -q 'procd_set_param respawn 3600 5 0$' "$d/$init" || bad "$d: the agent instance must be respawned without limit (respawn 3600 5 0)"
  for s in stdout stderr; do
    grep -q "procd_set_param $s 1" "$d/$init" || bad "$d: $s must go to the procd log"
  done
  ! grep -q 'CMT_LAUNCHED' "$d/$init" || bad "$d: the service environment must not set CMT_LAUNCHED (the agent sets it itself)"
  grep -q '\[+-\]\[0-9\]\[0-9\]\[0-9\]\[0-9\])' "$d/$init" || bad "$d: date +%z must be validated before it becomes CMT_TZ_OFFSET"
  # Every CMT_* variable the init script sets is one the agent reads.
  while read -r var; do
    [ "$var" = CMT_PLATFORM ] && continue   # read by the platform package, not a settings key
    grep -q "\"$var\"" ../runtime/settings/settings.go || bad "$d: $var is not a setting of the agent"
  done < <(grep -o 'CMT_[A-Z][A-Z_]*' "$d/$init" | sort -u)
done
jq -e '.name == "cloudme-test-agent" and .binary == "/usr/bin/cloudme-test-agent" and .conflicts == ["cloudme-test-agent-tmp"]
       and .conffiles == ["/etc/config/cloudme-test"] and (.depends | index("procd-ujail")) and (.depends | index("ca-bundle"))' \
  openwrt/package.json >/dev/null || bad "openwrt/package.json: name, binary, conflicts, conffiles or depends wrong"
jq -e '.name == "cloudme-test-agent-tmp" and (has("binary") | not) and .conflicts == ["cloudme-test-agent"]
       and .conffiles == ["/etc/config/cloudme-test"] and (.depends | index("procd-ujail")) and (.depends | index("ca-bundle"))
       and (.depends | index("usign"))' \
  openwrt-tmp/package.json >/dev/null || bad "openwrt-tmp/package.json: name, binary, conflicts, conffiles or depends wrong (usign checks the release signature)"
# The RAM variant checks the release signature of what it downloads with the key the agent
# has built in: the copy it ships must list that key.
# The file has one key per line: during a key rotation the old key and the new one.
# canon_keys FILE MAX: FILE holds 1 to MAX lines, each a key in canonical form: the standard base64 of
# 32 bytes (43 characters, the last with its two unused bits zero, then "="), nothing else on the line,
# a newline after the last one (fetch.sh takes only such lines when it follows the key chain, and they
# decode and encode again to the same text).
canon_keys() {
  local n
  [ -s "$1" ] && [ "$(tail -c 1 "$1" | od -An -tx1 | tr -d ' \n')" = 0a ] || return 1
  ! grep -qvE '^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$' "$1" || return 1
  n="$(wc -l < "$1" | tr -d ' ')"
  [ "$n" -ge 1 ] && [ "$n" -le "$2" ]
}
ramkeys=openwrt-tmp/root/usr/share/cloudme-test/release-ed25519.pub
grep -qxF "$(tr -d '[:space:]' < ../keys/release-ed25519.pub)" "$ramkeys" \
  || bad "$ramkeys does not list the key of agent/keys/release-ed25519.pub"
canon_keys "$ramkeys" 4 || bad "$ramkeys must hold 1 to 4 keys, one per line, each canonical base64 of 32 bytes and nothing else"
# From v1.5 the RAM variant also commits to the next release key, the one the agent has built in as
# its commitment: the first link of the key chain may only lead there.
# next_key_ok AGENT PACKAGE: the commitments agree: both files there with the same bytes (one
# canonical key), or neither there.
next_key_ok() {
  if [ -s "$1" ] || [ -e "$2" ]; then
    canon_keys "$2" 1 && cmp -s "$1" "$2"
  fi
}
ramnext=openwrt-tmp/root/usr/share/cloudme-test/release-ed25519-next.pub
next_key_ok ../keys/release-ed25519-next.pub "$ramnext" \
  || bad "$ramnext must be agent/keys/release-ed25519-next.pub byte for byte (one canonical key), or neither file must exist"
# The checks of the key files find what they are meant to find (fetch.sh takes only keys in canonical
# form, one per line, when it follows the chain): canon_keys FILE MAX accepts 1 to MAX lines, each the
# standard base64 of 32 bytes in canonical form (unused bits zero), nothing else on the line, a newline
# at the end; next_key_ok wants the same bytes in both files, or neither file.
k1=Q+JuTDDmgxZBAakPxaVh7Pm80bIZCoFgFJmmD/G3MLA=
k2=OMD3YKcjLL3tV4EmUL5HhIG8sMH/CsCsubzv/OzpVTo=
printf '%s\n' "$k1" > "$work/one"
printf '%s\n%s\n' "$k1" "$k2" > "$work/two"
canon_keys "$work/one" 1 || bad "canon_keys refuses a canonical key"
canon_keys "$work/two" 4 || bad "canon_keys refuses two canonical keys"
printf '%s\n' "Q+JuTDDmgxZBAakPxaVh7Pm80bIZCoFgFJmmD/G3MLB=" > "$work/noncanon"   # unused bits set
printf '%s \n' "$k1" > "$work/space"
printf '%s\r\n' "$k1" > "$work/crlf"
printf '%s' "$k1" > "$work/nonl"
printf '%s\n\n' "$k1" > "$work/blank"
printf '%s\n' "${k1%=}" > "$work/nopad"
printf '%s\n' "$k1$k1" > "$work/long"
: > "$work/empty"
# one canonical key and one spelt otherwise (review keyB-3, N-3: every line, not only one, must be canonical)
printf '%s\n%s\n' "$k1" "Q+JuTDDmgxZBAakPxaVh7Pm80bIZCoFgFJmmD/G3MLB=" > "$work/mixed"
printf '%s\n%s\n' "Q+JuTDDmgxZBAakPxaVh7Pm80bIZCoFgFJmmD/G3MLB=" "$k1" > "$work/mixed2"
for x in noncanon space crlf nonl blank nopad long empty mixed mixed2; do
  if canon_keys "$work/$x" 4; then bad "canon_keys takes the key file '$x'"; fi
done
if canon_keys "$work/two" 1; then bad "canon_keys takes two keys where one is allowed"; fi
cp "$work/one" "$work/same"
next_key_ok "$work/one" "$work/same" || bad "next_key_ok refuses the same key"
next_key_ok "$work/none-a" "$work/none-b" || bad "next_key_ok refuses no commitment on both sides"
printf '%s\n' "$k2" > "$work/other"
for x in "one other" "one space" "one none-b" "none-a one"; do
  read -r a b <<< "$x"
  if next_key_ok "$work/$a" "$work/$b"; then bad "next_key_ok takes $a against $b"; fi
done
for f in "${shared[@]}"; do
  cmp -s "openwrt/$f" "openwrt-tmp/$f" || bad "openwrt/$f and openwrt-tmp/$f differ"
done
# A firmware upgrade (sysupgrade) keeps what keep.d lists: the identity and state, and the settings
# (the apk feeds carry no conffiles, so /etc/config/cloudme-test is not protected by the package manager there).
for d in openwrt openwrt-tmp; do
  [ "$(cat "$d/root/lib/upgrade/keep.d/cloudme-test")" = "$(printf '/etc/cloudme-test/\n/etc/config/cloudme-test')" ] \
    || bad "$d: keep.d/cloudme-test must list /etc/cloudme-test/ and /etc/config/cloudme-test"
done
[ ! -e openwrt/root/usr/bin/cloudme-test-agent ] || bad "the binary is added by cmt-release, not kept under root/"
# Only the RAM variant has the downloader, and the flash variant's init script must not need it.
[ ! -e openwrt/root/usr/libexec/cloudme-test/fetch.sh ] || bad "the flash variant must not carry fetch.sh"
f=openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh
if [ -x "$f" ]; then
  sh -n "$f" || bad "$f has a syntax error"
  shellcheck -s sh "$f" || bad "shellcheck $f"
else
  bad "$f missing or not executable"
fi
# The binary of the RAM variant is in a directory of root's, outside the two the agent
# owns (/tmp/cloudme-test, /etc/cloudme-test): the init script starts what fetch.sh
# keeps there. fetch.sh runs as root, so outside comments it names nothing of the
# agent's except the pin file it reads.
fdir="$(sed -n 's/^DIR=//p' "$f")"
[ "$fdir" = /tmp/cloudme-test-pkg ] || bad "$f must keep the binary in /tmp/cloudme-test-pkg, not in '$fdir'"
for d in openwrt openwrt-tmp; do
  grep -qx "TMPBIN=$fdir/cloudme-test-agent" "$d/$init" || bad "$d/$init: TMPBIN is not where fetch.sh puts the binary"
done
code="$(grep -v '^[[:space:]]*#' "$f")"
case "$code" in
  */tmp/cloudme-test | */tmp/cloudme-test[!-]*) bad "$f refers to /tmp/cloudme-test, which the agent owns" ;;
esac
while IFS= read -r line; do
  case "$line" in
    */etc/cloudme-test*) [ "$line" = "PIN=/etc/cloudme-test/pin" ] || bad "$f refers to /etc/cloudme-test other than to read the pin file: $line" ;;
  esac
done <<< "$code"
# Root never works inside a directory the agent can write while the agent may run: no command
# of the init script, the maintainer scripts, the installer or the downloader creates, removes,
# renames, copies, links, chmods or chowns anything below /etc/cloudme-test or /tmp/cloudme-test
# (written as a literal path, or as $CONF, $RUN, $CONF_DIR, $RUN_DIR, quoted or not, with or
# without braces, and the agent's files $STATUS and $PIN), and nothing is redirected into them.
# A line that is safe for a reason the check can not see (the agent is stopped, the directory
# is still root's) says so: "# allowed: <why>".
inpath='(\$\{?(CONF|RUN|CONF_DIR|RUN_DIR)\}?/|\$\{?(STATUS|PIN)\}?([^A-Za-z0-9_]|$)|/etc/cloudme-test/|/tmp/cloudme-test/)'
writes="(^|[[:space:];&|(!])(mkdir|rm|mv|mktemp|chown|chmod|touch|cp|ln|tee|sed[[:space:]]+-i)[[:space:]][^;&|]*$inpath|>{1,2}[[:space:]]*\"?$inpath"
inside_writes() { # file: the lines that do one of those things, comments and "# allowed:" lines left out
  grep -nE "$writes" "$1" | grep -vE '^[0-9]+:[[:space:]]*#' | grep -v '# allowed: ' || true
}
# the check itself finds what it is meant to find
printf '%s\n' 'rm -f "${RUN}/bin"' 'touch /tmp/cloudme-test/x' 'ln -s /x $CONF/y' 'echo x > "$CONF_DIR/f"' 'chmod 0777 $RUN/bin' \
  'cp a "$STATUS"' 'mkdir /etc/cloudme-test/state' 'x=1; mv a ${RUN_DIR}/b' 'sed -i d "$PIN"' > "$work/bad.sh"
[ "$(inside_writes "$work/bad.sh" | wc -l)" = 9 ] || bad "the check of writes inside the agent's directories misses: $(inside_writes "$work/bad.sh")"
printf '%s\n' 'rm -f "$RUN"' 'chown -h a "$RUN"' 'mv -- "$RUN" "$q/"' 'mkdir -p "$CONF"' '[ -e "$RUN/bin" ]' 'dir_ok "$RUN/bin"' \
  '--log-file "$RUN/agent.log"' 'rm -f "$DIR/pin"' 'rm -f x # allowed: test' > "$work/good.sh"
[ -z "$(inside_writes "$work/good.sh")" ] || bad "the check of writes inside the agent's directories flags: $(inside_writes "$work/good.sh")"
for f in openwrt/"$init" openwrt-tmp/"$init" openwrt/scripts/postinst openwrt/scripts/postrm openwrt-tmp/scripts/postinst \
         openwrt-tmp/scripts/postrm openwrt-install.sh openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh \
         ../luci/luci-app-cloudme-test/root/usr/libexec/rpcd/luci.cloudme-test; do
  found="$(inside_writes "$f")"
  [ -z "$found" ] || bad "$f works inside a directory of the agent: $found"
done
# The init script: prep_run chowns with -h and has no chmod; nothing walks a tree (find, rm -r);
# what is set aside is renamed into a directory made in /tmp itself.
for d in openwrt openwrt-tmp; do
  body="$(sed -n '/^prep_run()/,/^}/p' "$d/$init")"
  case "$body" in *"chown -h "*) ;; *) bad "$d/$init: prep_run must chown -h" ;; esac
  case "$body" in *chmod*) bad "$d/$init: prep_run must not chmod (it follows links)" ;; esac
  code="$(grep -v '^[[:space:]]*#' "$d/$init")"
  if grep -qE '(^|[^a-z_])find |rm -r|rm -fr' <<< "$code"; then bad "$d/$init walks or removes a tree"; fi
  grep -q 'mktemp -d "\$RUN.untrusted.XXXXXX"' "$d/$init" || bad "$d/$init: the directory things are set aside into must be made next to \$RUN, in /tmp"
  grep -q 'procd_add_jail cloudme-test .*requirejail' "$d/$init" || bad "$d/$init: the jail must be required (requirejail)"
done
# The readers of the agent's files run detached: their own session, stdin /dev/null, 3 to 9 closed.
for f in openwrt-install.sh openwrt-tmp/root/usr/libexec/cloudme-test/fetch.sh ../luci/luci-app-cloudme-test/root/usr/libexec/rpcd/luci.cloudme-test; do
  body="$(sed -n '/^read_as_agent()/,/^}/p' "$f")"
  for want in 'setsid start-stop-daemon' '/dev/null' '3>&- 4>&- 5>&- 6>&- 7>&- 8>&- 9>&-' 'command -v setsid' 'read_detached "$1" "$2" "$3"'; do
    case "$body" in *"$want"*) ;; *) bad "$f: read_as_agent lacks $want" ;; esac
  done
  # Without setsid (OpenWrt 23.05 and older): start-stop-daemon -b (setsid, stdio /dev/null, the
  # other descriptors closed), as the agent's user, into a directory of root's the user can only
  # pass through.
  body="$(sed -n '/^read_detached()/,/^}/p' "$f")"
  for want in 'start-stop-daemon -S -b -m -c "$AGENT_USER"' 'chmod 0711 "$rd"' 'chown "$AGENT_USER" "$rd/out"' '</dev/null >/dev/null 2>&1'; do
    case "$body" in *"$want"*) ;; *) bad "$f: read_detached lacks $want" ;; esac
  done
done
[ "$fail" = 0 ] && echo "check-openwrt-sources: OK"
exit "$fail"
