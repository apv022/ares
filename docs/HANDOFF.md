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
- **Search (Dec 23, replaces the Dec 21 "every search asks YouTube Music"):** search must find
  songs that aren't in the library, from a static index searched on the device, so Ares isn't
  asking Google all the time. yt-dlp stays how songs play for now, and must be replaceable by
  peer sources later. This comes right after the one-library release, ahead of the list below.
  Today: suggestions while typing (`renderSuggest` in `app.js`) come only from the library and
  past searches; pressing search asks MusicBrainz and YouTube Music live (`YTSearch`).
  Started on branch `search-index` (not released):
  - Done: a prebuilt index (`music-seed.json.gz` in the Ares data folder, the same JSON shape
    as `music-index.json`) is loaded read only and searched with what the device has seen
    (`mbindex.go`: `loadSeed`, `allSongsLocked`; a played seed song is copied into the device's
    own index). Suggestions while typing (`suggestFromIndex` in `app.js`) ask `ares.index_search`
    with `live:false`, so nothing leaves the device; a tap plays the song. Tests:
    `TestSeedSearchOffline`, `TestSeedSuggestionsInBrowser` (no request reaches the services).
  - Done: `cmd/aresseed` builds the seed from MusicBrainz's canonical recordings CSV (columns
    found by name; CC0) plus an optional popularity CSV (recording_mbid and a listen count),
    keeping the most played songs (`-songs 200000`). Tested on sample rows only: the column
    names are from MetaBrainz's documentation and need checking against a real dump.
  - Done: search looks only at seed songs sharing the first three letters of each query word
    (`indexSeedLocked`, `seedCandidatesLocked`). Measured with `ARES_SEED_BENCH=200000 go test
    -run TestSeedScale ./internal/node` on the cloud machine (made-up titles): 5.3 MB file,
    1.1 s to load, slowest search 0.12 s. Not measured on a phone yet.
  - Done: `seedfetch.go` downloads `ares-music-index.json.gz` from the latest release about a
    minute after start and checks it monthly; it must be listed in the release's SHA256SUMS
    and match, or nothing changes (`TestFetchSeed`). Redirects only to GitHub's file hosts.
  - Done: a "Search online for …" row under the suggestions runs the full search (MusicBrainz
    and YouTube) for what the index lacks.
  - **Blocked on APV:** building the real file needs MetaBrainz's dump site
    (data.metabrainz.org), which this cloud session can't reach. Either APV allows that host
    for the session, or approves a release workflow job that downloads the dumps on GitHub and
    attaches `ares-music-index.json.gz` to each release (several GB of download per build).
  - Done: "find audio for this song" is the `audioSource` interface (`audiosource.go`: Name,
    Find, Save). `PlayIndexSong` asks the sources in order; yt-dlp (`youtubeSource`) is the only
    one today. A peer source is a new type in that list. Test: `TestAudioSources`.
  - Next after the data question: build the real file, check the column names, measure size and
    search speed on the Android emulator, add the release job; share which video matched which
    song across devices (the `source` events hold the hash and source; the index song's Video
    could be filled from them).
  Original design:
  - a prebuilt index file (MusicBrainz core data is CC0; check ListenBrainz popularity data and
    its licence for picking and ranking songs), shipped as a separate download and searched on
    the device while typing with no network; size it by measuring on a phone;
  - ask YouTube only when the index has no good match and the person presses search, or when a
    song is played; remember which video matched which song and share that through the synced
    library (the `source` events in `librarysync.go` are the start), so each song is looked up once;
  - put "find audio for this song" behind one small interface with yt-dlp as one source, so a
    peer source can be added without touching search or the player;
  - anything missing from the index stays findable through a clear "Search YouTube" row.
  Test: a song not in the library shows while typing with the network off, nothing reaches
  Google while typing, and pressing play finds the right song.
- **Peers over Nostr (Dec 23):** Sol owns the Nostr connection, Ares decides what to publish;
  audio goes directly between people over Sol; plan and open questions in `TASKS.md`
  ("Peers over Nostr"). Ranked after the search index.
- After this release, the search work and Nostr, in order: covers and artist pictures,
  roomier player spacing, live search as you type, album/playlist pre-download, smoother motion.

## Branch and release

- Work happens on branch `ci/desktop-qjs`. **Every push to `master` publishes a public release**
  (`.github/workflows/android-release.yml`), so push master only when a release is intended.
  Pushes to `ci/**` run the Android APK checks (`android-ci.yml`) without releasing.
- Search index work is on branch `search-index`, from `ci/desktop-qjs` after 0.1.40.
- The published release is v0.1.40 (Dec 23, master 039bed0), with everything below. It has no
  `sol-channel.bin` yet (no channel key secret), so Sol's update list doesn't offer it; install
  by hand. The "Real services" workflow fails on every push because YouTube answers GitHub's
  runners with "Sign in to confirm you're not a bot" and MusicBrainz says it is busy
  (shared data-center addresses). It isn't an Ares fault, but MusicBrainz's limit can reach
  real users who search a lot, which the on-device index avoids.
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

## Playback must be right in this release (APV, Dec 23, on v0.1.39)

APV's cases, to prove before pushing master and to keep in the suite (with a deliberately slow source):
1. Three minutes into a song, tap a song never played or saved: the old one stops at once, the bar
   shows 0:00 and a loading state, the new one starts from 0:00 as soon as enough arrived. The old
   position never shows, also after a slow start, an error and retry, or a session restored or
   synced from another device.
2. Going back a track and forward again is never what makes a song start.
3. Tapping several new songs quickly plays only the last, from zero; earlier downloads can't take over.
4. The same from search, radio, the queue, an album and next/previous, in This device and My Anchor,
   with the screen off and from the lock screen.
5. Seeking past the downloaded part waits then plays there; a dropped connection resumes; the saved
   file ends up complete. If the next queued song is unsaved, fetch it before the current one ends.
State: the switching fix is on the branch (commit e7beb3e: a tapped song no longer waits behind a
prefetch, the old position is cleared, a song still downloading can be switched away from);
`internal/node/switch_browser_test.go` covers case 1 and 3 in a headless browser (tap to sound about
0.5 s with a slowed stream). Not yet covered: error and retry, synced session, lock screen, My Anchor.

## In progress (exact next step)

1. Upgrade path from v0.1.39 so every device ends up with one library without Settings:
   - Under Sol, `Node.Start` now copies a library that isn't in Sol Drive into
     `Sol Drive/Ares/Music` once (`ShareLibrary`, marker file `auto-shared`); a name already
     taken by a different song gets "Title (2)". Nothing is deleted.
   - Done: the same YouTube song saved on two devices as different files shows once (each
     device shares a `source` event per saved YouTube song; a file whose source is already in
     the library isn't adopted again). Home shows a notice with a one-tap "Share this library"
     when the library isn't in Sol Drive, and says so when the device is alone in its Sol.
   - Done: `e2e` `TestUpgradeFromOldAres` (needs `ARES_TEST_OLD_ARES`, a v0.1.39 bundle folder:
     `git worktree add /tmp/ares-old v0.1.39`, build `./cmd/ares` with
     `-ldflags "-X main.fixtureMode=test"` and copy `app.json` and `icon.svg` beside it): three
     Sol devices on v0.1.39 with their own songs, likes, playlists, plays, one library outside Sol
     Drive and one file on two devices; after the update every device shows the same four songs
     once each, all likes, plays and playlists. It found and fixed two scans at once adding the
     same file twice (`SyncLibrary` and `AdoptLibraryFolder` now run one at a time).
   - A phone upgraded from listening through a laptop: by code, the saved laptop setting is
     dropped at start and only My Anchor / This device are offered; not run on a device.
2. Playback cases above: done in the browser test (`TestSwitchSongsMidPlayback`: tap mid-song,
   slow start that then plays by itself, rapid taps, failed download then retry, after a restored
   session). `android/paired.py` now switches songs mid-playback in My Anchor and fails if the new
   song starts past 15 s. Lock screen and My Anchor beyond that: after the release.
3. Phone player spacing: done (`app.css`, end of file; checked at 412 x 923 with
   `ARES_SHOTS=dir go test -run TestPlayerShot ./internal/node`: even gaps, nothing touches).
4. Then: `go test` everything, run the two-device test, push `ci/desktop-qjs`, wait for the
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
