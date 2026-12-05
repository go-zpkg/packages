#!/bin/sh
# DNS gate, run INSIDE the sovereign rootfs before `zpkb factory`:
# builder/dns-gate.sh [name...]   (default: ftp.gnu.org github.com)
#
# Refusal code ROOTFS-DNS-UNREACHABLE: a name zpkb needs does not resolve from
# in here. Seed pass 2z7 learned that after 44 projects had each failed on
# `lookup ftp.gnu.org ... connection refused`; the check costs one lookup per
# name and runs before any of them. A gate that cannot judge (no `getent`) is
# not a pass, so that refuses too.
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
    echo "::error::ROOTFS-DNS-UNREACHABLE: $name does not resolve inside the rootfs (resolv.conf: $(grep -E '^nameserver' /etc/resolv.conf 2>/dev/null | tr '\n' ' '))"
    bad=1
  fi
done
exit "$bad"
