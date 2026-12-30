# Ares for Android

Install the official `ares.apk` from [Releases](https://github.com/apv022/ares/releases/latest). Upgrade a signed app in place. Uninstalling can erase its library. A CI test APK uses a disposable certificate and belongs on a disposable emulator.

## First launch

**Where your music lives** offers two choices. You can switch later in **Settings**.

- **This device** runs the Ares node and yt-dlp inside the app. It saves to the phone’s library. No Sol host is required. To share that library, go to **Settings → Sol Drive folder → Choose folder** and grant access to the Sol Drive folder. This enables folder sync in both directions.
- **My Anchor** requires Sol Mobile paired with your own Sol network and Ares running on the Anchor. Approve the connection in Sol Mobile. The WebView uses a random authenticated loopback origin to reach the Anchor over Sol. If the Anchor is offline, retry when it returns or select **This device** for music already on the phone.

When moving from This device to My Anchor, the optional **Bring this phone’s music?** prompt concerns files already on the phone. **Switch without them** skips that transfer. With Drive configured, the phone can send existing music and listening state to Drive in the background.

## Play, save and listen offline

On the review branch, **Save album to My Anchor** stores files there. Playing a saved song streams its existing file with temporary buffers. An initial play can begin while the Anchor is saving the file. For an offline copy, wait for **Saved on My Anchor**, choose **Download to this phone**, then **Download** in the Android dialog. Wait for **Available offline on this phone** and switch to **This device**. Cancel leaves the album on the Anchor.

See the [illustrated guide](../docs/listening.md) for album states, gestures and playback settings. The new [startup breakdown](../docs/listening.md#read-startup-times) is on the review branch. Existing signed installations keep their current behavior.

## Background playback and Back

The WebView plays the audio. A foreground service connects the player to Android’s MediaSession for the notification, lock screen, seeking and media buttons. Tap the mini player to expand. Swipe up from the cover to reach lyrics. Android Back closes the top layer, then returns through previous pages. At the root, Android handles Back. Closing the app ends playback.

The [API 35 emulator run](https://github.com/apv022/ares/actions/runs/52680688704) exercised the test app, system edge gestures, screen-off playback state, system transport controls and a separate Sol peer. It ran with audio output disabled. Physical audio, Bluetooth, TalkBack, long background sessions and the real Sol Mobile approval dialog still need device checks. WebView page transitions do not offer an interactive predictive Back preview.

## Build for development

The APK bundles CPython 3.13 for Android and yt-dlp 2026.12.12. [Licenses](licenses/README.md) lists the components. `android/python.sh` verifies the pinned inputs and builds the launcher.

To match the CI and release builds, first run `scripts/stage-audio-helper.sh` on Linux x86_64. The APK build uses that isolated CPython to precompile shared helper modules from the verified sources. It checks the Android interpreter’s bytecode version, keeps the sources in the ZIP and includes hash-checked bytecode. A standalone APK build without the staged compiler still uses the source modules. This cache holds code only and makes no runtime network requests.

Use Go from `go.mod`, JDK 21, and Android SDK packages `platforms;android-35`,
`build-tools;35.0.0`, and `ndk;28.2.13676358`. From repo root:

    ANDROID_HOME=/path/to/sdk android/build.sh 0.1.0 build/ares-unsigned.apk

This builds arm64-v8a and x86_64. The Android checks workflow installs a test-signed APK on a fresh emulator. The checks exercise local playback through the bundled yt-dlp against a local fixture, then paired playback with an isolated test Anchor.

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

Follow [Install a release](../README.md#install-a-release) for the Sol desktop package. The installer checks the release digest and uses Sol’s signed bootstrap for the app. The standalone CLI’s self-update has [separate verification requirements](../README.md#update-the-standalone-cli).
