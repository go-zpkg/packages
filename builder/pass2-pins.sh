#!/bin/sh
# builder/pass2-pins.sh <lock> [project...]: the PASS2-UNPINNED gate.
#
# A second pass runs recipe code in a network namespace whose only reachable
# registry is the first pass's. What it builds must therefore be what was named,
# not "the newest the registry holds today": every package it builds needs an
# EXACT pin in the lock (`<project> = { version "<exact>" ... }`, the shape
# sovereign-build.sh counts with `grep -c '= { version'`). It refuses, exit 3 and
# code PASS2-UNPINNED naming each project, BEFORE the chroot or the unshare, so a
# floating build never starts. Projects are the arguments (the RECIPES list);
# with none, every entry of the lock is judged and at least one must exist.
set -eu

lock="${1:-}"
[ $# -eq 0 ] || shift
fail() { echo "::error::PASS2-UNPINNED: $*" >&2; exit 3; }

[ -n "$lock" ] || fail "a second pass names no lock, so nothing it builds is pinned; give a lock with an exact pin per project"
[ -r "$lock" ] || fail "no lock at $lock, so nothing it builds is pinned"

# An exact version is one token: no range operator, wildcard, comma or space.
exact='"[0-9A-Za-z][0-9A-Za-z._+-]*"'
unpinned=""
if [ $# -eq 0 ]; then
  grep -qE '= \{ version' "$lock" || fail "the lock $lock holds no pin (no '<project> = { version ...' line)"
  if bad="$(grep -E '= \{ version' "$lock" | grep -vE "= \{ version[ =]*$exact")"; then
    unpinned="$bad"
  fi
else
  for p in "$@"; do
    line="$(grep -F -e "\"$p\" = { version" -e "$p = { version" "$lock" | head -n 1 || true)"
    if [ -z "$line" ] || ! printf '%s\n' "$line" | grep -qE "= \{ version[ =]*$exact"; then
      unpinned="$unpinned $p"
    fi
  done
fi
[ -z "$unpinned" ] || fail "no exact pin in $lock for:$unpinned"
echo "pass 2 pins: every project is pinned exactly in $lock"
