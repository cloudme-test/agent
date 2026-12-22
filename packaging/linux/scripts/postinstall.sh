#!/bin/sh
# Runs as root. /etc/cloudme-test holds the owner's settings (agent.conf and, from
# the install script, extra-ca.pem) and is root's: root:cloudme-test 0750, so the
# agent can read it but not change anything in it. What the agent writes (identity.json,
# state, upgrades) is in /var/lib/cloudme-test, which the unit makes (StateDirectory).
# A settings file that is not a regular file is replaced, never followed.
set -e
dir=/etc/cloudme-test
conf=$dir/agent.conf
if [ -L "$dir" ]; then
  echo "cloudme-test-agent: $dir is a symbolic link; not configuring it" >&2
  exit 1
fi
install -d -o root -g cloudme-test -m 0750 "$dir"
# The settings file is the owner's: root writes it, the agent's group reads it (it
# holds the token). An existing regular file is left alone, owner and mode too. The
# default is staged in /etc and put in place with a rename (mv -T: the target is
# never taken for a directory to move into), so agent.conf is never half written and
# a link in its place, also one to a directory, is replaced instead of followed.
if [ -L "$conf" ] || { [ -e "$conf" ] && [ ! -f "$conf" ]; }; then rm -rf -- "$conf"; fi
if [ ! -e "$conf" ]; then
  new=/etc/.cloudme-test-agent.conf.new
  rm -f "$new"
  install -o root -g cloudme-test -m 0640 /usr/share/cloudme-test-agent/agent.conf "$new"
  mv -fT "$new" "$conf"
fi
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload || true
  systemctl enable cloudme-test.service >/dev/null 2>&1 || true
  # Without a token the agent just waits (status "need_token") until the owner adds one.
  systemctl restart cloudme-test.service || true
fi
exit 0
