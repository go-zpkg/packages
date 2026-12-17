# zbk lock
#
# `spec` is a Merkle hash over the platform, the name, the resolved
# version, the PARSED recipe (so reformatting does not move it) and the
# spec hashes of the dependencies — Spack's shape, whose packaging guide
# counts "a canonical hash of the package.py recipes" among a spec hash's
# inputs. A version alone calls two builds the same when a build script
# changed under them.
#
# What this still does NOT pin: the BYTES of the built artifact. The spec
# hash covers the inputs, as Nix's and Spack's do; an output digest is a
# different promise and is not made here.
#
# Sorted by project, not in build order: a lock is read as a diff, and a
# topological order makes every line move when one dependency does.
#
# `zbk lock --check <this file>` re-resolves and says what moved.
# `zbk factory --lock <this file>` BUILDS these versions.
#
# `zpkx --lock <this file>` RUNS them — but only if every pin is
# PUBLISHED for this platform. A lock pins what the RECIPES can build,
# which runs ahead of what the factory has published: measured
# 2026-10-08, a fresh lock of curl.se for linux/aarch64 had 2 of its 5
# pins ahead of the published artifacts, and `zpkx --lock` refused it.
# `zbk lock` says at write time which pins are not installable, and
# `zbk lock -runnable` pins what is published instead.

lockfile_version = 1
zpkb             = "v0.150.0"
platform         = "linux/x86-64"
generated        = "2026-12-17T10:28:09Z"
pantry           = "1879069619956097ab80525b9c27ad15f1f07229"
overlay          = "e2552d1ddee1cf90663d072b1afa888cd80a8593"
overrides        = "sha256:733c9772bd38e5c37e97d6642866a24225b0edba204c4869c1a1eb1d1348b4de"
pinned           = "recipes"
roots            = ["curl.se@=8.24.0", "freedesktop.org/pkg-config", "gnu.org/autoconf", "gnu.org/automake", "gnu.org/bash", "gnu.org/binutils", "gnu.org/bison", "gnu.org/coreutils", "gnu.org/diffutils", "gnu.org/findutils", "gnu.org/gawk@~5.3", "gnu.org/gcc/libstdcxx", "gnu.org/glibc", "gnu.org/grep", "gnu.org/gzip", "gnu.org/help2man", "gnu.org/libtool", "gnu.org/m4", "gnu.org/make", "gnu.org/patch", "gnu.org/sed", "gnu.org/tar", "gnu.org/texinfo", "kernel.org/linux-headers", "llvm.org", "libcxx.llvm.org", "go.dev@=1.27.5", "cmake.org", "rsync.samba.org", "libexpat.github.io", "tukaani.org/xz", "gnu.org/mpc", "python.org", "ninja-build.org", "lz4.org"]

locked = {
  "bytereef.org/mpdecimal" = { version = "4.0.1", spec = "sha256:b0b71ec13ecfda0b6e81cd8b10853c6c99437412ed672c6323f736ff5940a881", tag = "mpdecimal-4.0.1.tar.gz" }
  "cmake.org" = { version = "3.28.6", spec = "sha256:ddbb05d16268279bcbeb0870bb19037b24b88193a809e87ef415c3d915887607", tag = "v3.28.6" }
  "curl.se" = { version = "8.24.0", spec = "sha256:862251f8c63996899e612fdeb19ce599f81bebddcf1008b0cf126d318012e471", tag = "curl-8_24_0" }
  "curl.se/ca-certs" = { version = "2026.12.03", spec = "sha256:a41c349e41486593d55b8ba04a981d0fdf4f396d90ea62d9583812d18a037045", tag = "cacert-2026-12-03.pem" }
  "facebook.com/zstd" = { version = "1.6.0", spec = "sha256:30e2c2a4ee27bcee46f48977feaf6478544797e56abe404aa6e65544668723ca", tag = "v1.6.0" }
  "freedesktop.org/pkg-config" = { version = "0.29.2", spec = "sha256:63ee630c25f93283502609b924808ef99ba0379e524057fb4a4ad0aa0ddb393b", tag = "pkg-config-0.29.2.tar.gz" }
  "github.com/besser82/libxcrypt" = { version = "4.5.2", spec = "sha256:a62eb217954fe169de5cba565f1feba2dd562902746e39ab80efaaa7e21a25bf", tag = "v4.5.2" }
  "gnome.org/libxml2" = { version = "2.15.4", spec = "sha256:c040bffb6949e17a0b215f318dc6d0ee4382ae143298c76809c0165590212781", tag = "libxml2-2.15.4.tar.xz" }
  "gnu.org/autoconf" = { version = "2.73", spec = "sha256:a5a48453b845561f50903670702e2e57d2c6ac29a6e713199c84856ee0120555", tag = "autoconf-2.73.tar.xz" }
  "gnu.org/automake" = { version = "1.20", spec = "sha256:3b7fb6f59ff25a5399552e6cb87912c3bbe26b2625744fba77092daf49cbaf17", tag = "automake-1.20.tar.xz" }
  "gnu.org/bash" = { version = "5.3", spec = "sha256:969385d135d9d215b463fd36fa5d048482a8565a3d979566186693454f161bb3", tag = "bash-5.3.tar.gz" }
  "gnu.org/binutils" = { version = "2.47", spec = "sha256:e91ba3d02f36a2e8b00ae6b5253ababd0a9cf76e934bd765f3743e2af1a1dab4", tag = "binutils-2.47.tar.xz" }
  "gnu.org/bison" = { version = "3.8.2", spec = "sha256:46b53aac17e2d64e9140ff55947e373edfb1c7d084d098c83e1dc6fb915481ba", tag = "bison-3.8.2.tar.xz" }
  "gnu.org/coreutils" = { version = "9.12", spec = "sha256:82c4d34246f6f0199c5addaa830be29c6e7207eaad33cfe001e341a041644d91", tag = "coreutils-9.12.tar.xz" }
  "gnu.org/diffutils" = { version = "3.12", spec = "sha256:c8f141feec26ca0f85df40e22d201f516dfd82ba9c58613a80f3e0e87e63404d", tag = "diffutils-3.12.tar.xz" }
  "gnu.org/findutils" = { version = "4.11.0", spec = "sha256:0d993d5da882c1fa3fdb74f72e6c7a4ee2fdf57abbf792a23934de802c481557", tag = "findutils-4.11.0.tar.xz" }
  "gnu.org/gawk" = { version = "5.3.2", spec = "sha256:22c80ae0f7b5afc47949d2b6e5125b11edf34ce4f1418e3c041788d24c7ad05d", tag = "gawk-5.3.2.tar.xz" }
  "gnu.org/gcc/libstdcxx" = { version = "16.2.0", spec = "sha256:0822132a50051830dd02437b4eb30833d52b0a572dac67a7a3274368e232fe49", tag = "gcc-16.2.0" }
  "gnu.org/gettext" = { version = "1.0", spec = "sha256:3f1cf2a459d5ecbdcd383cda27a5cdbd6be0fa101e6824cbbe5cbcb808a76d1e", tag = "gettext-1.0.tar.xz" }
  "gnu.org/glibc" = { version = "2.44", spec = "sha256:ca494b3bb14ea38f05981117c930d19e392fce2693e9f4a2cda569f8a2fb4c1b", tag = "glibc-2.44.tar.xz" }
  "gnu.org/gmp" = { version = "6.3.0", spec = "sha256:2550501a33b8775299181c07cc41ddf31d718a1b401fbbea05ecb14fc52c9af7", tag = "gmp-6.3.0.tar.xz" }
  "gnu.org/grep" = { version = "3.12", spec = "sha256:9d016f663e3c08f73fa4e37ede8e0a69409a106a9ecb9da5cd1e108266b2d63b", tag = "grep-3.12.tar.xz" }
  "gnu.org/gzip" = { version = "1.15", spec = "sha256:e87c6c8a1715ae26b2bad6e90dc66ac3bab82650eaa9b48261295c9f2db2c260", tag = "gzip-1.15.tar.xz" }
  "gnu.org/help2man" = { version = "1.49.3", spec = "sha256:815868e20c521d719f03bab714f2e82c760432be19629a622418ecc6dc9a8eed", tag = "help2man-1.49.3.tar.xz" }
  "gnu.org/libidn2" = { version = "2.3.8", spec = "sha256:373119a3cb67497bd7e115311444e5413d8392ec0814c05fcfc1920a297eceab", tag = "libidn2-2.3.8.tar.gz" }
  "gnu.org/libtool" = { version = "2.6.2", spec = "sha256:1fb4b2c47efcdb33078514565a55d67ff7b746b9148b593c3fe79d5408139d11", tag = "libtool-2.6.2.tar.xz" }
  "gnu.org/libunistring" = { version = "1.5", spec = "sha256:73860d98b472fbcb4ffa65d77f7bc0da94ed0c1fafafbc8da8ca3e147f3e0590", tag = "libunistring-1.5.tar.xz" }
  "gnu.org/m4" = { version = "1.4.21", spec = "sha256:ae2b4242fd4a9a13bcf5e6abd4bfbb490bc9363d60e6983624612a0f871532ed", tag = "m4-1.4.21.tar.xz" }
  "gnu.org/make" = { version = "4.4.1", spec = "sha256:f788d5e44c6457bfcce29f1badad0bc23b3681dced75609087ee218f931cb829", tag = "make-4.4.1.tar.gz" }
  "gnu.org/mpc" = { version = "1.4.1", spec = "sha256:8cb2067d400f575bf673ce4d79c851da62bd527a51de1572c09b4a43c900ab2f", tag = "mpc-1.4.1.tar.xz" }
  "gnu.org/mpfr" = { version = "4.2.2", spec = "sha256:6366657c42dfd07980b9411641d96cad6dc7ae2000ef6f45c58e7372f56e382a", tag = "mpfr-4.2.2.tar.xz" }
  "gnu.org/patch" = { version = "2.8.1", spec = "sha256:dcfdac26c75ae96aac7d22e1c76febc6b2ef68fe89fb2577fc2221856bd49386", tag = "patch-2.8.1.tar.xz" }
  "gnu.org/readline" = { version = "8.3", spec = "sha256:33a08fd1c1f0134905fa01364225f9dcd816e462b15669e17e669ee8bfabe450", tag = "readline-8.3.tar.gz" }
  "gnu.org/sed" = { version = "4.10", spec = "sha256:797f7ebb6e069806877b32c2bbc52f6fc6b9efb74bb63f8f856e378c6d8f4a94", tag = "sed-4.10.tar.xz" }
  "gnu.org/tar" = { version = "1.35", spec = "sha256:6c52b666a19fc8fd0047bdba46df174eb3e78eea05bd537b29ab509ca09dc75a", tag = "tar-1.35.tar.xz" }
  "gnu.org/texinfo" = { version = "7.3", spec = "sha256:e409da54ff2c698380db72208f73382292af37856ad6a1675382e6f664c865fb", tag = "texinfo-7.3.tar.xz" }
  "go.dev" = { version = "1.27.5", spec = "sha256:6f31680c4e624b2267465c9bf6d508059d170b8377502f67d6a3a97c05cd24ce", tag = "go1.27.5" }
  "invisible-island.net/ncurses" = { version = "6.6", spec = "sha256:2c7569c980362f94ff295e03d31bf51f1424d8cc338a1aa58e28f8d8e0308adf", tag = "ncurses-6.6.tar.gz" }
  "kernel.org/linux-headers" = { version = "7.2.15", spec = "sha256:4ee775a13fe85e55c1073a8eec5b6c8d60fce5e0f68ac13fa4bd155a942107df", tag = "linux-7.2.15.tar.xz" }
  "libcxx.llvm.org" = { version = "23.1.8", spec = "sha256:5859a2fab7e7a9f7fd03a1d856ab946ffd9a8b0a4f423c7262e60a0e4b15e95a", tag = "llvmorg-23.1.8" }
  "libexpat.github.io" = { version = "2.11.0", spec = "sha256:e08cc45ad37678bf1721ffcec9d7e000d7822c1c7c7a534afdd3eaacf2434c6d", tag = "R_2_11_0" }
  "llvm.org" = { version = "23.1.8", spec = "sha256:dfd3b24e8db02669bfbb9ea097ed37c4bd529401eb9784cd21561eb756101060", tag = "llvmorg-23.1.8" }
  "lz4.org" = { version = "1.11.1", spec = "sha256:e78babc0f57598158fc03f87eaecd7ce1e6e3725de08339044c275669bd6104f", tag = "v1.11.1" }
  "nghttp2.org" = { version = "1.71.0", spec = "sha256:aa31c21ef33f7fa80b63dfb289fa942a164786b4a9fe7fdf72fcfd26815c3f02", tag = "v1.71.0" }
  "ninja-build.org" = { version = "1.13.2", spec = "sha256:6d4ed762f22a963f0bc6e9cee1101d55c14d5871a9ac3c7c4ee8c2408eec6b81", tag = "v1.13.2" }
  "openssl.org" = { version = "3.5.10", spec = "sha256:da83e10f2ec738a10c58813005174b77548f5b9da59b9caa859e649c42fa162b", tag = "openssl-3.5.10" }
  "pcre.org/v2" = { version = "10.50", spec = "sha256:8fc3475bdf5c77067ca1041b763dc034052b658d4d63dccbe463c9c9f066ab1a", tag = "pcre2-10.50" }
  "perl.org" = { version = "5.44.0", spec = "sha256:3141d586d2d65413371421864ecce4c897c21ff03cac173522ab4100a8d7ae37", tag = "v5.44.0" }
  "python.org" = { version = "3.11.18", spec = "sha256:05e6093748fc47239c1cfeb481bf174620e9784d0fc9ddd9e6bccb2d953fcb1d", tag = "v3.11.18" }
  "rockdaboot.github.io/libpsl" = { version = "0.23.3", spec = "sha256:77e60cce6e7e2bcad0f03700827368703d391f862f5bb6da2ef22f48fc6f9c52", tag = "0.23.3" }
  "rsync.samba.org" = { version = "3.5.2", spec = "sha256:ea27b05e52764fdf32ed3786c72f65bb74c2854d3fa66188ebd255e429df878b", tag = "rsync-3.5.2.tar.gz" }
  "sourceware.org/bzip2" = { version = "1.0.8", spec = "sha256:23c0033017c20257a3c7551f76018c759bdf886251b08f40f4ab11f5dad8b6d4", tag = "bzip2-1.0.8.tar.gz" }
  "sourceware.org/libffi" = { version = "3.8.3", spec = "sha256:585fc07c02c4fe50e4a4365fb120e0ff3eae27081778472c8d385856e1e3ac61", tag = "v3.8.3" }
  "sqlite.org" = { version = "3.55.0", spec = "sha256:2aab9ad8830d26008b5439b80f0fb04dacbec06e4992e6832020a19eab97ab56", tag = "version-3.55.0" }
  "tukaani.org/xz" = { version = "5.8.5", spec = "sha256:6ab2e145a8b97a4e39b9a7c9fe389fe1f3d2ed66589432898fc5a3fef527cf78", tag = "v5.8.5" }
  "zlib.net" = { version = "1.3.1", spec = "sha256:e27fe4093031521c5bdf862daf7306add575d63f0de1a5b97e930170c95a87dd", tag = "v1.3.1" }
}
