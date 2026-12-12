#!/usr/bin/env bash
# Runs builder/sovereign-build.sh for real (as root, on a Linux host with socat
# and busybox-static) against a rootfs whose zpkx/zpkb are stubs, and asserts
# what a pass may reach from inside the chroot:
#
#   pass 2 (ZPKG_TRUSTED_KEYS set, SOVEREIGN_NET_ALLOW=127.0.0.1:5111)
#     - the allowed registry answers,
#     - another host-loopback server (127.0.0.1:5998), a public address and an
#       unrouted one are all unreachable;
#   pass 2 without SOVEREIGN_NET_ALLOW is refused before anything runs;
#   pass 1 (no ZPKG_TRUSTED_KEYS) keeps the host network and reaches :5998.
set -euo pipefail

work="${1:?work directory}"
here="$(cd "$(dirname "$0")" && pwd)"
# The pins gate is a binary built beforehand (go build -o <path> ./pass2pins),
# exactly as the build workflow does: the script never compiles it itself.
: "${PASS2PINS:?path of the built pass2pins binary}"
export PASS2PINS
mkdir -p "$work/www" "$work/pantry" "$work/overrides"
echo allowed > "$work/www/probe"

# Two servers on the HOST's loopback. Only :5111 is ever forwarded.
(cd "$work/www" && exec python3 -m http.server 5111 --bind 127.0.0.1 >/dev/null 2>&1) &
s1=$!
(cd "$work/www" && exec python3 -m http.server 5998 --bind 127.0.0.1 >/dev/null 2>&1) &
s2=$!
trap 'kill "$s1" "$s2" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do
  python3 -c 'import urllib.request as u; u.urlopen("http://127.0.0.1:5111/probe", timeout=1); u.urlopen("http://127.0.0.1:5998/probe", timeout=1)' 2>/dev/null && break
  sleep 0.2
done

newroot() {
  r="$work/$1"
  rm -rf "$r"
  mkdir -p "$r/bin" "$r/usr/local/bin"
  cp "$(command -v busybox)" "$r/bin/busybox"
  cat > "$r/usr/local/bin/zpkx" <<'EOF'
#!/bin/busybox sh
if [ "$1" = "--seed-digest" ]; then
  echo "sha256:$(/bin/busybox sha256sum "$2" | /bin/busybox cut -d' ' -f1)"
  exit 0
fi
while [ "$1" != "--" ]; do shift; done
shift
exec "$@"
EOF
  cat > "$r/usr/local/bin/zpkb" <<'EOF'
#!/bin/busybox sh
case " $* " in *" --expect=pass2 "*) pass2=1 ;; *) pass2=0 ;; esac
case " $* " in *" --seed-ledger-sha256 "*)
  # A seed pass: the ledger belongs to the outside, and a write from in here is refused.
  want=""; prev=""
  for a in "$@"; do [ "$prev" = --seed-ledger-sha256 ] && want="$a"; prev="$a"; done
  have="sha256:$(/bin/busybox sha256sum /seed-ledger.json | /bin/busybox cut -d' ' -f1)"
  [ "$want" = "$have" ] || { echo "SEED-FAIL: digest $want, ledger $have"; exit 21; }
  if echo forged >> /seed-ledger.json 2>/dev/null; then echo "SEED-FAIL: the ledger was written from inside"; exit 22; fi
  echo "SEED-OK"
  ;;
esac
if [ "$pass2" = 1 ]; then
  # What sovereign-build.sh hands a second pass: the factory told never to
  # download and to read /sources, which holds what the HOST filled and cannot
  # be written from in here (the read-only remount).
  case " $* " in *" --offline --source-dir /sources "*) ;; *) echo "SOURCES-FAIL: no --offline --source-dir /sources in: $*"; exit 31 ;; esac
  # Exactly the file the host stub wrote (sha256/0123abcd holding "stub"), not
  # merely something: the mounted directory is the one the host filled.
  [ "$(/bin/busybox cat /sources/sha256/0123abcd 2>/dev/null)" = stub ] || { echo "SOURCES-FAIL: /sources does not hold the file the host wrote"; exit 32; }
  if ( : > /sources/forged ) 2>/dev/null; then echo "SOURCES-FAIL: /sources is writable from inside"; exit 33; fi
fi
get() { /bin/busybox wget -T 3 -qO- "$1" 2>/dev/null; }
[ "$(get http://127.0.0.1:5111/probe)" = allowed ] || { echo "NETNS-FAIL: the allowed registry did not answer"; exit 11; }
if [ "$pass2" = 1 ]; then
  for u in http://127.0.0.1:5998/probe http://1.1.1.1/ http://192.0.2.1:5111/; do
    if get "$u" >/dev/null; then echo "NETNS-FAIL: reached $u"; exit 12; fi
  done
else
  [ "$(get http://127.0.0.1:5998/probe)" = allowed ] || { echo "NETNS-FAIL: pass 1 lost the host network"; exit 13; }
fi
echo "NETNS-OK pass2=$pass2"
EOF
  chmod +x "$r/usr/local/bin/zpkx" "$r/usr/local/bin/zpkb"
  # What builder/dns-gate.sh needs in a pass-1 rootfs: a /bin/sh and a getent.
  # The stub resolves every name unless the rootfs says its DNS is broken.
  ln -s busybox "$r/bin/sh"
  mkdir -p "$r/etc"
  cat > "$r/bin/getent" <<'EOF'
#!/bin/busybox sh
[ ! -e /etc/dns-broken ] || exit 2
echo "192.0.2.7 $2"
EOF
  chmod +x "$r/bin/getent"
  if [ "${dnsbroken:-}" = 1 ]; then : > "$r/etc/dns-broken"; fi
}

run() { # <name> <expect> [env...]
  name="$1"; expect="$2"; shift 2
  newroot "$name"
  env SOVEREIGN_STRICT=0 SOVEREIGN_LOG="$work/$name.log" PUBLISH_TO=oci://http://127.0.0.1:5111/x "$@" \
    "$here/sovereign-build.sh" "$work/$name" "$work/pantry" "$work/overrides" "$expect"
}

# A pass 2 needs a lock pinning exactly what it builds (PASS2-UNPINNED, judged
# before the namespace exists), so the pass-2 cases carry one.
# The REAL lock shape (lockfile_version + a locked block), which pass2pins parses.
cat > "$work/pass2.lock.hcl" <<'LOCK_EOF'
lockfile_version = 1
locked = {
  "lz4.org" = { version = "1.10.0", spec = "s", tag = "v1.10.0" }
}
LOCK_EOF
# A pass 2 also fetches its sources on the host, before the namespace, with the
# host's `zpkb sources --lock L --out DIR`, and refuses a lock with no sidecar
# (PASS2-SOURCES-MISSING). The host zpkb here is a stub that fills nothing: this
# test judges the namespace, not the fetch (zpkb's own tests judge that).
printf 'format 2\n' > "$work/pass2.lock.hcl.sources"
mkdir -p "$work/hostbin"
# It records its argv, fails when $work/hostzpkb.fail exists (PASS2-SOURCES-REFUSED),
# and otherwise fills DIR/sha256/<hex> as the real one does, so the namespace side
# can prove that the directory the host filled is the one it mounts.
cat > "$work/hostbin/zpkb" <<EOF
#!/bin/sh
echo "\$*" >> "$work/hostzpkb.argv"
[ "\$1" = sources ] || { echo "stub host zpkb: unexpected \$*" >&2; exit 2; }
[ ! -e "$work/hostzpkb.fail" ] || { echo "SOURCE-DIGEST-MISMATCH (stub)" >&2; exit 1; }
[ "\$2" = --lock ] && [ "\$4" = --out ] || { echo "stub host zpkb: want sources --lock L --out D, got \$*" >&2; exit 2; }
mkdir -p "\$5/sha256"
echo stub > "\$5/sha256/0123abcd"
EOF
chmod +x "$work/hostbin/zpkb"
origpath="$PATH"
export PATH="$work/hostbin:$PATH"

# 1: pass 2, one allowed endpoint.
run pass2 --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx SOVEREIGN_NET_ALLOW=127.0.0.1:5111 LOCK="$work/pass2.lock.hcl" \
  SOVEREIGN_SOURCE_DIR="$work/pass2-src"
grep -q 'NETNS-OK pass2=1' "$work/pass2.log" || { echo "pass 2 did not report NETNS-OK pass2=1 (a stub exit 32 means /sources lacked the file the host wrote):"; cat "$work/pass2.log"; exit 1; }
# The host fetched with the lock it was given and into the directory it then
# mounted (the factory stub saw that directory's file, read-only, at /sources).
[ "$(cat "$work/hostzpkb.argv")" = "sources --lock $work/pass2.lock.hcl --out $work/pass2-src" ] || {
  echo "the host zpkb was called as: $(cat "$work/hostzpkb.argv")"; exit 1; }

# 1b: a lock with no sidecar is refused on the host, and nothing ran.
cp "$work/pass2.lock.hcl" "$work/nosidecar.lock.hcl"
rc=0
run nosidecar --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx SOVEREIGN_NET_ALLOW=127.0.0.1:5111 \
  LOCK="$work/nosidecar.lock.hcl" SOVEREIGN_SOURCE_DIR="$work/nosidecar-src" > "$work/nosidecar.out" 2>&1 || rc=$?
[ "$rc" = 1 ] && grep -q 'PASS2-SOURCES-MISSING' "$work/nosidecar.out" || { echo "a lock with no sidecar was not refused (rc $rc)"; cat "$work/nosidecar.out"; exit 1; }
if [ -e "$work/nosidecar.log" ] && grep -q NETNS "$work/nosidecar.log"; then
  echo "a lock with no sidecar reached the namespace"; exit 1
fi

# 1c: `zpkb sources` exiting non-zero (a digest mismatch, a stale sidecar) is
# refused before the namespace, and nothing ran.
: > "$work/hostzpkb.fail"
rc=0
run sourcesfail --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx SOVEREIGN_NET_ALLOW=127.0.0.1:5111 \
  LOCK="$work/pass2.lock.hcl" SOVEREIGN_SOURCE_DIR="$work/sourcesfail-src" > "$work/sourcesfail.out" 2>&1 || rc=$?
rm -f "$work/hostzpkb.fail"
[ "$rc" = 1 ] && grep -q 'PASS2-SOURCES-REFUSED' "$work/sourcesfail.out" || { echo "a failing zpkb sources was not refused (rc $rc)"; cat "$work/sourcesfail.out"; exit 1; }
if [ -e "$work/sourcesfail.log" ] && grep -q NETNS "$work/sourcesfail.log"; then
  echo "a failed source fetch reached the namespace"; exit 1
fi

# 1d: no zpkb on the host's PATH is refused (PASS2-SOURCES-MISSING), and nothing ran.
# The PATH is the original one, without the stub directory; a real zpkb there
# would make this case meaningless, so that is an error of the test itself.
if PATH="$origpath" command -v zpkb >/dev/null 2>&1; then
  echo "a zpkb is on the host PATH outside the stub directory: case 1d cannot run"; exit 1
fi
rc=0
run nozpkb --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx SOVEREIGN_NET_ALLOW=127.0.0.1:5111 \
  LOCK="$work/pass2.lock.hcl" SOVEREIGN_SOURCE_DIR="$work/nozpkb-src" PATH="$origpath" > "$work/nozpkb.out" 2>&1 || rc=$?
[ "$rc" = 1 ] && grep -q 'PASS2-SOURCES-MISSING: zpkb is not on the host PATH' "$work/nozpkb.out" || { echo "a missing host zpkb was not refused (rc $rc)"; cat "$work/nozpkb.out"; exit 1; }
if [ -e "$work/nozpkb.log" ] && grep -q NETNS "$work/nozpkb.log"; then
  echo "a missing host zpkb reached the namespace"; exit 1
fi

# 2: pass 2 with no allow-list is refused, and nothing ran.
if run refused --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx LOCK="$work/pass2.lock.hcl" SOVEREIGN_SOURCE_DIR="$work/refused-src"; then
  echo "pass 2 without SOVEREIGN_NET_ALLOW was accepted"; exit 1
fi
if [ -e "$work/refused.log" ] && grep -q NETNS "$work/refused.log"; then
  echo "pass 2 without SOVEREIGN_NET_ALLOW ran"; exit 1
fi

# 2b: the gate itself refuses a RANGED pin: exit 3, PASS2-UNPINNED, and nothing ran.
cat > "$work/ranged.lock.hcl" <<'LOCK_EOF'
lockfile_version = 1
locked = {
  "lz4.org" = { version = "~1", spec = "s", tag = "v1" }
}
LOCK_EOF
printf 'format 2\n' > "$work/ranged.lock.hcl.sources"
rc=0
run ranged --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx SOVEREIGN_NET_ALLOW=127.0.0.1:5111 \
  LOCK="$work/ranged.lock.hcl" > "$work/ranged.out" 2>&1 || rc=$?
[ "$rc" = 3 ] || { echo "a ranged pin must exit 3, got $rc"; cat "$work/ranged.out"; exit 1; }
grep -q 'PASS2-UNPINNED' "$work/ranged.out" || { echo "no PASS2-UNPINNED for a ranged pin"; cat "$work/ranged.out"; exit 1; }
if [ -e "$work/ranged.log" ] && grep -q NETNS "$work/ranged.log"; then
  echo "a ranged pin reached the namespace"; exit 1
fi
# A missing binary is refused, never replaced by go run.
rc=0
PASS2PINS="$work/absent" run nobin --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx SOVEREIGN_NET_ALLOW=127.0.0.1:5111 \
  LOCK="$work/pass2.lock.hcl" > "$work/nobin.out" 2>&1 || rc=$?
[ "$rc" = 1 ] && grep -q 'PASS2PINS-MISSING' "$work/nobin.out" || { echo "a missing gate binary was not refused (rc $rc)"; cat "$work/nobin.out"; exit 1; }

# A directory passes [ -x ] but is no binary: the same refusal, not exit 126.
rc=0
PASS2PINS="$work/www" run nodir --expect=pass2 ZPKG_TRUSTED_KEYS=lan-1-1:RWx SOVEREIGN_NET_ALLOW=127.0.0.1:5111 \
  LOCK="$work/pass2.lock.hcl" > "$work/nodir.out" 2>&1 || rc=$?
[ "$rc" = 1 ] && grep -q 'PASS2PINS-MISSING' "$work/nodir.out" || { echo "a directory as the gate binary was not refused (rc $rc)"; cat "$work/nodir.out"; exit 1; }

# 3: pass 1 keeps the host network; the allow-list is refused there.
run pass1 --expect=pass1
grep -q 'NETNS-OK pass2=0' "$work/pass1.log"
if run pass1b --expect=pass1 SOVEREIGN_NET_ALLOW=127.0.0.1:5111; then
  echo "SOVEREIGN_NET_ALLOW was accepted on a pass 1"; exit 1
fi
# 4: a seed pass. The ledger is the host's file, mounted read-only; the factory
# stub is handed its digest, finds it unchanged, and cannot write to it.
printf '{"project":"llvm.org","version":"23.1.2","digest":"sha256:%064d"}\n' 0 > "$work/ledger.json"
before="$(sha256sum "$work/ledger.json")"
run seeded --expect=pass1 SOVEREIGN_SEED_FROM=oci://127.0.0.1:5111/seed SOVEREIGN_SEED_LEDGER="$work/ledger.json"
grep -q 'SEED-OK' "$work/seeded.log"
[ "$before" = "$(sha256sum "$work/ledger.json")" ] || { echo "the host ledger changed during the pass"; exit 1; }
# A pass 1 seed with the ledger missing is refused before anything runs.
if run noledger --expect=pass1 SOVEREIGN_SEED_FROM=oci://127.0.0.1:5111/seed SOVEREIGN_SEED_LEDGER="$work/absent.json"; then
  echo "a seed pass with no ledger was accepted"; exit 1
fi
# 5: a pass 1 whose rootfs cannot resolve is refused by the DNS gate before the
# factory runs (pass-1 hardening: one failed lookup per project otherwise).
dnsbroken=1
if run nodns --expect=pass1; then
  echo "a rootfs that cannot resolve was accepted"; exit 1
fi
dnsbroken=0
grep -q 'ROOTFS-DNS-UNREACHABLE' "$work/nodns.log"
if grep -q NETNS "$work/nodns.log"; then
  echo "the factory ran in a rootfs whose DNS is broken"; exit 1
fi
# A second pass has no DNS by design, so the gate does not apply to it.
if grep -q 'dns-gate' "$work/pass2.log"; then
  echo "the DNS gate ran in a second pass"; exit 1
fi
echo "netns: all assertions held"
