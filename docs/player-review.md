# Ares playback review

This candidate starts at [0.1.60](https://github.com/apv022/ares/commit/1457673943f23e2ac312985a0f4f9c8bcd39f3fc).
It changes the private player and its session. It keeps the existing Sol,
yt-dlp, playback settings, label review, and local file paths. No audio
rewrite, library migration, new provider or runtime dependency is needed.

## Playback checks

A generated four-second, 48 kHz non-musical signal feeds a real Ares folder
scan, playlist and player. An AudioWorklet in the test page records the
renderer output before the muted Chromium sink. The test compares markers
on opposite sides of the join. For FLAC it also checks all 1,024 samples
around the join to within one 16-bit unit. The paired case goes through
the listener and an isolated Sol test peer.

| Playback case | 0.1.60 shift in one run | Candidate shift |
| --- | ---: | ---: |
| Desktop, two FLAC halves | 3,584 samples (74.67 ms) | 0 |
| Paired listener, two FLAC halves | 3,072 (64 ms) | 0 |
| Two ordinary AAC/M4A files with timing information | 6,912 (144 ms) | 0 |
| One AAC encode split into fragmented M4A on a packet boundary | 3,328 (69.33 ms) | 0 |
| One progressive AAC file saved while playing | 0 | 0 |

The gap varied with load on 0.1.60. Its next song waited for the previous
media element to finish. The candidate schedules compatible saved files
on one audio clock. It prepares just the next track in the last 20 seconds
and cancels that work on changes to play order. No guessed silence removal
or destructive trimming is applied. Separately encoding raw fragments
without gapless timing added 1,024 samples of AAC encoder delay in a
separate experiment. That source delay remains.

The scheduled path requires a saved local file available on the serving
host, a queue at selection, normal speed, gapless on and crossfade off.
It is bounded to two mono/stereo buffers, files up to 32 MiB and durations
up to 330 seconds (120 on browsers reporting 2 GiB of memory or less).
A slow initial fetch or decode gets a 550 ms budget. Longer, unsupported
or late sources, downloads in progress, and queues first added to an
already playing single use ordinary media playback. Those joins can gap.

A healthy progressive response already played through the save on 0.1.60.
Separate pause and seek, interrupted-response and slow-response cases
failed. The player now keeps the healthy response, remembers the last
seek and pause intent, and resumes a failed or stalled stream from the
saved copy. A forced disconnect around 5.2 seconds had a 715 ms pause
with the first recovery timer. Once the file is saved and playback has
started, Ares now switches on buffer exhaustion. One measured rerun had
96 ms of silence and no subsequent drift. Waiting for missing bytes can
take longer. A separate test returns HTTP 503, recovers, skips during
retry and bounds persistent errors to three attempts. Another holds
a whole-file fetch open, checks cancellation and fallback, then turns
gapless off during a scheduled track and verifies the playhead.

### Cold extractor startup

The second emulator run reached a playing media session 51 seconds
after the tap but missed the progressive source. A 25-second server
timeout looked just like a song that had already finished saving.
With the local extractor held for 28 seconds, that version started the
saved copy at 32.3 seconds. The candidate checked the same job twice
and played the partial response at 28.4 seconds while the library was
still empty. Only one save ran. Each check still returns within the
paired listener's response-header timeout. Skipping stops the checks.

## Queue and navigation checks

- Start a playlist, enable shuffle, then choose Radio twice on the same
  seed with the first response delayed. The current position survives.
  Up next clears immediately. Only the newest mix appears.
- Add two songs, then use Play next. The new entry goes first, followed
  by those two songs in order, then the automatic picks.
- Choose Start radio on a different track while an old save is outstanding.
  The new seed plays first. An old response, a shuffle restore, a late
  autosave or a stale handoff cannot restore the prior queue. Reopen to
  verify the paused session. Only resolved tracks are persistable.
  Radio can refill a restored empty station on resume.
- Scroll down from the artwork or press Page Down. Switch between lyrics
  and Up next and try pause and next there. Escape or Android Back returns
  to the player first. The artist link and Go to album dismiss the overlay.
  A slow swipe of only 212 pixels on an 864-pixel screen originally
  snapped back to the cover. The browser test checks that the return
  control ends in the top third and an actual lyric line is visible.
- The browser tests exercise the listener, hotkeys, touch, seeking, repeat,
  shuffle, previous, clearing scheduled audio, lyrics, and existing label
  correction. Layout checks include 320 × 640, 732 × 312 landscape,
  780 × 780, 1024 × 768 with the queue docked, a resize to 780 pixels
  with that queue still open, and 1728 × 960.
- The installed Linux test uses two disposable Sol processes with the
  pinned Sol version. Long Road moved from This device at 22.8 s to My
  Anchor at 22.9 s, then back at 25.7 to 25.8 s in one run. The queued song
  survived. A like synchronized, the laptop kept playing when the Anchor
  stopped, and it switched again after reconnecting.

## Reproduce locally

Use a clean checkout, Go from go.mod, Chromium, FFmpeg and a test Sol
binary. The tests use generated sound, redistributable files and local
service fixtures. The names in the index screenshots are test metadata.
Run the PCM check separately from race builds to avoid CPU starvation.
For `ARES_TEST_SOL`, build the Sol version pinned in go.mod from its
`./cmd/sol` directory. The installed tests create their own homes.

```sh
env -u ARES_CHROMIUM make check
sh scripts/test-install.sh
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./internal/phone ./internal/listener
export ARES_CHROMIUM=/usr/bin/chromium
export ARES_SHOTS="$(mktemp -d)"
go test -count=1 -v -run '^TestRenderedContinuity$' ./internal/node
go test -count=1 -v -run '^Test(StagedTransport|MediaReconnect|SavedTransport|SavedQueueFallback|SongsInBrowser|RadioReplacesQueue|RadioQueueSyncOrder|StreamingInBrowser|SwitchSongsMidPlayback|RadioButton|TapToSoundThroughMyAnchor|TappedSongStartsWhenPausedBeforeItPlays)$' ./internal/node
go test -count=1 -v -run '^Test(PlayerSurfaces|ResponsivePlayer|PlayerNavigation|ListenerFlowsInBrowser|PhoneListenerInBrowser|PairedLabelReviewInBrowser|FullPlayerLyricLineShowsInFull|KaraokeLyricsInBrowser|OpeningFullPlayerKeepsPosition|PlayerFillsPhoneScreen|IndexSearchPlayAndPagesInBrowser|FollowAndDiscographyInBrowser|SwipeToPlayNext|FingerTapPlaysSongRowsInBrowser)$' ./internal/node
ARES_TEST_SOL=/absolute/path/to/sol go test -count=1 -v -run '^Test(DesktopMyAnchor|SwitchMidSong)$' ./e2e
```

The first emulator run timed out waiting for a nonzero position.
The media bridge now separates buffering from playing, reports the
first advancing playhead and refreshes it after recovery. The native
gate requires a playing media session with the requested title and a
positive position. The third run played during download and replayed
after a restart, then exposed a swipe that snapped back. The test now
requires both a visible timed marker from the local fixture and a
return control near the top, then checks Back, radio and a system skip.

The fourth run passed those actions, but the saved Android screens
showed repeated parts of the queue. A separate paint layer now isolates
the second page while it is visible. The native test also checks the
two queue images for text repeated exactly one 512-pixel tile away.
It detected 126 repeated scanlines before Radio and 16 afterwards on
those two original screenshots. The same screens in desktop Chromium
with software GPU rendering had zero. To check an extracted CI artifact
locally, run `go run android/test/queue_pixels.go acceptance/phone-{queue,radio}.png`
from the checkout, adjusting the paths to the two files as needed.

The Android APK checks workflow builds a test APK with disposable keys.
Its API 35 emulator uses the app's own WebView, yt-dlp and media session,
and exercises both This device and paired mode. Inspect the specific
head's run and its `android-review-<sha>` artifact for native results.
Chromium PCM measurements do not establish Android speaker, Bluetooth,
lock-screen, TalkBack or OEM background behavior. A physical-device check
should play a known split continuous signal, lock through the join, then
unlock and start radio on a different song with a populated queue.

## Screenshots

These are scaled captures of the actual app using disposable data.
Some fixture covers load at different points in the two runs.

### Radio and Go to album

The candidate shows three station picks after replacing seven queued
tracks. Go to album opens Night Drive and puts focus on its heading.

![New station and visible album destination](player-review/radio.webp)

For the next three phone comparisons, 0.1.60 is above and the candidate below.

### Player, queue and lyrics at 412 × 864

![Cover, queue and lyrics before and after](player-review/phone.webp)

### Home, Library, albums and playlists at 412 × 864

![Phone library and browsing before and after](player-review/library.webp)

### Search, artist, album and discography at 390 × 844

![Phone search and catalog before and after](player-review/search.webp)

### Desktop at 1440 × 900

0.1.60 is on the left and the candidate on the right. The rows show
Library, Now Playing, Up next and lyrics.

![Desktop library and player before and after](player-review/desktop.webp)
