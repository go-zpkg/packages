#!/bin/sh
# builder/pass2-pins.sh <lock> [project-list...]: the PASS2-UNPINNED gate.
#
# A second pass runs recipe code in a network namespace whose only reachable
# registry is the first pass's. What it builds must therefore be what was named,
# not "the newest the registry holds today": every package it builds needs an
# EXACT pin in the lock (`<project> = { version "<exact>" ... }`, the shape
# sovereign-build.sh counts with `grep -c '= { version'`). It refuses, exit 3 and
# code PASS2-UNPINNED naming each project, BEFORE the chroot or the unshare, so a
# floating build never starts. Each argument after the lock is a whitespace
# separated list of projects (the RECIPES list); with none, every entry of the
# lock is judged and at least one must exist.
#
# Grammar of an exact version, quoted, one token: an optional `v`, then a digit,
# then letters, digits and . _ + -. Refused: an empty value, a range operator
# (^ ~ < > = @ * , space), a wildcard segment (x, X, *), and a dist-tag
# (latest, next, ...) which does not start with a digit.
#
# A project is matched by its WHOLE key, quoted or bare, never as a suffix, and
# EVERY entry of that key must be exact: a ranged duplicate cannot hide behind
# an exact one.
set -eu
set -f

lock="${1:-}"
[ $# -eq 0 ] || shift
fail() { echo "::error::PASS2-UNPINNED: $*" >&2; exit 3; }

[ -n "$lock" ] || fail "a second pass names no lock, so nothing it builds is pinned; give a lock with an exact pin per project"
[ -r "$lock" ] || fail "no lock at $lock, so nothing it builds is pinned"

nl='
'
projects=""
for a in "$@"; do
  for w in $a; do projects="$projects$w$nl"; done
done

good=""
bad=""
lines="$(grep -E '=[[:space:]]*\{[[:space:]]*version' "$lock" || true)"
if [ -n "$lines" ]; then
  while IFS= read -r line; do
    line="${line#"${line%%[![:space:]]*}"}"
    key="${line%%=*}"
    key="${key%"${key##*[![:space:]]}"}"
    case "$key" in
      \"*\") key="${key#\"}"; key="${key%\"}" ;;
    esac
    rest="${line#*=}"
    rest="${rest#"${rest%%[![:space:]]*}"}"   # at "{ version ..."
    rest="${rest#\{}"
    rest="${rest#"${rest%%[![:space:]]*}"}"
    rest="${rest#version}"
    rest="${rest#"${rest%%[![:space:]]*}"}"
    case "$rest" in =*) rest="${rest#=}"; rest="${rest#"${rest%%[![:space:]]*}"}" ;; esac
    ver=""
    case "$rest" in
      \"*) ver="${rest#\"}"; ver="${ver%%\"*}" ;;
    esac
    if printf '%s\n' "$ver" | grep -qE '^v?[0-9][0-9A-Za-z._+-]*$' &&
       ! printf '%s\n' "$ver" | grep -qE '(^|[.])[xX]([.]|$)'; then
      good="$good$key$nl"
    else
      bad="$bad$key$nl"
    fi
  done <<EOF
$lines
EOF
fi

unpinned=""
if [ -z "$projects" ]; then
  [ -n "$good$bad" ] || fail "the lock $lock holds no pin (no '<project> = { version ...' line)"
  unpinned="$(printf '%s' "$bad" | while IFS= read -r k; do printf ' %s' "$k"; done)"
else
  while IFS= read -r p; do
    [ -n "$p" ] || continue
    case "$nl$bad" in *"$nl$p$nl"*) unpinned="$unpinned $p"; continue ;; esac
    case "$nl$good" in *"$nl$p$nl"*) ;; *) unpinned="$unpinned $p" ;; esac
  done <<EOF
$projects
EOF
fi
[ -z "$unpinned" ] || fail "no exact pin in $lock for:$unpinned"
echo "pass 2 pins: every project is pinned exactly in $lock"
