#!/bin/sh
# DNS gate, run INSIDE the sovereign rootfs before `zpkb factory`:
# builder/dns-gate.sh [name...]   (default: ftp.gnu.org github.com)
#
# Refusal code ROOTFS-DNS-UNREACHABLE: a name zpkb needs does not resolve from
# in here. Pass-1 hardening: a broken rootfs resolver would otherwise show up as
# one failed lookup per project; the check costs one lookup per name and runs
# before any of them. It is skipped on pass 2, whose network namespace has no
# resolver at all by design (the registry is reached by IP). A gate that cannot
# judge (no `getent`) is not a pass, so that refuses too. Shell builtins only:
# grep and tr may be missing from the rootfs.
set -u

[ "$#" -gt 0 ] || set -- ftp.gnu.org github.com

if ! command -v getent >/dev/null 2>&1; then
  echo "::error::ROOTFS-DNS-UNREACHABLE: getent is not available in the rootfs, so DNS could not be checked"
  exit 1
fi

bad=0
for name in "$@"; do
  if getent hosts "$name" >/dev/null 2>&1; then
    echo "dns-gate: $name resolves"
  else
    ns=""
    if [ -r /etc/resolv.conf ]; then
      while read -r key val _; do
        [ "$key" = nameserver ] && ns="$ns $val"
      done </etc/resolv.conf
    fi
    echo "::error::ROOTFS-DNS-UNREACHABLE: $name does not resolve inside the rootfs (nameservers:${ns:- none})"
    bad=1
  fi
done
exit "$bad"
