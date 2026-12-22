# Ares for Android

Choose **Use this phone** to run Ares on the phone itself: search, yt-dlp and the
library all run inside the app, with no computer online. In Settings, choose Sol's
folder in the file picker and saved songs are copied to `Ares/Music` there, so Sol
syncs them to your other devices. The interpreter is CPython 3.13 for Android and
yt-dlp 2026.12.12 (see [licenses](licenses/README.md)); `android/python.sh` fetches
them pinned by SHA-256 and compiles the small launcher. This makes the APK larger.

Or configure Sol Mobile and choose **Connect to Sol**. Approve access to your
own devices and select a reachable host running Ares. The APK uses a
random authenticated loopback origin to carry WebView requests over the
selected Sol connection. A failed connection returns
to host selection. Existing local profile data is left in app storage.
Uninstalling can delete that data. Use a signed upgrade.

**Playback in the background:** while a track plays, a foreground media service
(`PlaybackService`) keeps the app alive with the screen off and mirrors the
player into an Android MediaSession. That gives the media notification,
lock-screen and quick-settings controls with cover art, Bluetooth and wired
headphone buttons, and seek from the system. The audio still plays in the
WebView; the page reports its state through a JavaScript bridge and the
session sends button presses back. Pausing lets the notification be swiped
away. Closing the app ends playback. The real
Sol approval, public onion, and physical-device playback need verification.

Use Go from `go.mod`, JDK 21, and Android SDK packages `platforms;android-35`,
`build-tools;35.0.0`, and `ndk;28.2.13676358`. From repo root:

    ANDROID_HOME=/path/to/sdk android/build.sh 0.1.0 build/ares-unsigned.apk

Output ABIs: arm64-v8a and x86_64. Android CI signs only with a disposable test
key and uses an emulator to smoke-test launch. Do not distribute test builds as
upgrades to release builds.

## One-time release setup

First complete the [corresponding source review](../docs/payload.md). The build must verify the reviewed source inputs, offline rebuild and packaged helper. Signing requires the same verified artifacts. Set `ARES_HELPER_SOURCE_READY=0` to hold both jobs.

In GitHub's `android-release` environment, restrict deployments to the selected
branch `master`. The sign/publish job stays skipped until the repository Actions variable
`ARES_ANDROID_RELEASE_ENABLED` is set to `1`. Set it only after the signing
environment is restricted and its keys are configured. Provision a dedicated Ares
PKCS#12 key with alias `ares`, a securely backed up password, and these exact
environment settings:

- Secret `ARES_ANDROID_KEYSTORE_B64`: base64 PKCS#12 keystore.
- Secret `ARES_ANDROID_KEYSTORE_PASSWORD`: keystore and key password.
- Variable `ARES_ANDROID_CERT_SHA256`: lowercase hex signing-certificate digest
  as reported by apksigner, without colons.

Back up the encrypted keystore and its password independently of GitHub.
GitHub secrets cannot be read back. Never commit keys or set them on pull
request jobs. Once configured, use the Signed Android release workflow on
`master` for the initial release; product pushes increment the patch number.
Documentation-only pushes do not start an Android release.

## Desktop

The same release includes native Linux/macOS Sol packages for amd64 and arm64.
With a running Sol and a recent authenticated GitHub CLI, run:

    curl -fsSLO https://raw.githubusercontent.com/apv022/ares/master/install.sh && sh install.sh

The installer verifies a GitHub build attestation pinned to this repository's
master release workflow, installs the package into Sol, and checks the running
Ares UI. It places the CLI at `~/.local/bin/ares`; if that folder isn't already
on PATH, the installer prints the current-shell setup command. The installer
does not change login files or use sudo.
