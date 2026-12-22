#!/usr/bin/env bash
# Drift check: the test build matrix (arches.txt) must list the same builds as
# release matrix (server/internal/release/targets.go). It compares
# what arches.txt implies (server flavor for every arch with server=1, router
# flavor for every arch, tier "main" for main=1 and "experimental" otherwise)
# with the output of `go run ./server/cmd/cmt-release targets`, one
# "flavor<TAB>arch<TAB>main|experimental" line per build. Any difference fails
# with a diff. (cmt-release prints no GOARCH or pinned variables, so those two
# columns of arches.txt are not covered by this check.)
# Usage: check-arches.sh <file with the output of cmt-release targets>
set -euo pipefail
got="${1:?usage: check-arches.sh <cmt-release-targets-output>}"
here="$(cd "$(dirname "$0")/.." && pwd)"
want="$(mktemp)"; have="$(mktemp)"
trap 'rm -f "$want" "$have"' EXIT
{
  while read -r arch _goarch _env main server; do
    case "$arch" in ""|\#*) continue ;; esac
    case "$main$server" in
      [01][01]) ;;
      *) echo "check-arches: arches.txt: bad main/server columns for $arch: '$main' '$server'" >&2; exit 2 ;;
    esac
    tier=experimental
    if [ "$main" = 1 ]; then tier=main; fi
    if [ "$server" = 1 ]; then printf 'server\t%s\t%s\n' "$arch" "$tier"; fi
    printf 'router\t%s\t%s\n' "$arch" "$tier"
  done < "$here/arches.txt"
} | LC_ALL=C sort > "$want"
LC_ALL=C sort "$got" > "$have"
if ! diff -u --label 'arches.txt (implied builds)' --label 'cmt-release targets' "$want" "$have"; then
  echo "check-arches: agent/packaging/arches.txt differs from the release matrix of cmt-release (see above); keep both in sync" >&2
  exit 1
fi
echo "check-arches: OK ($(wc -l < "$want" | tr -d ' ') builds)"
