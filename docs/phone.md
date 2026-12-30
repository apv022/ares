# Phone review

For current setup and navigation, use the [Android guide](../android/README.md) and [listening walkthrough](listening.md). The [current playback review](player-review.md) covers the installed API 35 test APK, system Back gestures and the limits of the audio measurements.

The comparisons below document an earlier layout review. References to “candidate” and “master” in this historical audit refer to the revisions listed here.

## Regression audit

Compared b80d7438ce4c765f7074e8dacf6ee0583ea6d3ab, PR 1 head
b93dea927c46c07c270ba487cac97539046a6519 and merge
22596fbfc87ce0bf46856c41b88f402570a4f647. The PR changed three web
files (107 insertions, 63 deletions). Library retained audio drop and
incoming files. Operator link, torrent and review controls moved to Studio,
with private jobs, paused transfers, polling, visibility and wrapping changes.
Settings text changed too. Navigation, full player and Android activity were
unchanged. The persistent connection control predates that work. An SVG
favicon existed. The candidate adds PNG, ICO, manifest and launcher linkage.

## Reference and method

The visual target is the Current (Spotify-style) design distinguished in
[issue 2346](https://github.com/maxrave-dev/SimpMusic/issues/2346).
Use [SimpMusic Android Fastlane images](https://github.com/maxrave-dev/SimpMusic/tree/01c3d6b9675c25792396a10f398627e09638da3f/fastlane/metadata/android/en-US/images/phoneScreenshots)
1, 2, 5, 10 and 13. The commit pins the reference material. The exact build,
system bars, font scaling and density of those historical images are unknown.
The library promo and a playlist are context only. No direct queue reference
or Claude capture was available. Reference material stays out of app assets.

Ares captures use Chromium touch emulation at 360 × 732 CSS pixels, DPR 3,
default fonts and 24 logical pixels reserved at each end, normalized to the
1080 × 2340 reference. The two earlier builds use the rich demo. The candidate
uses the same fixture via `scripts/demo.sh -rich -listener`. Play Low Tide,
pause around 1.2 seconds, visit Home, Library, search Glass, tap the cover,
then open Lyrics and Up next. The reference music and art differ.
Numbers are logical pixels relative to the full screen, rounded.

| Measure | Official image estimate | Master | Candidate |
|---|---:|---:|---:|
| Cover width | 301 | 324 | 300 |
| Cover top | 173 | 90 | 173 |
| Play diameter | 58 | 76 | 58 |
| Play center Y | 704 | 624 | 698 |
| Seek center Y | 637 | 527 | 636 |
| Lyrics play center Y | 685 | 624 | 681 |
| Mini height | 47 | 62 | 48 |
| Bottom navigation height | 60 | 62 | 60 |
| Track row | 56 | 64 | 56 |

Master Home reached 378 pixels across and clipped the lower navigation.
The candidate fits 360. Remaining differences include the player center,
tool strip, home collections, library organization and typography.
Navigation uses the three available listener destinations. No third-party
discovery feed or subscriber controls were added.

Run `ARES_CHROMIUM=/usr/bin/chromium go test -count=1 -run Browser ./internal/node`.
The listener checks playback, search, queue, bounds and tool isolation at
360 × 732, 320 × 520, 412 × 864 and 732 × 312. The Android shell consumes
system insets once. That audit did not cover a connected WebView, larger system fonts, TalkBack,
hardware buttons, lock screen or physical devices.

## Public link and private listener

On a disposable demo artist, open an existing /t/ link in a fresh profile.
The track page should have one native audio control, no page scripts, no
cookies and no Sol setup. Play, seek to five seconds, and verify playback
advances. Run `ARES_CHROMIUM=/usr/bin/chromium go test -count=1 -run TestAcceptance -v ./e2e`
for the anonymous browser and byte-range checks. A separate Tor Browser
16.0.4 headless check used a fresh test profile, page JavaScript off,
loopback access to the original fixture and no Tor bootstrap. This verifies
browser compatibility only. No live onion service or public catalog was used.

The APK is the private player. Today **This device** runs independently on Android. **My Anchor** uses your own paired Anchor and needs a connection to that device. Neither choice requires pairing with the artist.
