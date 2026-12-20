# The sovereign builder

A `FROM scratch` build environment that compiles pantry recipes with **only pkgx
packages** — no debian, no apt, no system libc.

Two ways to get one. They stage the same thing; pick by what will consume it.

| | `zpkb builder` | `Containerfile` |
|---|---|---|
| produces | a **directory** | an OCI image |
| runs on | any host, no docker, no root | a container builder of the **target's** arch |
| consumed by | a micro-VM (`weft microvm run`), or `chroot` | `docker run`, CI |

```
zpkb builder --out ./rootfs --platform linux/aarch64 \
           --toolchain builder/toolchain.txt \
           --zpkb ./zpkb-linux-arm64 --zpkx ./zpkx-linux-arm64 --microvm
```

The directory is the primitive: what actually consumes a builder rootfs is a
micro-VM, and weft boots a **directory** it shares over virtio-fs — even an OCI
image is unpacked back into one before boot. `--microvm` writes
`.weft-microvm/config.json`, weft's "already materialised" sentinel, so the
staged directory boots with no registry and no image involved:

```
mv rootfs ~/.local/share/weft-microvm/images/zpkb-builder/rootfs
weft microvm run zpkb-builder -- /bin/sh -c 'uname -rm'
```

The `Containerfile` remains the way to get an *image* — its header shows how to
build and run it, and the rest of this file measures what that image proved.

Measured on a six-recipe panel (nine with their closure), built inside this image
in sovereign mode. `lz4.org` (linux/aarch64) is the reference case: the build
completes inside the image and the artifact it produces carries

```
PT_INTERP  /zpkg/gnu.org/glibc/v2.44.0/lib/glibc-2.44/ld-linux-aarch64.so.1
NEEDED     libc.so.6            RPATH  $ORIGIN/../lib
references to /usr/lib, /lib/aarch64-linux-gnu, debian:  0
```

Pair it with `zpkb factory --libc zpkx`, which points the compiler at our own
glibc artifact: the environment and the output are then both free of the
distribution.

## What a scratch image forced us to fix

Each of these was found by running the thing, not by reading code:

| symptom | fix |
|---|---|
| `context deadline exceeded` on a 969 MiB artifact | a 5-minute *whole-request* timeout could never fetch one — bounded a stall instead (go-zpkg/artifact#12) |
| `PROTOCOL_ERROR` mid-blob from ghcr | HTTP/2 forced by mistake; artifact pulls are one long body (artifact#13) |
| `expected 1762228910, got 1247805440: unexpected EOF` | a cut transfer lost 1.19 GiB — resume with `Range`, verify size+digest (artifact#14) |
| `x509: certificate signed by unknown authority` | no system trust store on scratch — zpkb installs artifact's embedded bundle, including on go-git's own client (artifact#15, zpkb#26) |
| `eval "$(pkgx +deps)"` produced nothing | our pkgx had no env-printing mode; it also now exports `lib64/pkgconfig`, which upstream omits (pkgx#1) |
| `mkdir: libc.so.6: cannot open shared object file` | the sanitised build env dropped an explicitly-set `LD_LIBRARY_PATH` (zpkb#27) |
| `make: /bin/sh: No such file or directory` | `pkgm install -s` now poses the loader **and** `/bin/sh` (pkgm#9) |
| `linux/limits.h` not found | glibc's headers need the kernel headers; mirrored `kernel.org/linux-headers` into our registry |
| `"mkdir": executable file not found in $PATH` | zpkb builds under a sanitised `PATH=/usr/bin:/bin:…`, so the stubs must go to `/usr`, not `/usr/local` — hence `install -s --prefix /usr` |
| `make: cmp: No such file or directory` | recipes' own test steps call `cmp`: added `gnu.org/diffutils` |
| `ls-remote …/openssl: context deadline exceeded` | github's ref advertisement for a big repository stalls under HTTP/2, like the big ghcr blobs did — zpkb now uses HTTP/1.1 (zpkb#28) |

Bringing up **linux/s390x** added these, 2026-10-04. The first one is the same
SYMPTOM as `mkdir: libc.so.6` above and a different CAUSE, which is the reason
this table is a list and not a lookup:

| symptom | fix |
|---|---|
| `mkdir: libc.so.6: cannot open shared object file`, again | the glibc artifact puts libc.so.6 in `lib/glibc-2.44/` and `lib/` holds nothing else, so `eval "$(pkgx +…)"` exported a directory with no shared object in it. `pkgx -- cmd` was right all along because it hands `artifact.LibPath` to OUR loader (pkgx#60). The fix is **conditional**: exporting our glibc on a distribution pairs it with the HOST's `ld.so` and breaks a private contract — `undefined symbol: __pointer_chk_guard` (pkgx#62) |
| `artifact: … is unsigned (no signature referrer)` while staging | the loopback seed registry answers **404** on `/v2/<repo>/referrers/<digest>`: it does not serve the Referrers API, so zpkb signs and has nowhere to put it. `ZPKG_VERIFY=0` for that registry — and it must travel through `sudo --preserve-env` with `ZPKG_DIST`, or staging sees it and the chroot does not |
| `no s390x loader (ld64.so.1) in the staged glibc` | `artifact.LoaderNameFor` had no entry. s390x's loader is **not** named after its architecture — the neighbours read `ld-linux-<arch>.so.N` and extending that pattern gives a file that does not exist (artifact#105) |
| `builder: 42 packages` and nothing installed | a self-hosted runner reuses `$RUNNER_TEMP`, and `InstallFor` reads an existing `<project>/v<ver>` as "already present". A tree left by a run that died is inherited in silence. Remove it before staging — with `sudo`, since the chroot wrote it as root. `zpkb builder` now says when it is reusing (zpkb#277) |
| `mkdir`, then `sed`, want `libselinux.so.1` | their configure AUTO-DETECTS the builder's SELinux (`with_selinux=maybe` in gnulib's `m4/selinux-selinux-h.m4`). `--without-selinux` in the override. Do not find these one failed build at a time: `zpkb builder` reports every NEEDED soname the tree lacks, with who asks (zpkb#276) |
| `fork/exec …/build/configure: no such file or directory`, with the tree FULL | `zpkb build` removed `paths.Install` before building, and for `gnu.org/bash` that is what `/bin/sh` points at — a symlink and not a copy, because `$ORIGIN` in bash's RUNPATH must resolve from the real location. **Rebuilding bash deleted the shell**, and the next `#!/bin/sh` exec died naming the SCRIPT, which exists, not the interpreter, which did not. Measured: bash is built 74th of 78 and all five packages after it fail, the 73 before do not; `gzip` alone builds, `bash` alone fails. Rebuilding `gnu.org/glibc` is the same wound one level deeper — it removes the loader every ELF names — which is why gen1 could not rebuild its toolchain at all (zpkb#292) |
| `no libcxx.llvm.org for linux/s390x` | zpkb appends `+libcxx.llvm.org` to the dependency eval of **every** `--libc zpkx` build, and zpkx refuses the whole eval when one spec cannot resolve — so an absent libcxx takes down C builds too. It belongs in `seed/order.txt` |
| `FACTORY-AMBIENT-MISSING` (exit 2, before anything builds) | zpkb ≥ v0.137.0 refuses a seed-pass recipe list that lacks `glibc`, `linux-headers`, `binutils` or `libcxx.llvm.org`. inputcheck exports `REQUIRE_AMBIENT=1` for both seed passes (`bootstrap=seed`, and the second pass that carries a `pass1-ledger` entry, which gets no `--seed-ledger`) and the build step passes `--require-ambient`; the seed recipe list must therefore hold `libcxx.llvm.org` after `llvm.org`. A **pass-2 dispatch that names only a few recipes** is refused with this code too, unless it includes the four ambient projects (`gnu.org/glibc`, `kernel.org/linux-headers`, `gnu.org/binutils`, `libcxx.llvm.org`): name them next to the recipes you mean to test |

The pass-1 list is no longer typed by hand. `go run ./seedlist/cmd/seedlist
--overlay <go-zpkg/recipes checkout at the overlay_ref>` prints it, in
`seed/order.txt` order: the members of the set `go-zpkg/base-toolchain`, the
four ambient projects and `go.dev`, each with the version constraint the
toolchain puts on it (`gnu.org/gawk@~5.3`). inputcheck refuses a
`bootstrap=seed` dispatch whose `recipes` is blank, omits one of them or drops a
constraint, with one of these codes (a test holds this table equal to the codes
inputcheck can emit):

<!-- inputcheck-codes -->
| code | meaning |
|---|---|
| `SEED-RECIPES-BLANK` | `bootstrap=seed` with `recipes` blank: the build step would chunk `recipes.txt`, the nightly's list, which names `gnu.org/gawk` without its constraint; name the pass-1 list in `recipes` |
| `SEED-RECIPES-INCOMPLETE` | `bootstrap=seed` with a `recipes` list that omits a member of the pass-1 list; the message names every omitted project |
| `SEED-RECIPES-UNCONSTRAINED` | `bootstrap=seed` with a `recipes` list that names a project without the constraint zpkb's base toolchain or `builder/toolchain.txt` puts on it. A pass builds one version of each project, so a bare `gnu.org/gawk` builds 5.4.x and the next pass fails with `no version of gnu.org/gawk satisfies "~5.3"`. Accepted: the constraint itself (`gnu.org/gawk@~5.3`) or an exact version that satisfies it (`gnu.org/gawk@=5.3.2`). Refused: any other form, `@5.3.2` and `@^5.3` included (both allow 5.4). The message gives the spelling to write and the list that asks for it |
| `SEED-RECIPES-UNREAD` | the set `go-zpkg/base-toolchain` could not be read at `overlay_ref`, or the version constraints of the toolchain could not be read, so the list cannot be judged; a refusal, never a pass |
| `SEED-LOCK-OVERRIDES-RECIPES` | `bootstrap=seed` with a `lock`: the build step lets the lock replace `recipes`, so the list judged would not be the list built; blank `lock` and name the projects in `recipes` |
| `PASS2-AMBIENT-MISSING` | a pass-2 dispatch (a `pass1-ledger` entry in `extra_trusted_keys`) whose `recipes` omit one of the four ambient projects: refused before a runner is taken instead of by zpkb's `FACTORY-AMBIENT-MISSING` after setup; it judges what zpkb judges and no more: blank `recipes`, a `lock`, `test_only` and `mirror_from` are not judged |
| `PASS2-UNPINNED` | a second pass (`ZPKG_TRUSTED_KEYS` set, not `test_only`) whose lock does not pin every project it builds exactly. Not emitted by inputcheck, which reads no file: `pass2pins` (Go), run by `builder/sovereign-build.sh` BEFORE the lock is copied in and before the chroot or the unshare, exits 3 naming every project of `RECIPES` (or every pin of the lock, when `recipes` is blank) that is absent from the lock or not pinned exactly, and a pass 2 with no lock, or a lock the parser refuses. It reads the lock with `artifact.ReadLock` and judges each pin with `LockPin.Exact` (artifact v0.107.0), so the lock reader and the gate cannot disagree: a project is matched by its whole name, the attribute order, line breaks and a duplicate key are the parser's business (a duplicate key is not refused: the last one wins, as in zpkb, and the gate judges that winning pin), the gate runs as a binary built beforehand (`PASS2PINS`), never `go run`, and the exact grammar is the one documented on `artifact.ValidateExactVersion` (first byte a digit, then `[0-9A-Za-z._+-]`, no `x` segment; so `v1.2.3`, `1~rc1`, `~1`, `latest` and `1.x` are refused) |
| `PASS2PINS-MISSING` | a second pass whose pins gate cannot run: `PASS2PINS` is unset or does not name an executable. Not emitted by inputcheck: `builder/sovereign-build.sh` exits 1 with `::error::PASS2PINS-MISSING: PASS2PINS=<value> is not an executable`, before the lock is copied in and before the chroot. Fix: build the gate first under the runner's own HOME, `go build -o <path> ./pass2pins`, and export that path as `PASS2PINS`, as `.github/workflows/build.yml` does (`bin/pass2pins`) before the sovereign step. There is no `go run` fallback, because the build step runs with `HOME=/root`, where Go cannot create its cache |
| `LAN-NAMESPACE-DENIED` | a LAN `oci_to` (or `seed_dist`, which is read and published) whose repository's first path segment does not match `seed-*`: the garm-ci zot lets anonymous users create only under `seed-*/**` (go-zpkg/packages#554), so every push would fail with `basic credential not found` after the build. The Incus zot (10.46.81.1) is not known to have that ACL (#554: never reviewed, no `accessControl`, open), but the gate applies the garm-ci ACL to both hosts as a deliberate common rule, the policy the Incus zot is to be brought to. Any other spelling of a LAN registry (no `http://`, `https://`, `user@`, a leading zero in the port, an IPv4 host that is not in dotted decimal but reads as a LAN host to glibc `inet_aton(3)` (a leading-zero or `0x` octet, a short form such as `a.b.c`), a trailing dot after the host, an IPv6 `[::ffff:a.b.c.d]` or `[::a.b.c.d]` form, a doubled `oci://http://http://` scheme, an empty suffix after `seed-`) is refused under the same code, since it would skip the LAN rules. A DNS alias that resolves to a LAN address is not judged (that needs resolution); the zot enforces its ACL server-side. No refusal message echoes the `user:token@` of a destination: it is printed as `REDACTED@`. Use a fresh `seed-<name>` per run (the ACL never grants `update`). Loopback registries and the read-only `dist_from` are not judged. The glob lives in `lanWriteGlob` (`inputcheck/main.go`), next to the `lanRegistries` table, and `tools/zotaclcheck` probes the same ACL |
<!-- /inputcheck-codes -->

A second pass runs registry-only: `builder/sovereign-build.sh` exports
`OFFLINE=1` once `pass2pins` has passed, so `zpkb factory` (v0.140.0 or later; v0.142.6 for the offline sources below,
go-zpkg/zpkb#601) never lists an upstream's versions and takes each exact pin's
upstream tag from the lock (`zpkb lock` records it as `tag = "..."`). zpkb's own
refusals, from `docs/refusal-codes.md`: `PASS2-PIN-WITHOUT-TAG` (an exact pin
with no recorded tag), `OFFLINE-UNPINNED` (a project of the run, requested or
from the closure, with no exact pin) and `LOCK-TAG-MISMATCH`. The committed
`locks/seed-pass2.lock.hcl` is such a lock.

Pass 2 also gets its source tarballs without a network (the Nix fixed-output
model: fetch on the host by expected hash, build without network). Before the
network namespace, on the host, `builder/sovereign-build.sh` runs
`zpkb sources --lock <lock> --out <dir> [--from $SOURCE_MIRROR]`, which fills
`<dir>/sha256/<hex>` from the lock's `.sources` sidecar
(`locks/seed-pass2.lock.hcl.sources`, written by `zpkb lock -sources`); `<dir>`
is `$SOVEREIGN_SOURCE_DIR`, default `$RUNNER_TEMP/pass2-sources`.

**Source store (seed passes).** A seed pass (`seed_dist` or a seed rootfs) keeps
its sources on the LAN zot of its architecture, keyed by sha256, in the
persistent repository `seed-sources/sources` (tags `sha256-<hex>`). Namespace
`seed-sources` because `seed-*` is the one glob the zot lets anonymous users
create but never update (`lanWriteGlob`, `LAN-NAMESPACE-DENIED` above), and a
content-addressed store never updates. The `point at the LAN source store`
step of `build.yml` sets `SOURCE_STORE` when the zot answers, and the build
passes it as `SOURCE_MIRROR`. On a seed pass the store replaces the
`source_mirror` default (ghcr); a `source_mirror` dispatched with any other
value wins, and so does a blank one on a dispatch (keep nothing). The scripted
dispatches (`seed/dispatch-seed.sh`, `seed/dispatch-gen1.sh`) do NOT pass
`source_mirror`, so they leave the store on; to skip it, dispatch by hand with
`source_mirror` blank. zpkb reads a
pinned source from the store before the network, re-hashes it against the pin
(a mismatch is a refusal, not a re-download), and fills the store after a
download. An unreachable zot is a warning, never a failure; the probe takes a
401 from `/v2/` as "answers" and prints any other status. ghcr is not the store
(`go-zpkg/sources` answers 403 to the runner). Both passes read the store:
pass 2 through `zpkb sources --from`, pass 1 through `--source-mirror`
(`fetch.Store`, go-zpkg/zpkb#127, since zpkb v0.156.0). When ftp.gnu.org does
not answer, `zpkb sources` reads the archive from a GNU mirror and holds it to
the sidecar's sha256 (since zpkb v0.157.1; older ones refused the mirror).

*A poisoned tag.* The namespace is anonymous create-only, so a LAN host can
create the tag `sha256-<hex>` first with other bytes. Nothing is ever
substituted (the digest is checked), but every pass that needs that source then
refuses it, naming the tag. To get going: dispatch with `source_mirror` blank
or set to another registry, or have the operator delete that tag from
`seed-sources/sources` on the zot. The ACL is not changed.

**Regenerating on a runner.** The `lock-sources` workflow (`workflow_dispatch`,
input `lock`) does the steps below on a GitHub-hosted runner, which reads
ftp.gnu.org directly: it checks out the pantry and overlay at the lock header's
commits (`lockcheckout`), runs `zpkb lock -sources` with the header's roots
(`lockregen`), and uploads the `.hcl` and `.hcl.sources` as the `lock-sources`
artifact. It pushes nothing; commit the two files from the artifact.

**The sidecar is committed with the lock.** `go test` (`TestEveryLockHasItsSources`)
fails a PR whose `locks/*.lock.hcl` has no `.sources` beside it, whose
`.sources` was computed for other lock bytes (`SOURCE-LOCK-STALE`), or that
skips a pinned project. Commit both files from the same `zpkb lock -sources`
run: the sidecar names the sha256 of the lock it was written for.

**Regenerating the lock.** Run
`zpkb lock -sources -o locks/seed-pass2.lock.hcl -recipe-dir <pantry> -overlay <recipes checkout> -overrides overrides <roots…>`
with the pantry commit and overlay commit the lock header names. `<roots…>`
is the lock header's `roots` list verbatim, including the `@=` exact pins
(`curl.se@=8.24.0`, `go.dev@=1.27.5`): dropping a pin moves that root to the
newest version. A root's constraint is written `project@constraint`
(`gnu.org/gawk@~5.3`): the pkgspec spelling `gnu.org/gawk~5.3` is read as a
project NAME, skipped with "no recipe file", and the lock pins the newest
gawk. `zpkb lock` walks RUNTIME dependencies only, but pass 2 is offline and
needs every BUILD dependency of a pinned project too, so those are roots as
well (`cmake.org`, `rsync.samba.org`, `python.org`, `ninja-build.org`, …).
CI refuses a lock that gets either wrong: `seedpins --lock` (`ci.yml`, "the
seed lock satisfies the toolchain and pins every build dependency") checks
each pin against zpkb's base toolchain and `builder/toolchain.txt`, and each
pinned project's build dependencies against the pins; its message names the
root to add. Presence is not enough: a pin can exist and still be the wrong
version (go-zpkg/packages#601: zlib.net 1.4 beside python.org's `=1.3.1`;
cmake 4.5.1 beside libcxx.llvm.org's `>=3<3.29`), so `seedpins` also judges
every pinned dependency's VERSION against the constraint, at the pinned
version of the dependent. Those are the cheap checks. The AUTHORITY is
`zpkb plan --lock <lock> --recipe-dir <pantry> --overlay <overlay> --overrides overrides`,
which runs the pass's own planner (`build.Runner.Plan`, the code behind
`PLAN FAIL ... resolve deps`) offline, with the lock standing in for the seed
registries, over every pin and every member of zpkb's base toolchain. It
prints EVERY failure and exits 1 (2 on a usage error); it builds nothing and
touches no network. It runs in `ci.yml` ("the seed lock plans cleanly") and as
a step of the `preflight` job of `build.yml` when a `lock` is dispatched, so
a lock a pass would refuse stops before any build job. It judges logical
overrides, not patch overrides. A lock holds ONE version per project, so a
dependent whose constraint excludes the pinned version is reported by edge,
not solved (two versions need go-zpkg/bk#140). `-overrides
overrides` is REQUIRED: every build step of this repository passes
`--overrides overrides`, an override changes a recipe's dependencies and so its
spec hash, and a lock written without it pins a different spec for the
affected projects (measured on go-zpkg/packages#587: `libcxx.llvm.org`
6944e2ca became 9c6e2355). Such a lock is a different build, not a formatting
difference, and nothing in the lock records that the flag was missing. Inside the
namespace the directory is bind-mounted read-only at `/sources` and the factory
runs with `--offline --source-dir /sources`. Refusals of the script, both
`::error::` and exit 1: `PASS2-SOURCES-MISSING` (no `.sources` sidecar beside
the lock, or no `zpkb` on PATH) and `PASS2-SOURCES-REFUSED` (`zpkb sources`
exited non-zero, e.g. SOURCE-DIGEST-MISMATCH). The factory itself refuses a
source absent from the directory with OFFLINE-SOURCE-MISSING.

A refusal made on the runner, inside the rootfs, after inputcheck has passed
(`builder/dns-gate.sh`, run by `builder/sovereign-build.sh` before `zpkb factory`;
a second pass has no DNS by design and skips it):

| code | meaning |
| --- | --- |
| `ROOTFS-RESOLV-EMPTY` | `builder/rootfs-resolv.sh` found no upstream nameserver: `/run/systemd/resolve/resolv.conf` is absent and `/etc/resolv.conf` has only loopback stubs (or is absent). It exits 3 naming the files it read and writes nothing, instead of an empty `resolv.conf` that ends as a silent SKIP. Give the host a real upstream resolver. |
| `ROOTFS-DNS-UNREACHABLE` | `ftp.gnu.org` or `github.com` does not resolve from inside the rootfs (or `getent` is missing, so it could not be judged). The rootfs `resolv.conf` is built by `builder/rootfs-resolv.sh` from `/run/systemd/resolve/resolv.conf` or the host's `/etc/resolv.conf` with loopback nameservers removed: the host's `127.0.0.53` stub may not answer from in there. Pass-1 hardening only: the gate is skipped on pass 2, whose network namespace has no resolver by design (seed pass 2z7's 44 failed lookups came from there; see go-zpkg/packages#574). |

Pass-2 canary (one consumer recipe, to prove the gate before a full pass):
dispatch with `recipes` = the consumer, `gnu.org/glibc`,
`kernel.org/linux-headers`, `gnu.org/binutils` and `libcxx.llvm.org`, the
pass-1 `extra_trusted_keys` with its `pass1-ledger` entry, `force: 0` (else
a manual dispatch rebuilds the four ambient projects too), and a LAN or
loopback `oci_to`/`dist_from`. It must pass `FACTORY-AMBIENT-MISSING`.

Before dispatching anything on a new architecture, `zpkb builder --dry-run
--platform <target> --toolchain builder/toolchain.txt` names every root that
cannot resolve — all of them, not the first — and tells a CONFLICT between
roots apart from a missing artifact. It is necessary and not sufficient: an artifact
that resolves may still fail to unpack.

Several toolchain packages (gawk, m4, bison, texinfo, autoconf, libtool) had no
**linux** artifact in our registry at all — only darwin ones. `zpkb factory
--mirror-from https://dist.pkgx.dev` filled them.

## A local pull-through cache

Rebuilding the image re-pulls llvm (~1.7 GiB) whenever the toolchain list
changes. Run a [zot](https://zotregistry.dev) in front of ghcr and point the
build at it:

```jsonc
// ~/.cache/pkgx-registry/config.json
{
  "distSpecVersion": "1.1.0",
  "storage": { "rootDirectory": "…/data", "dedupe": true },
  "http": { "address": "0.0.0.0", "port": "5111" },
  "extensions": { "sync": { "enable": true, "registries": [
    { "urls": ["https://ghcr.io"], "onDemand": true, "tlsVerify": true,
      "content": [ { "prefix": "/go-zpkg/packages/**" } ] }
  ] } }
}
```

```
pkgx zot serve ~/.cache/pkgx-registry/config.json &
docker build -f builder/Containerfile \
  --build-arg DIST=oci://http://host.docker.internal:5111/go-zpkg/packages \
  -t zpkb-builder builder
```

Measured: the same install takes **45.7 s** the first time and **2.2 s** after,
and **signature verification stays on** — the cache proxies the cosign referrer
alongside the artifact (checked: the referrer tag in the cache carries
`application/vnd.dev.cosign.artifact.sig.v1+json`).

llvm.org also gets its own `RUN` layer, so editing the rest of the toolchain
re-uses it rather than pulling it again.
