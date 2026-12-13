# packages

[![build](https://github.com/go-zpkg/packages/actions/workflows/build.yml/badge.svg)](https://github.com/go-zpkg/packages/actions/workflows/build.yml)

A pure-Go package factory. Builds pantry recipes with
[`zpkb`](https://github.com/go-zpkg/zpkb) and publishes **signed, attested
packages** to `ghcr.io/go-pkgx/packages`.

Recipes come from our own overlay and from this repository's platform trees
while the sovereign pantry is written (#420, #431). Compatibility with pkgx
has been dropped, so nothing here is described in its terms any more.

## Supply chain

Every package is pushed as an OCI artifact carrying, as **OCI referrers**:

- a **CycloneDX SBOM** ([`go-attest/sbom`](https://github.com/go-attest/sbom)),
- an in-toto **SLSA provenance** statement,
- an **OpenVEX document**, where this repository holds advisory records for the
  project, and
- a **cosign-style + minisign signature** ([`go-attest/sign`](https://github.com/go-attest/sign)).

Signatures verify against a **trust set** — a set of keys and a threshold of
them — whose default member is this factory's key
`RWQ+rmH+fXy2iYr+gReQAOQtYWtH0A7UlxcAa2hpr+txNBwGqtpFsR6L`. Verification is
fail-closed by default on **every** pull, the store cache included; a package
with no signature, or too few that verify, is refused rather than installed.

Each signature referrer also carries the signer's **key id**, so a verifier
holding several trusted keys knows which to try first rather than brute-forcing
them. It carries no signer *name*: a name on the artefact is written by whoever
pushed it, and the name a reader sees comes from their own trust set.

Two people who build the same inputs get the **same** artifact — deliberately,
since an identity that varied with the builder could never be compared — so
what tells them apart is who signed it. A second builder reproduces the artifact
and attaches their own signature with `zpkb sign`, which pushes no artifact and
refuses when the rebuild produced different bytes. Setting
`ZPKG_TRUST_THRESHOLD=2` then means *install nothing a second builder did not
independently reproduce*.

That covers what leaves. What went *in* was recorded by nothing until
[`zpkb`#112](https://github.com/go-zpkg/zpkb/issues/112): of 1858 recipes with a
distributable URL, exactly one declared a checksum and `zpkb` verified none, so a
source tarball that changed upstream produced a different artifact, correctly
signed, attesting a URL rather than the bytes that came back from it. The
provenance now carries the source's SHA-256 (or a git checkout's commit) as a
SLSA `resolvedDependency`, and where a recipe declares a `sha:` URL — the form
the pantry format already had and nothing read — a mismatch fails the build
instead of falling through to the next mirror.

### `advisories/` — why a package was rebuilt

A rebuild could not say why it existed. `artifact` names one (`3.5.8_1`, the same
upstream source built again) and nothing in the artefact said what it fixed.

`advisories/<project>/advisories.yaml` holds that, one file per project, as an
ordered list of **timestamped events** — the shape Wolfi uses, because a single
`status:` field cannot be superseded. **Every publishing lane passes it**, so a
artifact built on any platform carries the same answer:

| lane | how |
|---|---|
| `build.yml` (linux) | `zpkb factory --advisories advisories` |
| `build.yml` sovereign chunk | `SOVEREIGN_ADVISORIES`, bound in at `/advisories` |
| `sovereign.yml` | the same variable |
| `darwin.yml` | `zpkb factory --advisories advisories` |
| `windows.yml`, `windows-rust.yml` | `zpkb publish --advisories "$GITHUB_WORKSPACE/advisories"` |

The sovereign lane needs a **mount**, not a path: a workspace path means
nothing inside the rootfs, and `--advisories advisories` without the bind would
make `zpkb` refuse with "no advisories.yaml under advisories" — which reads as
"the tree is empty" and means "the tree is on the other side of a namespace".

`zpkb factory` validates the whole tree **once, before the first build**, because
a record that does not parse stops a *publish* — and the fortieth artifact of a
fifty-project chunk is six hours into the run. The Windows lanes' publish is
best-effort by design, so there a refusal lands in the non-fatal branch; the net
under that is this repository's own `zpkb advisories` check on every pull request.

`zpkb publish --advisories advisories`
turns it into the OpenVEX referrer above, and `zpkb advisories` validates the
tree on every pull request.

The first record is a worked example of why the file exists rather than a
re-derivation each time. `zpkb vulnfetch` reported `MAL-2026-3020`, *"Malicious
code in @bitwarden/cli (npm)"*, against the npm identity `bitwarden.com`'s
recipe states. Three measurements settle it:

| | |
|---|---|
| which version is malicious | **exactly `2026.4.0`**, from the advisory's own `affected.versions` |
| what we have published | `ghcr.io/go-pkgx/packages/bitwarden.com` lists one version tag: `1.22.1` |
| what a rebuild would pull | npm's `dist-tags.latest` is `2026.9.1`, and the `2026.4.0` tarball answers **404** — withdrawn |

So no published artifact contains it and no rebuild can reach it:
`false-positive-determination`, with the OpenVEX justification
`component_not_present`. The sweep will return that finding again on every run;
the record is what stops a decided question from being re-asked.

### Every platform we publish, which was two of six

⛔ The daily lane had its platform list **written into the workflow**, and the
list said `linux/x86-64` and `darwin/aarch64`. The registry carries six.
Measured 2026-10-20 with `zpkb vulnfetch` against the published catalogues, the
four nobody had ever asked about:

| platform | asked | unanswerable | not asked | Σ | findings |
|---|---|---|---|---|---|
| `linux/aarch64` | 132 | 1104 | 437 | 1673 | **0** |
| `darwin/x86-64` | 137 | 1074 | 462 | 1673 | **0** |
| `windows/x86-64` | 94 | 461 | 1118 | 1673 | **0** |
| `linux/s390x` | 1 | 28 | 1644 | 1673 | **0** |

All four clean, so this was a gap in **coverage and not an exposure** — which
is the only reason it could be closed by adding steps rather than by
rebuilding anything. The three buckets add to **1673** on every one of them,
the same arithmetic the two original platforms carry: none of them is a silent
drop. `linux/aarch64` is the largest platform here by artifact count, and
`linux/s390x` has 39 artifacts — a scan that skips the small ones is a scan
whose coverage depends on how interesting they looked.

⛔ **And the list is no longer written down**, which was the actual defect:
adding the four by hand closed that day's gap and left the mechanism that
caused it in place. The index has always known — `zpks catalog update
--platform linux/nonsense` is refused with *"platform not in index"* — and
since go-zpkg/pkgx#119 shipped, `zpks catalog platforms` asks it:

```console
$ pkgs catalog platforms
darwin/aarch64
darwin/x86-64
linux/aarch64
linux/s390x
linux/x86-64
windows/x86-64
```

`./vulnsweep` fetches and scans every platform that names, so a **seventh is
covered the day it is published**, by nobody's decision. It is one step where
there were six, so the per-platform naming six steps gave for free has to be
earned: it prints a line per platform, **keeps going after a red one** (a
sweep that stops at the first reports one problem and hides the rest), and
names in its exit which platforms need attention. ⛔ And it refuses to sweep
nothing — an empty list, a list that is only noise, and a list it could not
obtain are each exit 2, never the clean zero this lane would otherwise print
on the day the registry stops answering.

## Trees upstream does not have

Most of what is here is a pantry recipe built differently. These are
projects the pantry does not carry at all, written for this factory — the HPC
and GPU floor an MPI actually needs, which upstream stops just above:

| project | | |
|---|---|---|
| `openucx.org` | 1.22.0 | the transport OpenMPI, MPICH and OpenSHMEM all reach shared memory and RDMA through. Built `--with-verbs`, so `libuct_ib.so`, `libuct_ib_mlx5.so` and `libuct_ib_efa.so` are there rather than TCP alone |
| `github.com/linux-rdma/rdma-core` | 65.0 | `libibverbs` — what makes the previous line more than a configure flag |
| `github.com/ROCm/ROCR-Runtime` | 7.2.4 | the HSA runtime an AMD GPU is driven through, **built from NCSA source**. A machine that can reach a git tag rebuilds it with no vendor in the loop |
| `nvidia.com/cuda-cudart` | 13.3.1 | the CUDA runtime, from NVIDIA's own redistributable set, verified against the sha256 in their manifest. `linux-x86_64` and `linux-sbsa` — server ARM, not Tegra |
| `kernel.org/linux` | 6.19.14 | the microVM kernel, now with `INFINIBAND_USER_ACCESS`, `RDMA_RXE`, `RDMA_SIW`, `MLX5_*`, `VFIO_*`, `TRANSPARENT_HUGEPAGE` and `PCI_P2PDMA` — the devices `libibverbs` opens, and GPUDirect |
| `github.com/containers/crun` | 1.29.1 | the runtime that closes the microVM boot loop |

The difference between the two GPU rows is worth stating: ROCm is source we
compile, CUDA is an archive we fetch under a licence that names which files may
travel. Sovereignty is not the same thing on the two sides, and the recipes say
so where it matters.

Nothing here needs a GPU or a fabric to *build*. What a build machine can
honestly check is that a runtime links, loads and answers — `hsa_init()`
returning "out of resources" with no `/dev/kfd` is a pass — and that a transport
module was compiled at all, since a silently declined `--with-verbs` looks
exactly like a missing `libuct_ib.so`.

These are packages, not a scheduler integration — but the piece that usually
follows is already in `pkgx`: **`pkge`**, a module front-end shaped like Lmod's,
over pkgx's own resolution, with no Lua interpreter and no modulefile tree.

    eval "$(pkgx env init)"
    pkge load openucx.org
    pkge save mpi-stack          # and `pkge restore mpi-stack` later

On a cluster that already runs Lmod nothing has to change — `zpkx --modulefile
+openucx.org` publishes a modulefile the site's own Lmod loads, so conflicts,
hierarchies and `spider` keep working. Where there is no Lmod,
`zpkx env init --module` defines `module` and `ml`; where there is one it
**refuses** to, because two implementations answering one command is how a
support ticket becomes unanswerable. See
[Environments and HPC](https://go-zpkg.github.io/docs/environments/).

### Both halves, or neither

A project upstream does not carry lives in two places that must agree:
`overrides/<name>-new.patch`, applied to a fresh pantry clone, is what **`zpkb`
builds** from; [`recipes`](https://github.com/go-zpkg/recipes) is
what a consumer **resolves** over HTTP — `artifact`'s `fetchRecipe` tries the
overlay, then upstream, and nothing else.

Four of these projects were published, signed and unreachable to every consumer
because only the build half existed. Nothing said so: the artifacts were in the
registry and only a *recipe* fetch would have failed. `go run ./overlaycheck`
now fails a pull request when the two disagree, and found a fifth on its first
run.

## How it runs

`.github/workflows/build.yml` runs a `linux/x86-64` + `linux/aarch64` matrix on our
own GARM pools (amd64 on OpenStack VMs, an ephemeral VM per job, tagged
`[self-hosted, openstack, amd64]`; the emulated arm64 pool stays on Incus,
`[self-hosted, incus, arm64]`; the `runner: github` dispatch input falls back to
`ubuntu-latest` when the pool is down, and otherwise jobs simply queue), and
`.github/workflows/darwin.yml` a `darwin/aarch64` + `darwin/x86-64` matrix on
GitHub's native macOS runners — `macos-14` for aarch64 and `macos-15-intel` for
x86-64, `max-parallel: 6` because macOS runner concurrency is scarce, with
`recipes.txt` chunked 50 projects at a time across both — both dispatched on demand (`workflow_dispatch`; the daily crons are
commented out since 2026-08-12 to leave the runners free for targeted jobs, and only
`index-audit.yml` still runs on a schedule) and both publishing signed packages to the same `ghcr.io/go-pkgx/packages` OCI registry via the
identical, platform-agnostic `zpkb factory` (which also writes a pkgx dist tree, uploaded
as a `dist-*` artifact for the Pages mirror). Auth to ghcr uses the workflow's **native
`GITHUB_TOKEN`** (`permissions.packages: write`) — no long-lived PAT to rotate. Each
run installs pkgx (zpkb sources its own toolchain via `zpkx +deps`) and zpkb, clones the
pantry, then runs `zpkb factory` — one pure-Go command (no bash, no curl/jq, no `git apply`), which:

- expands the requested projects to their **topologically-ordered runtime-dependency
  closure** (deps built before dependents), and
- **skips any `(project, version, platform)` already in ghcr**, so shared deps build
  once and the catalog is populated progressively.

Per-recipe failures are logged (`failures.txt`) but never fail the run.

Measured 2026-10-04 with `go run ./catalog`, and with the two sets named
because the previous figure conflated them:

| | |
|---|---|
| `recipes.txt` roots | 1902 |
| …of those, published | **1508** — the front is the other 394 |
| projects in the registry | 1585 |
| …published but NOT a root | 77 — dependencies the closure pulled in, which is by design |

A registry count is dated to the HOUR, not the day: the same probe reported 25
of 25 s390x toolchain roots unresolvable at 11:45 and 21 of 25 at 17:03 the
same afternoon, because another session was publishing while it ran.

## IBM Z, and why its runner is ours to build

`build.yml` carries a third linux lane, `linux/s390x`, tagged
`[self-hosted, linux, s390x]` and pointed at a LinuxONE VM. It is **opt-in**:
absent from the blank matrix, built only when a dispatch names
`arch: s390x`. Adding an architecture with no artifacts to every nightly buys a
matrix of failures nobody reads.

### The second generation runs (2026-10-04)

`sovereign=0` buys exactly one thing — a first generation on an architecture
that has no artifacts — and that licence ends the moment the seed exists.
`seed/dispatch-gen1.sh` spends it: `zpkb builder` stages a rootfs **from the
seed registry**, and everything is rebuilt inside it under `chroot`.

The first package through end to end was `pass lz4.org 1.10.0 linux/s390x`,
and it took ten dispatches to get there. `seed/README.md` has the sequence;
the short version is that the first four obstacles were broken tooling and the
rest were generation 0 showing what the Ubuntu builder had lent it —
`libselinux` in `coreutils`, then in `sed`, then a `libcxx` that was never
built. **Once the lane runs, every failure is a report about generation 0.
That is the point of the lane, not a defect in it.**

Two tools came out of it and both are in `zpkb`: `builder --dry-run`, which says
whether an architecture has the artifacts without taking a runner, and the
staged-tree soname census, which names every library the tree lacks **and who
asks for it** — five at once, where before each cost a failed build.

The runner is ours to build because `actions/runner` does not build for s390x
out of the box — it is .NET, and `linux-s390x` is a community-supported target
with no Microsoft binaries. [`IBM/action-runner-image-pz`][gaplib] carries the
dotnet environment and the IBM Z patches; its `run.sh` is interactive and
covers Ubuntu 22.04/24.04 and CentOS 9. The lane assumes an Ubuntu image,
because the job's `base tools` step uses `apt-get`.

    git clone https://github.com/IBM/action-runner-image-pz
    cd action-runner-image-pz && bash run.sh     # VM, Ubuntu, then register

IBM also offers **hosted** s390x runners free to open-source projects through
its Open Source Program Office. That is the better end state — native, and no
agent to rebuild whenever `actions/runner` moves — and it is an email rather
than a command.

### Bootstrapping an architecture that has no artifacts

The sovereign rootfs needs `gnu.org/glibc`, `llvm.org` and
`kernel.org/linux-headers` as s390x artifacts, and there are none. The way out is
already an input: `sovereign: "0"` falls back to the runner's distribution, so
the first pass builds the toolchain on the VM's own Ubuntu and the second
switches to the rootfs those artifacts now make possible.

### What this lane is actually for

s390x is our **first big-endian target** — x86-64, aarch64 and both darwin
arches are little-endian, so every recipe carrying a byte-order bug has been
invisible. Expect the failures to be upstream's rather than ours, and expect
them to be where the time goes; the matrix entry is the cheap part.

[gaplib]: https://github.com/IBM/action-runner-image-pz

## Working the front

What is left is not one problem. `zpkb depgaps` separates the two, ranks each by how
many recipes it blocks, and reads satisfiability through artifact's own semver so it
agrees with what pkgx will decide at install:

    zpkb depgaps --recipe-dir pantry --overrides overrides --registry registry.json \
               --platform linux/x86-64

- A **version line** the registry does not carry. `python.org ~3.12` blocked 23
  recipes; upstream had it, so a mirror closed it.
- A **project** of which nothing at all is published. This half is usually the
  bigger one and was invisible until 2026-08-25: on linux/x86-64 it held 797
  blocked dependencies against the version lines' 333, and `rust-lang.org` alone
  accounted for 292 of them.

Both are usually a mirror away rather than a build. Check the dist you are
copying from carries the line first — two mirrors and a glibc rebuild were once
spent healing an artifact that never existed — then:

    recipes="python.org@~3.12 rust-lang.org libgit2.org@~1.7"
    mirror_from=<a dist that has them>   require_origin=1   max_versions=1   no_closure=1

A mirror is a **promotion** that stages and verifies without any secret: the
build job runs `zpkb factory --mirror-from --require-origin --stage-only`, which
checks the seed artifact's signature, its signed origin claim and that the bytes
are the ones the claim names, and signs nothing. The hosted publish job then
signs what was staged, and only if the staged plan records that verification.
`require_origin=1` is mandatory with `mirror_from`, and `mirror_from` cannot be
combined with `seed_dist`, so verification is never switched off.

⛔ We are no longer compatible with pkgx and do not copy artifacts from its
dist (#431); the input defaults to blank, which builds.

One version per line is enough: a recipe wants *a* version in the line, and an
unbounded mirror has filled a runner's disk. A project may appear only **once** per
dispatch — the pin map keeps the last. Never run two dispatches of the same workflow
at once: four publishers doing a read-modify-write on one mutable index tag is what
silently lost `cmake.org 4.4.2 linux/amd64`.

Measured over 39 such waves on 2026-08-25: **4–8 minutes each**, against 45 minutes
to 4 hours for a batch of builds.

The blocked-dependency count now stands at **88 on linux/x86-64, 97 on
linux/aarch64, 112 on darwin/aarch64, 122 on darwin/x86-64** (2026-08-27). No
before-figure is quoted, and the ones that were here are gone: they came from a
crawl that read only the first page of ghcr's tag listing and so missed a third
of the registry. The ratio was not measurable; only these absolutes are.

## A seed pass: somebody else's toolchain, once, named

Our own toolchain (the roots in `builder/toolchain.txt`, plus `go.dev`) has to
exist before anything of ours can be built, and today the only complete copy is
go-pkgx's. `bootstrap=seed` uses it **as a build environment for one pass and
for nothing else**:

1. **Pass 1** (`bootstrap=seed`, a LAN `oci_to`, `max_versions=1`). The rootfs
   (`zpkb builder --seed-from`) and the toolchain the build runs under
   (`zpkx --seed-from`) come from `oci://ghcr.io/go-pkgx/packages`, a constant in
   `inputcheck` and not an input (the dispatch is at GitHub's limit of 25 inputs,
   and a configurable seed is a configurable trust anchor). Every seed package's
   signature is verified; each is recorded in a ledger; the ledger is carried
   into the stage plan, into every artifact's provenance as materials with their
   digests, and into the signed origin claim (`zpkb-seed`). Nothing from go-pkgx
   is published, mirrored or a dependency of any output.
2. **Pass 2** rebuilds the same set with `dist_from` = the pass-1 registry and
   `extra_trusted_keys` = pass 1's ephemeral key. go-pkgx is not reachable:
   `dist_from` refuses it and nothing in a pass-2 run is told it exists.
   `extra_trusted_keys` also carries one `pass1-ledger:sha256:<hex>` entry, the
   digest of pass 1's seed ledger (required; it is not a key, and it rides there
   because `workflow_dispatch` takes at most 25 inputs): the pass-2 check compares the bytes it
   installed with what pass 1's signed provenance recorded, not just the names.
3. Only **pass 2's** outputs are promoted (`mirror_from`, `require_origin=1`,
   `source_trusted_keys`). `zpkb` refuses to promote an artifact whose claim
   names a seed.

`bootstrap=seed` is refused with a hosted `oci_to`, `mirror_from`, `seed_dist`,
`sovereign=0`, `test_only` and a blank `max_versions`.

A LAN `oci_to` (or `seed_dist`) must name a repository under `seed-*`, for
example `oci://http://157.136.251.172:5111/seed-pass1-20261213`: the garm-ci zot
lets anonymous users create only under `seed-*/**` (go-zpkg/packages#554), and a
push anywhere else fails per package, after the build, with `basic credential not
found`. inputcheck refuses it at dispatch (`LAN-NAMESPACE-DENIED`). The ACL never
grants `update`, so each run needs a fresh namespace. Loopback registries have no
ACL and `dist_from` is read-only: neither is judged.

`extra_trusted_keys` is accepted only with a pass-1 ledger entry and a
sovereign pass (`sovereign` not `0`): a key without either would be trusted
while the seeded-origin check and the network namespace are skipped. It is
accepted by `build.yml` only; `sovereign.yml` refuses it, having no
seeded-origin check.

**What the signed digest covers.** The `pass1-ledger` digest is the digest of
the merged ledger of ONE factory run: every seed package that run installed, in
one file. Pass 2 compares the bytes it installed with that one digest. A pass 1
that is split (several architectures, chunks, or a retried run that installs the
seed again) produces ledgers that no single digest covers, so pass 2 fails
closed: it refuses rather than trusting a digest that vouches for part of what
was installed. Run pass 1 as one factory run, for one architecture, in one go.

The LAN lane no longer pushes unsigned artifacts. The publish step mints an
**ephemeral key** (`go run ./seedkey`), signs the artifacts and the catalogue
with it, prints its public half (and writes it to the step summary) as a
`name:RW…` entry, and the secret is gone with the job's temporary directory.
That entry is what the next pass is handed as `extra_trusted_keys`; it is never
`ZPKG_SIGNING_KEY`, and no client trusts it unless told to.

## Build isolation

- **Phase A (shipped, in use).** Linux builds run inside a pinned `debian:stable-slim`
  container — a controlled glibc floor instead of the drifting runner host, with no
  host-tool leakage and reproducible output. macOS builds run directly on GitHub's
  ephemeral macOS runners (each a clean, throwaway VM), which are the isolation there.
- **Phase B (shipped).** Building against pkgx's *own* glibc toolchain, for packages
  self-contained enough to run `FROM scratch`: `zpkb factory --libc=pkgx` retargets the
  compiler at the `gnu.org/glibc` artifact — its crt objects, its libc, its dynamic
  linker — so the output owes nothing to the debian container. `zpkb builder` stages the
  sovereign rootfs itself (static Go binaries plus toolchain artifacts from this signed
  registry, nothing else), and `builder/` here is what builds that image. Design note:
  [`zpkb/docs/from-scratch-toolchain.md`](https://github.com/go-zpkg/zpkb/blob/main/docs/from-scratch-toolchain.md).

`.github/workflows/sovereign.yml` is that claim as a job: stage the rootfs from
`builder/toolchain.txt`, enter it with `chroot`, and run `zpkb` through pkgx exactly
as `builder/Containerfile`'s `ENTRYPOINT` does — no distribution involved.

It exists because on the ordinary path what can be built is decided by the
runner's distribution, which was measured twice on our own pool:

- on **debian 12** every compile died at `env: … version GLIBC_2.38 not found`,
  because zpkb installs a *mirrored* coreutils linked against a newer glibc than
  the host's;
- on **debian 13** the first recipe through, `jonas.github.io/tig`, failed on a
  C23 diagnostic from the runner's GCC — not from the `llvm.org` artifact we ship
  and intend to compile with.

Both are the same defect in different clothes. The job's `force` input defaults to
1 on purpose: the point is to *compile*, and a build skipped because the artifact is
already published proves nothing.

## Install pkgm

To install from this registry you need `pkgm` (the pure-Go installer). One line:

```sh
# Linux / macOS
curl -fsSL https://go-zpkg.github.io/install.sh | sh -s -- pkgm v0.1.4
```

```powershell
# Windows (PowerShell)
$env:PKGM_VERSION='v0.1.4'; irm https://go-zpkg.github.io/install.ps1 | iex
```

or, for Go users, `go install github.com/go-zpkg/zpkm@latest`. The installer
grabs the static binary for your os/arch from that release and verifies it
against the release `SHA256SUMS`; then `zpkm install lz4.org` verifies each
artifact against this signed registry by default.

The version is named rather than resolved from `/releases/latest` when the line
runs: a registry whose install instructions change under the reader is a
registry whose bug reports cannot be reproduced. `sh -s -- pkgm latest` (or
`PKGM_VERSION=latest`) asks for the newest.

## Consuming

Packages are OCI artifacts, so any OCI client can pull them. On 2026-08-27:

    $ SUMMARY=1 go run ./catalog
    1579 projects, 41236 platform builds
      linux/aarch64      14883
      linux/x86-64       12966
      darwin/x86-64      6657
      darwin/aarch64     6176
      windows/x86-64     554
    recipes.txt: 1578 of 1900 published, 322 remaining

That is a moving target, and the command above is the point: it enumerates ghcr
anonymously, so re-run it rather than trusting the paste.
<https://go-zpkg.github.io/packages> browses the same data (its deploy is
dispatched, so the site can lag the registry).

Point the go-zpkg tools at the registry and verify against the trust set:

    ZPKG_DIST=oci://ghcr.io/go-zpkg/packages ZPKG_VERIFY=1 zpkm install lz4.org

`ZPKG_DIST` is an ordered list (whitespace or commas): the first source that has
a package wins, and each source is verified on its own. A factory build reads
`<oci_to> oci://ghcr.io/go-zpkg/packages`, so a dependency published earlier in
the run resolves from the staging namespace and the rest from go-zpkg. A
`go-pkgx` source is refused everywhere, by the client, by `inputcheck` and by
`sovereign.yml`: nothing is published there any more.

or pull a package directly:

    docker pull ghcr.io/go-zpkg/packages/lz4.org:1.10.0

## What CI watches between builds

Three workflows exist to catch the failures that do not announce themselves.

**`fromscratch.yml` — continuous proof that a published package runs with no
system at all.** For each witness tool in that workflow's `TOOLS` array —
eleven today (`lz4.org`, `openssl.org`,
`tukaani.org/xz`, `facebook.com/zstd`, `sqlite.org`, `rsync.samba.org`,
`perl.org`, `stedolan.github.io/jq`, `gnu.org/wget`, `curl.se`,
`git-scm.org`) — `zpkm image` emits a `FROM scratch` Containerfile whose `RUN`
step uses pkgm *itself*, inside the image, to install the tool's whole runtime
closure over HTTPS from this registry and wire the pkgx loader. The job then
executes exactly that — the ENV and argv are read out of the Containerfile pkgm
emits, so the two cannot drift — in an **empty chroot** rather than a docker
image, because the Incus runner image carries neither docker nor podman and a
chroot proves the same thing with no image-layer machinery in between. A closure
that is not fully published yet makes the install fail and is reported as a
coverage gap (SKIP); a tool that installs but whose smoke run fails **fails the
job**.

Measured 2026-10-25, after a week in which the OpenSSL-1.1 class was found,
`nodejs.org` was rebuilt twice and 967 unresolvable references were recorded:

```
PASS (run from scratch): lz4.org openssl.org tukaani.org/xz facebook.com/zstd
                         sqlite.org rsync.samba.org perl.org stedolan.github.io/jq
                         gnu.org/wget curl.se git-scm.org
SKIP (closure gap):
FAIL (installed but broken):
```

⛔ **Read the SKIP line, not the tick.** A closure that is not fully
published is a *coverage gap*, so a green run with eight skips looks
identical from the outside to this one. Empty is what makes eleven of
eleven an answer.

⛔ **And it was two months stale when that was measured.** Its cron went off
on 2026-08-12 with the others; the previous run was 2026-08-28. The property
held across everything that changed in between — but nobody knew until
somebody dispatched it. A control that only runs when remembered is a
control that reports the past.

**`index-audit.yml` — a gate on the one defect that hides.** Publishing a
version's OCI index is a read-modify-write on one mutable tag, and four
publishers race on it (two arches × `build.yml`, plus `darwin.yml`). When one
loses, the artifact is in the registry, valid and signed, and simply absent from
the index: `pkgx` says "platform not in index" and the package looks published
when it is not. 137 such entries had accumulated unnoticed, found by tripping
over one of them in a build. They are at 0, and this is the daily crawl
(04:00 UTC) that keeps them there. It is also why two dispatches of the same
publishing workflow must never run at once.

**`sonames.yml` — can what we publish actually load?** `zpkb unresolved` reads
every ELF and Mach-O in an installed closure and reports each reference the
store cannot answer. It was written and tested, and until 2026-10-23
**nothing in this repository ran it** — a control that exists and is wired to
nothing is not a control. What that cost: the published `python.org 3.14.7`
for linux/x86-64 needs `libssl.so.1.1` and `libcrypto.so.1.1` in `_ssl` and
`_hashlib`, and this registry publishes no openssl 1.x at all, so python's
`ssl` could not load and every build that fetches over HTTPS died there. The
same artifact for linux/aarch64 needs `libssl.so.3` — one project, one version,
two platforms, one of them wrong. `overrides/python.org.hcl` had already
moved the recipe's pin to `^3`; an override moves a *recipe*, and a
`DT_NEEDED` compiled into an artifact published earlier does not move with it.

`./sonamesweep` takes a **chunk** of the platform's packaged projects and says
which — "clean for chunk 3 of 14 on linux/x86-64" is a sentence that cannot
be read as a clean bill of health, and ~1400 closure installs per platform is
not a thing to pretend to do weekly. It refuses a catalogue for a platform
this host is not: `zpkb unresolved` installs for the **host**, so that answer
would be this machine's artifacts under another platform's name.

**The full sweep says how big this is.** Measured 2026-10-24 over all
fourteen chunks of linux/x86-64:

```
967 reference(s) over 259 project(s), owned by 100 artifact(s)
    218  tcl-lang.org
    152  haskell.org
     82  python.org
     60  kerberos.org
     40  libgit2.org
     36  libevent.org
     30  openprinting.github.io/cups
```

⛔ **The tally is by OWNER, because the owner is what gets rebuilt.** 967
references over 259 projects is a number nobody can act on; the same 967
sorted by whose binary names the missing soname is a work order, and the
counts are steeply unequal — one bad pin in a popular dependency appears
once per dependent.

Against a backlog that size a gate that fails on *any* finding is red every
week, and red on everything is furniture. So the gate goes red only on a
reference **not** in `sonames/baseline-<os>-<arch>.txt` — `zpkb vulnfetch -fail-on-new`
in the shape this measurement has.

`-out` writes each chunk in the format `-baseline` reads, and
`sonamesweep -merge <dir> -chunks 14` assembles them. ⛔ **It refuses an
incomplete set**, which is why it is a command and not `cat`: a baseline
missing one chunk of fourteen is not 13/14 of a baseline — every finding
that chunk would have recorded becomes *new* next run, and the one that
matters is lost in it. `cat` also cannot tell a chunk that found nothing
from a chunk whose job never ran; this can, because `-out` writes the
empty file.

⛔ That first run also went out with `-quiet`, which suppresses the
per-reference lines: it reported "64 unresolvable reference(s)" and named
not one soname. A verdict with its evidence stripped is a line nobody can
act on, and the flag is gone.

### `./npmtag` — does the fixed version exist, and which is it?

"Rebuild at a fixed version" needs that question answered first. The CVE
lane found advisories against the `vitejs.dev` we publish (8.2.1); the
affected range is `>= 8.2.0, < 8.2.4` — and the 8.3 line is affected too
(`>= 8.3.0, < 8.3.3`), so *rebuild at the newest* without looking could
have landed on 8.3.1 and stayed vulnerable.

```console
$ go run ./npmtag vite
alpha        6.0.0-alpha.24
beta         8.3.0-beta.1
latest       8.3.5
previous     6.4.5
```

8.3.5 is past both boundaries, which is what makes the rebuild the right
answer rather than a hopeful one.

⛔ **It prints; it does not judge.** Whether a version is fixed is a
statement about an *advisory's* ranges, which are per release line — a flag
here answering "is this fixed?" would be a second opinion beside OSV's, in
a place nobody would think to check.

⛔ **And it is a committed tool because the last one was not.** This check
was first written as a throwaway in a scratchpad, and the note recording it
said "tool: npmtag (20 lines of Go)" as though it existed. Two days later
the same question came up for the same package and there was no `npmtag` —
not on `PATH`, not in any repository — so the answer was re-derived with
`curl`. The scratchpad is not durable; a repository is.

### `./prefixsweep` — does an artifact's content name its own version directory?

It installs each named project into a throwaway store and reads every regular
file in the installed tree, whole, looking for the package's own
`v<version>` as a **path component**.

```console
$ go run ./prefixsweep -platform darwin/aarch64 fftw.org zlib.net
⛔ BAKED  fftw.org    3.3.11_1 — 9 file(s)
            v3.3.11/lib/libfftw3.3.dylib
                -> @rpath/fftw.org/v3.3.11/lib/libfftw3.3.dylib
⛔ BAKED  zlib.net    1.3.2 — 1 file(s)
            v1.3.2/lib/libz.1.3.2.dylib
                -> @rpath/zlib.net/v1.3.2/lib/libz.1.dylib

2 swept · 2 bake their own prefix · 0 clean · 0 unreadable
```

13 of 13 artifacts swept on darwin/aarch64 bake their own prefix, every one
through an `@rpath` load command. That is what settled go-zpkg/zpkb#386: the
version directory sits in the literal remainder after `@rpath`, so renaming
it makes `dyld` look for a path that no longer exists, and a rebuild
published as `_N` has to be **built** under that name rather than repackaged
into it.

`-needle <literal>` sweeps for a caller-supplied string instead, and **any
hit fails the run** — that form is an assertion, not a census. It is how
go-zpkg/zpkb#387 is checked: `-needle /Users/runner/Library/Caches/brewkit`
must find nothing in an artifact built by a lane carrying zpkb's prefix-map shims.

⛔ **A spelled needle certifies the lane it was written for and no other.**
That darwin needle finds nothing on linux whatever the artifact contains,
because that lane builds with `HOME=/github/home`. Measured 2026-11-03: four
pre-fix linux artifacts swept `4 clean` against `/home/runner`, which meant
nothing at all. The s390x LinuxONE box is a third convention, and it is the
lane where a stray absolute path actually costs something, because that
runner is ours and its paths are not constant between rebuilds.

### `-absolute` — the property, not a remembered string

```console
$ go run ./prefixsweep -platform darwin/aarch64 -absolute sourceware.org/bzip2
absolute paths are reported unless they start with one of:
  /usr/  /bin/  /sbin/  /etc/  /dev/  /var/  /private/var/  /System/ …

⛔ BAKED  sourceware.org/bzip2   1.0.8 — 19 file(s)
            v1.0.8/lib/libbz2.a
                -> /Applications/Xcode_15.4.app/…/MacOSX.sdk
            v1.0.8/bin/bunzip2
                -> /Users/runner/.pkgx
```

It asserts **no absolute path outside the allowlist is baked into a shipped
artefact**, so a lane nobody anticipated fails instead of passing. It also
finds the *class* rather than the instance: the first run turned up
`/Applications/Xcode_15.4.app/…/MacOSX.sdk`, a builder path pinning an Xcode
version, which no needle anyone had written would have caught.

⛔ **The allowlist prints on every run.** It is the part most likely to rot
into a rubber stamp, and a clean result cannot be read without seeing what
was forgiven — which is exactly how the `/home/runner` zero passed for a
question nobody could see was wrong.

Two false-positive classes it had to learn, both from real artifacts: a `/`
preceded by a path character is a **relative** load path (`@rpath/…`,
`@loader_path/../..`), not an absolute one; and the path alphabet must be
strict, because the loose one used elsewhere in this tool swallowed `sed`
expressions out of `bzgrep` and C comment rules out of `bzlib.h`.

⛔ **It takes the needle from the directory that LANDED, not from the version
requested.** An artifact is installed under the directory it *carries*, and a
rebuild published as `3.3.11_1` unpacks to `v3.3.11`. The first form of this
tool searched for `v3.3.11_1` inside a tree named `v3.3.11`, found nothing,
and printed `clean` — a scan that could not read, reporting zero.

⛔ **And it reads binary files, because that is where baked prefixes live.**
The measurement this tool replaces was a `grep -rl` that returned 0 files and
was published on the issue as "fftw's artifact bakes nothing". That `grep`
resolves to `ugrep` with `-I`: binary files skipped. All nine of fftw's hits
are Mach-O images. A text-only search cannot see a baked prefix at all.

⛔ **A project it could not read prints `UNREAD` and is never folded into
`clean`**, and a run that swept nothing exits non-zero — "0 bake their own
prefix" and "nothing was measured" print almost the same line, and only one
of them is an answer.

### How the lanes bootstrap their tools, and why it is one line per workflow

Every publishing lane starts by installing `zpkb`, `pkgx` or `pkgm` from source,
and all of them need the *current* `main` rather than whatever a module proxy
has cached — a catalogue or an artifact built by an old `zpkb` is the one thing these
jobs must not publish.

That used to be written `GOPROXY=direct go install …@main`, at fourteen sites
across eight workflows. `direct` applies to the **whole** module graph, not to
the module named on the line, so the bootstrap depended on every vanity-import
host in the closure being reachable. On 2026-10-12 `gopkg.in` answered 502 for
hours and the darwin lane failed twice in ninety seconds, having built nothing:

```text
reading gopkg.in/yaml.v3/go.mod at revision v3.0.1: … exit status 128:
fatal: unable to access 'https://gopkg.in/yaml.v3/': The requested URL returned error: 502
```

The policy is now stated once per workflow, in its top-level `env:`, which is
the narrowest scope that covers every `go` invocation in a file — including one
buried inside a longer script, and with no dependency on `actions/checkout`
having run:

```yaml
env:
  GOPROXY: https://proxy.golang.org,direct
  GONOPROXY: github.com/go-zpkg/*
```

Dependencies come from the proxy, which is a cache that survives an upstream
host going down; `go-zpkg` modules still go straight to GitHub, so `@main` is
the commit it says. Measured both ways on one machine in one minute with a
clean module cache — `GOPROXY=direct` exit 1, the configuration above exit 0 —
and the narrowness proved by pointing `GOPROXY` at a dead address, where our
modules still resolve and `gopkg.in/yaml.v3` does not.

`go run ./goproxycheck` holds the eight copies level: it refuses any command
line that sets the policy inline, and any workflow that installs a module by
version without declaring it. It runs in CI as part of `go test ./...`, reads
composite actions as well as workflows, and **exits 2 if it read no files at
all** — a scan that could not reach its input must not report a clean tree.

## Two channels — every platform, both

Every platform — linux, darwin **and** windows — publishes to **both** channels:

- the **signed OCI registry** `ghcr.io/go-pkgx/packages` (SBOM + provenance +
  signature, via `zpkb publish`), and
- the **GitHub Pages pkgx dist mirror** `https://go-zpkg.github.io/packages`.

The four build workflows (`build.yml`, `darwin.yml`, `windows.yml`,
`windows-rust.yml`) each publish their packages to the OCI registry *and* upload
their pkgx dist tree as a `dist-*` artifact.

Build and publish are separate jobs. The build job runs on the self-hosted
runner with a read-only token and **no secret**: it builds, then declares the
digest of what it staged (`declare-*` artifact). A GitHub-hosted `publish` job,
the only one holding the signing key and registry credential, downloads the
staged tree, checks it against the declared digest with `distdigest` (a missing
declaration fails the leg) and only then runs `zpkb publish`. On `windows.yml`
and `windows-rust.yml` it lists what may be published with `winstage`, which
accepts only the expected layout; a failed publish fails the leg. The catalogue
is signed and pushed from that hosted job too. A LAN/loopback destination is the
exception: the build job pushes unsigned and unauthenticated, with no
catalogue. Every action in the workflows is pinned to a commit SHA (tag kept as a
comment), and a test keeps it so. A single deployer,
`.github/workflows/pages.yml`, then unions the latest successful run of each build
workflow into one combined site and deploys it to Pages — so the dist mirror
carries all platforms side by side (`<project>/<os>/<arch>/…`).

## Windows

pkgx ships no Windows packages, so this repo cross-builds pantry projects to
Windows PE packages and publishes them, like every other platform, to **both** the
signed `ghcr.io/go-pkgx/packages` OCI registry and the
`https://go-zpkg.github.io/packages` Pages mirror.

- **`.github/workflows/windows.yml` (Go).** Go tools cross-build to Windows *for
  free* — `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build` yields a
  self-contained `.exe` with no libc and no DLLs — so a large slice of the pantry
  (**351 Go projects** in `windows/go-projects.txt`) becomes Windows packages with
  no per-recipe work. For each `slug|github-repo|bin` row it finds the newest tag,
  clones it, builds, lays the `.exe` out as a pkgx dist tree
  `<slug>/windows/x86-64/{versions.txt, v<ver>.tar.gz}` + `package.yml`, and
  stages it as a build artifact; the hosted `publish` job then verifies the
  digest and `zpkb publish`es it (signed) to the OCI registry as `windows/x86-64`.
- **`.github/workflows/windows-rust.yml` (Rust).** Cross-builds the Rust projects
  in `windows/rust-projects.txt` with mingw-w64 (colocating the mingw runtime DLLs
  for self-containment), stages each build, and the hosted `publish` job signs and
  publishes it to the OCI registry; its dist tree is uploaded for the Pages mirror.
- **`.github/workflows/windows-proof.yml` (e2e proof).** Cross-builds a *real* tool
  (`sqlite3`, x86-64 + aarch64) with the same llvm-mingw toolchain the pantry ships,
  then on a `windows-latest` runner builds `pkgx.exe`, serves the dist locally, and
  **fetches + runs the package on real Windows** — the guarantee that a cross-built
  Windows package actually runs via pkgx.

Like `build.yml`, every one of these triggers on `workflow_dispatch` alone (no
`on: push`; their crons have been commented out since 2026-08-12, and
`index-audit.yml` is the only scheduled workflow left). The data files live under `windows/` (`go-projects.txt`,
`go-projects-all.txt`, `rust-projects.txt`, `rust-projects-all.txt`); add rows to
scale. Consume the Windows packages from either channel:

    ZPKG_DIST=https://go-zpkg.github.io/packages zpkx syft.exe --version
    ZPKG_DIST=oci://ghcr.io/go-zpkg/packages     zpkx syft.exe --version

## wasip1/wasm

A pilot target for an in-browser container engine: pure-Go projects built with
`GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0` become `.wasm` modules, published (signed,
OCI-only for now — no Pages mirror) to `ghcr.io/go-pkgx/packages` with OCI platform
`os=wasip1, architecture=wasm` — the Docker+Wasm / CNCF wasm-oci-artifact
spelling; the pkgx slug is `wasip1/wasm`.

- **`.github/workflows/wasip1.yml`.** `workflow_dispatch` only. An explicit matrix
  (slug, pinned tag, main package) rather than a derived list: `go build -o f .` on
  a *library* writes an archive and exits 0. Each module is staged as
  `bin/<name>.wasm` (a recipe's `provides: bin/<name>` stays extension-free;
  `artifact.ResolveBinPath` finds the `.wasm` on a wasm host, as it finds `.exe` on
  Windows), **run under wasmtime** (`wasmtime run --dir=/ --env PWD="$PWD" x.wasm <args>`, as Go's own `go_wasip1_wasm_exec` does), then
  `zpkb publish --platform wasip1/wasm`. A publish failure fails the job.
- **Pilots:** `filippo.io/age` 1.3.2, `github.com/cpuguy83/go-md2man` 2.0.7 and
  `mvdan.cc/sh` (`shfmt`) 3.14.1.
- **Go lane, wave 2 (27 more, 30 in all).** Each was built for `wasip1/wasm` and run
  under wasmtime 50.0.1 with its smoke arguments before it was listed, and is pinned
  to an exact upstream tag: `yq`, `gojq`, `jsonnet` (go-jsonnet), `gofumpt`,
  `tomljson` (go-toml), `yamlfmt`, `actionlint`, `editorconfig-checker`, `revive`,
  `gomodifytags`, `go-junit-report`, `kube-score`, `gnostic`, `jj`, `hclfmt` (hcl),
  `misspell` (golangci), `xurls`, `tomlv` (BurntSushi/toml), `json2yaml`, `crane`
  (go-containerregistry), `mockgen`, `jd`, `gosec`, `addlicense`, `hcl2json`, `mmark`
  and `protoc-gen-go`. The matrix runs `max-parallel: 6` so the 30 jobs do not
  starve the other lanes. Measured not to build for `wasip1/wasm` at their latest
  tag, with the full compiler error kept (do not retry):
  - `dasel`: `atotto/clipboard` has no wasip1 `readAll`/`writeAll`.
  - `golines`, `helm-docs`: `sirupsen/logrus` `isTerminal` undefined.
  - `gron`: `fatih/color` -> `mattn/go-isatty` `IsTerminal` undefined.
  - `duf`, `html-to-markdown`: `muesli/termenv` terminal-colour fields undefined.
  - `minify`: `djherbis/atime` `Stat_t.Atime` has a different type.
  - `cue`: `internal/robustio` undefined; `gomplate`: `azblob` `Mmb` undefined.
  - `buf`: `docker/go-connections` (`syscall.RawSockaddrUnix`, `ForkLock`),
    `buf.build/go/app` and `bufbuild/protoplugin` platform symbols undefined.
  - `cobra-cli`: `spf13/viper` v1.10.1 needs `fsnotify.Watcher` (no wasip1 backend).
  - `csvtk`: `cheggaaa/pb` `termutil` (`lockEcho`, `unlockSignals`) undefined.
  - `glow`: `atotto/clipboard`, `muesli/termenv` and `bubbletea` v2 (`listenForResize`,
    `initInput`) undefined.
  - `helm`: `moby/term` needs `unix.Termios`/`TIOCGWINSZ` ioctls.
  - `miller`: the Go compiler rejects a generated parser table
    (`function too big: ... exceeds 65536 blocks`).
  - `nfpm`: `go-git/go-git` `isSymlinkWindowsNonAdmin` undefined.
  - `opa`: `reeflective/readline` `GetSize` undefined.
  - `seqkit`: `vbauerster/mpb` `cwriter` needs `unix.IoctlGetWinsize`/`IoctlGetTermios`.
  - `task`: `atotto/clipboard`, `u-root/pkg/ls` (`Stat_t.Rdev`, `unix.Major`),
    `bubbletea` v2 undefined.
  - `trdsql`: `modernc.org/libc` has no wasip1 packages (build constraints exclude
    every file), so `modernc.org/sqlite` cannot build.
  - `vale`: `smacker/go-tree-sitter` is cgo (all grammars excluded), plus
    `adrg/xdg` and `otiai10/copy` (`syscall.Mkfifo`).

  Not built because of the tag format, not the code: `staticcheck`, `jmespath/jp`
  and `golang/tools` (`gopls/v...`) have tags without a `v` prefix, but the matrix
  clones `v<version>`. A `tag:` field in the matrix would admit them (follow-up).
- **C tools (`wasip1-c.yml`).** Built with OUR toolchain, not a prebuilt wasi-sdk:
  the `llvm.org` artifact (clang, wasm-ld, llvm-ar), plus two cross parts built from
  source in the pantry overlay following wasi-sdk's `cmake/wasi-sdk-sysroot.cmake`:
  `compiler-rt.llvm.org/wasi` (libclang_rt.builtins for wasm32-wasip1 + clang's
  headers, laid out as a resource dir) and `github.com/WebAssembly/wasi-libc` (the
  sysroot). `zpkb --platform wasip1/wasm build` adds the three and imposes
  `clang --target=wasm32-wasip1 --sysroot=… -resource-dir=… -mcpu=lime1
  --rtlib=compiler-rt` through `$ZPKB_CC` (the shims re-exec it, so a recipe cannot
  lose it). Each project has its own small recipe under
  `wasip1/recipes/<slug>/package.hcl` (static, no dlopen, no threads) — HCL2,
  which is the default recipe format, and `recipefile.Names` tries it first.
  ⛔ **That makes zpkb `>= v0.50.0` a hard requirement for this lane**, not
  hygiene: `zpkb build --recipe` read every path as YAML until then
  (go-zpkg/zpkb#389), and an older pin does not warn — it fails with a yaml
  unmarshal error about the first attribute of a perfectly good HCL file.
  Pilots, built, run under wasmtime 50 and
  published as `wasip1/wasm`: `zlib.net` 1.3.2 (libz.a + minigzip), `sqlite.org`
  3.53.4 (the shell; a query is run) and `lua.org` 5.4.9 (errors are thrown with
  setjmp/longjmp, compiled to the standard exception-handling instructions with
  `-mllvm -wasm-enable-sjlj -mllvm -wasm-use-legacy-eh=false -lsetjmp`; a
  `pcall(error)` is run). wasi-libc declares but does not define
  `tmpfile`/`tmpnam`/`system`, which lua stubs.
  - **Sovereign.** The build runs INSIDE the rootfs `zpkb builder` stages from
    `builder/toolchain.txt` (`builder/sovereign-zpkb.sh`: unshare + chroot + the pkgx
    environment of `sovereign-build.sh`), so `sh`, `make`, coreutils, clang and
    wasm-ld are artifacts in that tree; the runner supplies three static Go binaries,
    the namespace and wasmtime (the runtime under test). A "what ran, from where"
    step prints `command -v` of each tool from inside the chroot: `/bin/sh`
    (the tree's), `/zpkg/gnu.org/make/…`, `/zpkg/gnu.org/coreutils/…/{install,cp}`,
    `/zpkg/llvm.org/…/{clang,clang++,wasm-ld,llvm-ar,llvm-ranlib}`; `gcc` is absent.
  - **C++.** `libcxx.llvm.org/wasi` (libc++ + libc++abi for wasm32-wasip1, from
    wasi-sdk's `define_libcxx_sub`; no exceptions, `-fno-exceptions` in the
    `$ZPKB_CXX` stencil). Pilot: `github.com/simdjson/simdjson` 5.0.5 (the library
    from upstream plus a 15-line stdin-to-stdout minifier; upstream's tools fetch
    cxxopts at configure time), run under wasmtime.
  - **More C tools.** Eight recipes added after the pilots, each built with
    wasi-sdk 34 and run under wasmtime 48 before being put in the matrix (the CI
    smoke then runs each again on both build hosts): `sourceware.org/bzip2` 1.0.8,
    `facebook.com/zstd` 1.5.7, `lz4.org` 1.10.0 (`lz4 -b` compresses and
    decompresses), `github.com/google/brotli` 1.2.1, `pcre.org/v2` 10.49
    (`pcre2grep`, `pcre2test`; no JIT, no fork-based callouts), `libexpat.github.io`
    2.9.0 (`xmlwf`), `stedolan.github.io/jq` 1.8.2 (oniguruma vendored) and
    `github.com/ccxvii/mujs` 1.3.7 (JavaScript; setjmp/longjmp as for lua). The
    matrix runs at most 4 jobs at once (`max-parallel: 4`); it is now 24 jobs.
    Each recipe's header lists what wasi-libc could not carry (`chown`/`fchown`
    undeclared, `fchmod`/`utime` defined as ENOSYS, `signal` behind
    `-D_WASI_EMULATED_SIGNAL`, the 64 KiB default stack) and the fix. A wasip1
    module reaches only the directories `--dir` grants it.
  - **aarch64.** The same four pilots on GitHub's native `ubuntu-24.04-arm` runner,
    with the toolchain artifacts published for linux/aarch64 hosts too (this needed
    `curl.se` 8.12 for aarch64: cmake's own dependency resolved to a curl linked
    against libssl.so.1.1).
  - Not yet: C++ exceptions (wasi-sdk's "DUAL": `-fwasm-exceptions` + libunwind),
    darwin hosts.
- **Out of scope:** anything needing cgo on the host side.

## License

BSD-3-Clause © the go-zpkg authors.
