#!/bin/sh
# Install the resolver a sovereign rootfs reads: builder/rootfs-resolv.sh <rootfs>.
#
# Pass-1 hardening, NEVER THE HOST'S STUB. On a systemd-resolved host
# /etc/resolv.conf names 127.0.0.53, a listener that may not exist in the
# network namespace of the job container or chroot that copied the file. (It
# was NOT the cause of seed pass 2z7, which was a pass 2 in a network
# namespace with no resolver at all.) The upstream list systemd-resolved keeps
# for exactly this is /run/systemd/resolve/resolv.conf; it is read first. Any loopback
# nameserver is dropped from whichever file is used. If no real nameserver is
# left the file is written with none (and a warning), so the build's DNS gate
# (builder/dns-gate.sh, code ROOTFS-DNS-UNREACHABLE) refuses with a named reason
# instead of a stub that looks configured.
set -eu

root="${1:?rootfs}"
dest="$root/etc/resolv.conf"
mkdir -p "$root/etc"

for src in /run/systemd/resolve/resolv.conf /etc/resolv.conf; do
  [ -r "$src" ] || continue
  # Resolver lines only, loopback nameservers removed (127.0.0.0/8, ::1).
  if grep -E '^(nameserver|search|domain|options)[[:space:]]' "$src" \
       | grep -vE '^nameserver[[:space:]]+(127\.|::1([[:space:]]|$))' > "$dest.new"; then
    if grep -qE '^nameserver[[:space:]]' "$dest.new"; then
      mv "$dest.new" "$dest"
      echo "rootfs resolv.conf: from $src"
      exit 0
    fi
  fi
  rm -f "$dest.new"
done

echo "::warning::no upstream nameserver on this host (only loopback stubs, or none): the rootfs gets an empty resolv.conf"
: > "$dest"
