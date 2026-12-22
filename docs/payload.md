# Desktop audio helper source kit

| Target | Authorized link import |
|---|---|
| Linux x86-64 glibc, OpenSSL 3, zlib, system CA roots, executable private storage | Source-built yt-dlp, private interpreter and QuickJS inside Ares. Tested on Debian 13. This build references glibc 2.38 symbols. |
| Linux arm64, macOS amd64/arm64 and other targets | No bundled helper. Import audio files in Studio or explicitly configure a compatible local tool. |
| Android | Phone-only mode runs yt-dlp 2026.12.12 on CPython 3.13.16 for Android (Chaquopy target build, MIT) through Ares's launcher, with the same QuickJS and challenge solver. See android/licenses. Connecting to a host keeps working. |

The sole Linux x86-64 desktop executable contains an independent process
payload. At startup it checks and restores versioned private files by SHA-256.
The interpreter only imports modules from the adjacent source zip. A QuickJS
command line (qjs) sits beside it: yt-dlp runs YouTube's JavaScript challenges
with it, because without a JavaScript runtime yt-dlp is limited to one player
client that YouTube refuses (HTTP 403). No Python installation, pip, Node,
FFmpeg, account, cookies or automatic dependency download is needed for
supported inputs. There is no conversion fallback.

## Provenance and component separation

* [Official yt-dlp 2026.12.12 PyPI source](https://pypi.org/project/yt-dlp/2026.12.12/#files)
  SHA-256 `972667be758bdcecc53a45bd8cadd16b90f36acc8d8e3678bda3edbb7fe44b0a`.
  PKG-INFO declares Unlicense. Only yt_dlp Python modules are selected, excluding
  PyInstaller hooks. No optional downloads.
* [Official yt-dlp-ejs 0.9.0 PyPI wheel](https://pypi.org/project/yt-dlp-ejs/0.9.0/#files)
  SHA-256 `26645e3c6ef8cf9fe1ecd99fbbc56c4e2571ee00d0e405bf042b8ceeed55659b`.
  yt-dlp's YouTube challenge solver. The wheel is pure source: its yt_dlp_ejs
  .py and .js files are added to the source zip unchanged. Its license file
  (Unlicense, with the MIT and ISC terms of the bundled JavaScript) is in NOTICES.
* [QuickJS (quickjs-ng) 0.18.0 source](https://github.com/quickjs-ng/quickjs/archive/refs/tags/v0.18.0.tar.gz)
  SHA-256 `28bcd89aa3683fd2a946537e5ce3f11cc46b5cbf3383c7561aaef3df5ff9f1dd`.
  MIT. Built unchanged as qjs by scripts/audio/qjs.sh, needing only libc and libm.
* [CPython 3.13.18 source](https://www.python.org/ftp/python/3.13.18/Python-3.13.18.tar.xz)
  SHA-256 `abb0102e6d4ae027509bcb82327d9dd85515b44a3ba8ad538cfc5e9847029f68`.
  PSF and included terms apply. The build selects static modules, disables
  readline, gdbm, Tk and other optional modules, and omits tests and ensurepip.
  Upstream source is unchanged. See scripts/audio/python.sh and pack.py for the
  precise module selection and isolation file. The runtime includes CPython's
  own Expat and HACL code. The kit and `ares notices` include their notices,
  Python's LICENSE and Doc/license.rst, and the yt-dlp license.
* The ELF dependency check requires exactly libc, libm, libz, libcrypto and
  libssl as host libraries for the interpreter, and libc and libm for qjs. Those operating system libraries are not bundled.
  The version floor may change with the build toolchain. Check the kit before
  deployment. Ares's own Apache-2.0 license does not replace component terms.
* Rejected artifact: [PyInstaller yt-dlp_linux](https://github.com/yt-dlp/yt-dlp/releases/tag/2026.12.12)
  SHA-256 `57fb976d662123be366065e364f0f4a8924007c2988c7b1ca3b309201333cc7a`.
  The previous candidate used that GPL-covered binary. Its matching complete
  source was unverified. It is excluded from this build and source kit.

## Rebuild

Use Linux x86-64, GCC, GNU make, binutils, glibc headers, libssl-dev,
zlib1g-dev, pkg-config, Python 3 with zlib for packaging, GNU tar, gzip,
xz-utils and coreutils. An online source build also uses curl. In the
repository, `make build` stages the payload on Linux amd64. Plain Go builds
without staging are development builds. To rebuild offline, extract
ares-helper-sources.tar.gz into a clean directory and run there:

```sh
ARES_AUDIO_SOURCES="$PWD" bash scripts/stage-audio-helper.sh
(cd cmd/ares/audio/runtime && sha256sum -c ../../../../SHA256SUMS)
```

Use the same toolchain (toolchain.txt) to compare byte-for-byte. The kit
contains all four original source archives, build scripts, notices and the tested
manifest. No patches are needed. Generated files are under cmd/ares/audio/runtime.
To stage from an extracted kit inside a checkout, set ARES_AUDIO_SOURCES to
the absolute kit directory before running the checkout's script.

## Release controls

Run `ARES_REQUIRE_PAYLOAD=1 make check`. The release workflow stages once,
checks isolation and repair, then builds from a clean Git archive using
`scripts/build-desktop-release.sh VERSION`. It compares the clean build's
manifest to the tested payload. The same workflow must attest, checksum
and attach the matching source kit alongside the four desktop archives.
The build must pass scripts/audio/verify-source.sh. Review the upstream
source licenses, runtime dependencies, build recipes and complete notices on
every pin change before updating scripts/audio/reviewed.sha256. No helper
self-update. The exact kit must regenerate itself and the tested helper
offline on the same builder. CI checks those bytes inside the Linux x86-64
executable. The sign job rechecks a digest covering all six unsigned inputs
before accessing signing secrets. A missing or mismatched digest stops it.

An explicit repository hold (ARES_HELPER_SOURCE_READY=0) stops both jobs.
Unset or 1 permits the checks to run. Neither overrides failed checks.
The independent ARES_ANDROID_RELEASE_ENABLED=1 switch, master-only signing
environment and pinned certificate remain required.

Extract the Linux amd64 package to an empty directory. Set ARES_TEST_BUNDLE
to that directory and ARES_TEST_SOL to an absolute Sol executable. Run
`go test -count=1 -v ./e2e -run TestPairedSol` in the checkout. FFmpeg
generates a test recording outside the host's empty PATH.

## Songs support by host

Only the staged Linux x86-64 distribution has built-in Songs search and
permitted audio saving. An external CLI override on another desktop can
support Studio links, but does not enable Songs. An Android arm64-v8a or
x86_64 listener can request Songs from that supported host. The phone
neither runs the helper nor stores an independent library. The macOS and
Linux arm64 packages are cross-builds without an interpreter. No Windows
package is produced by the release workflow.

The accelerated PR job builds the real APK and a disposable test host with
a deterministic substitute for the helper in a separate directory. The
receiver APK is an offline test browser with no network permission. Neither
fixture is built into release packages. The independent desktop job builds
the real helper and compares its manifest and notices to the source kit.
