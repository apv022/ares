# Handoff: where Ares stands

Read this first if you are picking Ares up. Keep it current: update it in the same commit as
each finished step. Commit as `apv022 <200345005+apv022@users.noreply.github.com>`, with no AI
co-author or credit line.

## Goal and APV's decisions (newest wins)

- **One cohesive Ares across a person's Sol devices** (laptop, phone, Anchor server): one
  library, same likes, playlists, history and player everywhere. This is the top priority
  ("COHESIVE EXPERIENCE", Dec 23).
- **Only two places music can live:** "My Anchor" (stored on the Anchor, listen from any
  device) or "This device" (stored here, no Sol needed). No listening through a named laptop:
  that option must not appear anywhere, also on phones upgraded from a version that had it.
- **Offload, never delete:** a song leaves a device only through Offload, after the chosen
  device confirms it holds the exact file (Sol's Files offload). Offloaded songs stay listed as
  Online only and play from the other device. Download brings them back.
- Phone-only mode (yt-dlp inside the APK) stays for people with no Sol. yt-dlp is the backbone.
- Ares is listed in Sol's update list like the other Sol apps: the release signs
  `sol-channel.bin` with the secret `ARES_CHANNEL_KEY_B64` (APV makes and stores it; never
  generate, print or commit it). Sol pins Ares's publisher in its `internal/daemon/latest.go`.
- No SimpMusic code, names, logos or artwork (style only). Apache-2.0: no GPL code.
- After this release, in order: playback reliability leftovers, covers and artist pictures,
  roomier player spacing, live search as you type, album/playlist pre-download, smoother motion.

## Branch and release

- Work happens on branch `ci/desktop-qjs`. **Every push to `master` publishes a public release**
  (`.github/workflows/android-release.yml`), so push master only when a release is intended.
  Pushes to `ci/**` run the Android APK checks (`android-ci.yml`) without releasing.
- The published release is v0.1.39, which has none of the sync work below.
- Sol SDK: `github.com/apv022/sol` v0.3.29 (commit 4973a27), Sol's release with offloading.

## Done on the branch, and how it was tested

- Song switching fixes (tapped song plays at once, no old position), covers on every queue row.
- Sync through Sol Drive (`internal/node/librarysync.go`, `historysync.go`): per-device logs in
  `Sol Drive/Ares/.ares/devices/`. Likes, playlists, history, listens, private sessions and the
  player session carry across. A file changed in place is re-hashed and keeps its like.
- My Anchor / This device: Android chooser (`MainActivity.java`), desktop Settings card, the
  Android runtime picks the Anchor by itself; a phone set to a laptop moves to the Anchor, or to
  This device when there is none.
- Offload and Download (`internal/node/offload.go`, dialog in `app.js`). A paused job reads as
  "Waiting for <device>", never as failed.
- Tests: `make check`, `ARES_CHROMIUM=/tmp/chromium go test ./...`, and the real two-device Sol
  tests below, all passing on Sol 4973a27. Android checks (emulator, real Sol daemon as the
  Anchor) pass in CI. Not tested on a physical phone.

## In progress (exact next step)

1. Upgrade path from v0.1.39 so every device ends up with one library without Settings:
   - Under Sol, `Node.Start` now copies a library that isn't in Sol Drive into
     `Sol Drive/Ares/Music` once (`ShareLibrary`, marker file `auto-shared`); a name already
     taken by a different song gets "Title (2)". Nothing is deleted.
   - Next: avoid doubles when two devices saved the same YouTube song as different files (share
     the song's `youtube:<id>` source in the sync log and skip adopting a file whose source is
     already in the library); a Home banner when this device is alone in its Sol ("join your
     other devices in Sol") or its library isn't shared; then an upgrade test (three devices on
     v0.1.39 with different songs, likes, playlists, history, then update).
2. Phone player spacing: the play button touches the time row and the icon row while big gaps
   sit above and below the cover (screenshot from APV, Pixel 9a). Even the gaps.
3. Then: `go test` everything, run the two-device test, push `ci/desktop-qjs`, wait for the
   Android checks, push master (release), confirm the release has the Linux bundles and APK.

## Build, test, release

- Build: `go build ./cmd/ares`. Manifest after action changes: `go run ./cmd/ares manifest > app.json`.
- Checks: `make check` (gofmt, vet, race). UI tests need a headless Chromium:
  `ARES_CHROMIUM=/path/to/chromium go test ./...` (npm `@sparticuz/chromium` provides one).
- Android: `android/` (see `docs/phone.md`); CI builds the APK and runs `android/phone_check.py`
  and `android/paired.py` on an emulator.
- Release: push to `master` (publishes). Assets: `ares.apk`, four desktop bundles, `SHA256SUMS`,
  and `sol-channel.bin` when the channel key secret exists.

## Real two-device Sol test

Build Sol at the version Ares uses (`git clone https://github.com/apv022/sol; git checkout
v0.3.29; GOWORK=off go build -o /tmp/sol ./cmd/sol`) and, for the old-Sol checks, an older one
(e.g. e80b2bf). Needs ffmpeg. Then:

```
ARES_TEST_SOL=/tmp/sol ARES_TEST_OLD_SOL=/tmp/sol-old go test ./e2e -run 'TestSolDevices|TestSolOffloadCancel' -count=1 -timeout 30m -v
```

It joins real Sol daemons as one person's Laptop and Anchor with real Sol Drive sync and checks
sync, offline and back, offload, play from the Anchor, Download, Anchor offline/shut down/power
cut, this device's Sol stopped, cancels at five moments, a song edited mid-offload, Sol cut off
while starting, and an older Sol. It keeps its temp folder (with Sol logs) when it fails.

## Known problems

- `e2e` `TestPairedSol`'s link import needs a staged downloader bundle (`ARES_TEST_BUNDLE`);
  without one it fails at `ares.download`. Unrelated to sync.
- Not verified on a physical phone: My Anchor over mobile data, GrapheneOS.
- Two devices that saved the same YouTube song as different files show it twice (in progress).
