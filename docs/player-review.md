# Ares playback review

This candidate starts at [0.1.60](https://github.com/apv022/ares/commit/1457673943f23e2ac312985a0f4f9c8bcd39f3fc).
It changes the private player and its session. It keeps the existing Sol,
yt-dlp, playback settings, label review, and local file paths. No audio
rewrite, library migration, new provider or runtime dependency is needed.

## Verified application revision

[`346dc5b`](https://github.com/apv022/ares/commit/346dc5b15057e51fda2f9f4dac53d8bdff887594) passed the [host and installed APK checks](https://github.com/apv022/ares/actions/runs/52680688704). The [listening guide](listening.md) illustrates that revision with an original library. The timings below use dedicated measurement fixtures instead of the gallery tracks.

- Linux Chromium 156 passed 44 selected browser and integration checks. All seven continuity cases measured zero added samples at 48 kHz, including the healthy progressive save. A separate three-minute paired AAC test also joined without added samples.
- In four forced interruptions of a progressive stream, the saved file was available when the buffer ran out. Silence lasted 45.4–194.7 ms. The later markers showed no further drift. An interrupted stream can still produce an audible pause.
- On the API 35 emulator the paired playhead advanced with half of the first file still to arrive. On replay it advanced after 1.05 s, with 396,602 encrypted bytes transferred for a 1,440,044-byte WAV. The phone reconnected after the Anchor restarted. With the test origin disabled, the unheard second track advanced from 160 to 3,260 ms. There were no copies in either phone folder before the separate offline confirmation.
- Four emulator frames passed the repeated-text check. The four-second crossfade showed two advancing WebView players with changing gains. The emulator had no audio sink. The Drive sender completed before the emulator could interrupt it on this run. The separate host test covers stopping midway.

### First nonzero audio on a local paired connection

| Path | Trials | Median | Range |
| --- | ---: | ---: | ---: |
| Saved M4A (AAC), cold | 3 | 105 ms | 72–128 ms |
| Saved FLAC, cold | 3 | 67 ms | 63–123 ms |
| First progressive play | 3 | 205 ms | 120–208 ms |
| Saved replays from Search | 9 | 72 ms | 37–119 ms |

For example, one M4A tap issued a request at 10 ms, received the response at 18 ms, decoded opening audio between 58 and 81 ms and produced nonzero PCM at 105 ms. The server held the rest after 96 KiB. These are synthetic loopback measurements before the hardware sink. The first-play source is controlled and does not measure a live extractor. They cannot establish start times on a real phone.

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
The clock covers the current track and one queued track. Local files
are limited to mono or stereo, 32 MiB and 330 seconds (120 seconds on
browsers reporting 2 GiB of memory or less). My Anchor uses tighter
limits of 6 MiB and 240 seconds for AAC LC in MP4, or 2 MiB and
30 seconds for FLAC and WAV. The low-memory limit still applies.

The same AAC joins were measured through My Anchor. On `c4c9a57` the
range player started promptly but added 24 ms for the ordinary M4A
and 120 ms for the fragmented file. Both paired joins now measured
zero extra samples. The player decodes opening frames as they arrive
and schedules additional audio at the same sample on the same clock,
excluding the truncated decoder tail. An early version waited for the
next network read to check for more frames. A paced test exposed a
68 ms dropout when the additional bytes had already arrived. The
playback timer now checks those bytes too.

A fast transfer can finish before the browser has decoded the opening
audio. On `f5d7c5a` this discarded an already playable buffer. One
three-minute paired run under load measured a 56 ms gap. Delaying the
full decode reproduced a 64 ms gap. The player now decodes at most
192 KiB for its first attempt and keeps that audio available until the
full PCM is ready. Both the delayed-decode test and an uninterrupted
three-minute paired AAC run then measured zero added samples at the join.

A 550 ms local or 1.6 s remote opening timeout switches to the ordinary
media player. If all bytes have arrived, the decoder gets up to 1.2 s
more before restarting. Large or unsupported files, downloads in
progress, resumed remote positions and queues added after a single
track starts also use that player. A seek outside the current buffer
can reopen the source by range. These fallback joins can gap. The
tests do not establish gapless output for every codec or network.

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

### Crossfade

The previous transition opened a new request for the *outgoing* song.
Refusing that second request while the original stream was healthy
reproduced the missing tail. With a one-second fade the meter found no
overlap and 820 ms below the expected level. Delaying the incoming file
during a three-second fade left 2.14 seconds below that level.

The candidate keeps the outgoing element playing. Only start the ramp
when the incoming decoder has buffered the overlap and its play promise
has resolved. The media playhead drives complementary gains. Seeking,
skipping, pause, and queue replacement cancel stale preparation. Late
sources get the ordinary transition at the end of the outgoing track.

Two original eight-second FLAC tones, 400 and 1,100 Hz at 28,000 of
32,768 peak, go through the app. Projection onto each frequency in
20 ms blocks measures the time both exceed 4% of their original
amplitude. This excludes the ends of a linear fade.

| Setting | Measured overlap above 4% | Low-level time | Original requests |
| --- | ---: | ---: | ---: |
| 1 second | 0.92 s | 0 | 1 |
| 3 seconds | 2.76 s | 0 | 1 |
| 3 seconds, next source held back | 0 | 0 before the end | 1 |

One run peaked at 28,001. The player promoted the new track near
its own zero at the start of the overlap. A late source left the
old track at full level through second eight. The Android test
checks advancing playheads and both gain settings. The emulator uses
`-no-audio`, so only Chromium supplies rendered-audio evidence.

### Saved starts, first play and album destination

The paired fixture uses the authenticated listener with a private
Sol test sibling. It withholds the rest of the current file until the
AudioWorklet sees output. On review commit `2d439a3` the scheduled
decoder requested the start twice, once as a full fetch and again
as a media element after a 550 ms timeout. M4A took 623 ms to render
and a short FLAC took 605 ms. Both now start during the first response.
The table records an earlier local run on `c4c9a57`, before the
paired AAC scheduling change. Times are milliseconds since the UI action.
Network timings come from Resource Timing and the first nonzero output
comes from the worklet. Event delivery can reorder adjacent marks.

| Case | Request | Response | Decoded data event | First PCM | Bytes at first output |
| --- | ---: | ---: | ---: | ---: | --- |
| Saved 60 s M4A | 46 | 47 | 94 | 129 | 98,304 of 1,455,429 |
| Saved 8 s FLAC | 5 | 6 | Web Audio | 58 | 98,304 of 612,813 |
| Progressive M4A | 143 | 145 | 188 | 196 | First half only |
| First saved replay | 33 | 46 | 91 | 95 | Normal response |
| Two warm replays | Reused | Reused | 85, 68 | 88, 72 | Existing transient buffer |

The current M4A test keeps every response starting at byte zero
gated at 96 KiB. Seeking to second 47 reopened the header and used
a nonzero range with only 196,608 bytes transferred from the start.
The initial play used one request. A separate run holds back the
decoder result even after network delivery has finished and requires
the opening PCM to keep playing without a second request.
The FLAC test compares decoded samples across the prefix boundary.
A separate 180-second AAC test delays the first response by 725 ms,
holds it at 96 KiB, then paces delivery. The player started with 98,304
of 4,363,233 bytes. The markers at 0.5 and 5 seconds showed zero shift
as the buffer grew, without reopening the request. For a single track,
cutting the response at 96 KiB after sound started triggered byte-range
recovery with zero measured shift in the same window. Longer outages
can exhaust the buffer.
The Search row previously repeated readiness calls on all three replays.
The same test now observes one acquisition, one readiness call, one
progressive response, no replay preparation or library wait, one file
on the Anchor and none on the listener. The Anchor serves a matching
library file directly without rebuilding the full library per seek.
Settings identifies the serving node. A saved play ignores historical
extractor times. These controlled timings do not predict Pixel latency
or explain a particular 40-second outlier on a real network.

Save album names the selected node. In the two-node browser test, both
songs save on My Anchor. Reopening the album still shows Saved on My
Anchor. Switching to This device through Settings changes the destination.
The unrelated local file survives. The Android bridge blocks automatic
Drive copy-down while on My Anchor. An explicit Download to this phone
and native confirmation use the selected sibling's read-only library
and owned-file routes, verify size, content hash and type, and publish
only complete files. Switching nodes cancels the transfer. Retry skips
matching files, even after a rename. The confirmation covers audio only.
Switch to This device for offline playback. Existing This device Drive
sync remains available when configured.

The persistence check saves two tracks without playing either. It closes
the first browser and Ares node, turns off the synthetic album service
and extractor, and reopens the existing library. It verifies both original
files byte for byte, including stable paths, hashes and IDs. A fresh
listener renders the second track through its owned-file route. With
Autoplay on, an unsuccessful, metadata-only radio lookup can still happen.
The fixture rejects audio acquisition. The separate Android test restarts
the installed Sol and Ares processes and the test app, then checks for
copies in both the phone library and the phone’s Sol Drive before and
after playback. Only then does it test confirmation of an offline copy.

On one API 35 restart Sol was already serving the album but the phone
still marked the peer offline. Ares stayed on the source picker. Android
now checks the selected Anchor again for up to four seconds only if Sol
reports it offline at connection time. An online Anchor has no added wait.
The check stops if the selection changes. A longer outage still offers
the existing manual retry. The emulator records whether it needed that tap.

### Cold extractor startup

The second emulator run reached a playing media session 51 seconds
after the tap but missed the progressive source. A 25-second server
timeout looked just like a song that had already finished saving.
With the local extractor held for 28 seconds, that version started the
saved copy at 32.3 seconds. The candidate checked the same job twice
and played the partial response at 28.4 seconds while the library was
still empty. Only one save ran. Each check still returns within the
paired listener's response-header timeout. Skipping stops the checks.

In the cancellation fixture a helper's child still held a log pipe open
after cancellation. The background slot stayed occupied for two seconds.
Preparation now waits at most 350 ms for inherited pipes after process
exit or cancellation. The download deadline and foreground jobs are
unchanged. Including the fixture’s 500 ms setup, three cancellation tests
took 0.93–0.96 s, down from 2.57–2.60 s. Tapping the song being prepared
still joined its existing lookup in all three runs.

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
- Dismiss and immediately reopen Now Playing. On a 390 × 844 touch
  viewport, Chromium once reopened it 844 pixels below the screen.
  Reopening as soon as the dialog loses its open attribute reproduced
  the race with its queued close event. Reset the slide on entry and
  cancel any old dismissal timer. The test also closes the dialog
  during the animation and checks that the reopened player stays visible.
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

### Android navigation references

[Android navigation principles](https://developer.android.com/guide/navigation/principles),
[gesture navigation](https://developer.android.com/develop/ui/views/touch-and-input/gestures/gesturenav)
and [predictive Back](https://developer.android.com/guide/navigation/custom-back/predictive-back-gesture)
inform the edge insets and conditional API 33+ callback. A committed
gesture closes the most recent menu or dialog, leaves the queue or
lyrics panel, minimizes the player, then retraces page history.
On API 35, an outside touch-down closed the menu before Android claimed
the swipe. The Back callback then left the queue too. Touch dismissal
now waits for a completed tap. Desktop pointer dismissal is unchanged.
On the same emulator, navigating to a saved artist focused the editable
filter. One Back gesture left that filter on screen. The selected Library
tab now receives focus, so opening the artist never requests the keyboard.
The gesture test checks the original album list position after both
album and artist navigation.
The system owns root Back. In-page WebView transitions have no
interactive predictive preview. Earlier Android versions use the
activity callback. Page, filter and scroll state stay in memory.

Spotify's public [Now Playing](https://support.spotify.com/us/article/now-playing/),
[lyrics](https://support.spotify.com/us/article/lyrics/) and
[queue](https://support.spotify.com/us/article/play-queue/) guides
show a compact player above navigation, an upward gesture to lyrics and
a queue action in the player. A [public support discussion](https://community.spotify.com/forum/en/discussion/5168660/how-to-play-the-rest-of-the-album)
describes browsing the album without restarting playback. Community
[reports on downward swipes](https://community.spotify.com/forum/en/discussion/5648062/android-swipe-down-current-playing-song-view-instead-of-tapping-the-arrow)
vary by version. This is a comparison to public guidance, with no
direct Spotify app test or claim about its current system Back stack.
Ares keeps its own controls, layout and album and artist destinations.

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
go test -count=1 -v -run '^Test(RenderedContinuity|RenderedCrossfade|SavedAnchorStreaming|AnchorFirstAndReplay)$' ./internal/node
go test -count=1 -v -run '^Test(StagedTransport|MediaReconnect|SavedTransport|SavedQueueFallback|SongsInBrowser|RadioReplacesQueue|RadioQueueSyncOrder|StreamingInBrowser|SwitchSongsMidPlayback|RadioButton|TapToSoundThroughMyAnchor|TappedSongStartsWhenPausedBeforeItPlays)$' ./internal/node
go test -count=1 -v -run '^Test(BackStackInBrowser|SaveAlbumDestinationInBrowser|SaveAlbumAfterRestartInBrowser|OfflineAlbumCopy|PlayerSurfaces|ResponsivePlayer|PlayerNavigation|ListenerFlowsInBrowser|PhoneListenerInBrowser|PairedLabelReviewInBrowser|FullPlayerLyricLineShowsInFull|KaraokeLyricsInBrowser|OpeningFullPlayerKeepsPosition|PlayerFillsPhoneScreen|IndexSearchPlayAndPagesInBrowser|FollowAndDiscographyInBrowser|SwipeToPlayNext|FingerTapPlaysSongRowsInBrowser)$' ./internal/node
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

The fourth run passed the controls, skip, restart and pairing tests, but
the screenshots showed repeated parts of the queue. A separate paint layer
isolates the second page while visible. On `c49583c`, two queue frames
passed the original check, yet “Audio details” also appeared above the
open menu, 1,020 pixels from the real item. Give the menu its own paint
layer too. The revised check compares bright text in both directions,
one and two tiles away, accounting for edge overlap. It rejects the old
queue frames with 206 and 45 matching scanlines, and the faulty menu
with 30. It found zero in all four corrected frames. To check the
four actual CI images locally from the checkout, run
`go run android/test/queue_pixels.go acceptance/phone-{queue,radio,menu,back-queue}.png`,
adjusting the paths to the extracted artifact.

The Android APK checks workflow builds a test APK with disposable keys.
Its API 35 emulator uses the app's own WebView, yt-dlp and media session,
and exercises both This device and paired mode. The Settings check
selects four seconds and checks the actual WebView ramp window and
advancing playhead. An earlier assertion only checked a read-only
value that was visible in the capture but missing from the list of
enabled Android controls. The [tested run](https://github.com/apv022/ares/actions/runs/52680688704) produced `android-review-346dc5b15057e51fda2f9f4dac53d8bdff887594`. The workflow retains its artifacts for 14 days.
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
