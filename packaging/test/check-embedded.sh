#!/usr/bin/env bash
# The one-file installers (/dl/install.sh, /dl/merlin/install.sh, /dl/macos/install.sh) embed files
# that also ship separately. Check that every embedded copy is byte-identical
# to its original.
# Usage: check-embedded.sh   (cwd = agent/packaging)
set -euo pipefail
fail=0
embedded() { # file marker: the lines of the <<'marker' here-document
  sed -n "/<<'$2'\$/,/^$2\$/p" "$1" | sed '1d;$d'
}
check() { # file marker original
  if ! embedded "$1" "$2" | cmp -s - "$3"; then
    echo "EMBEDDED COPY DIFFERS: $3 inside $1 (here-document $2)"
    embedded "$1" "$2" | diff - "$3" | head -n 20 || true
    fail=1
  fi
}
check install.sh CMT_UNIT linux/cloudme-test.service
check install.sh CMT_CONF linux/agent.conf
check merlin/install.sh CMT_SVC merlin/cloudme-test.sh
check macos/install.sh CMT_PLIST macos/me.cloud.test-agent.plist
check macos/install.sh CMT_CONF macos/agent.conf
[ "$fail" = 0 ] && echo "check-embedded: OK"
exit "$fail"
