# Ares tasks

## Upgrade and Android media controls

The v0.1.62 upgrade reproducer failed on restored labels and missing plain copies before the fix. Linux headless Chromium passed the local and paired fixture tests for a restored station, provider outage, seek and reload. Run `go test ./internal/node -count=1 -run 'TestUpgrade|TestMovement|TestListenerFlowsInBrowser'` with ARES_CHROMIUM set. Android CI restores a disposable split-label session and uses the system MediaController while asleep. Inspect phone-lock-heart.png for system placement. Check the workflow for the exact commit before claiming emulator success. No physical Pixel, personal library, live lyrics or commercial recordings were tested.

## Combined playback release checks

Run `ARES_CHROMIUM=/path/to/chromium go test -count=1 -v ./internal/node -run 'Test(IntegratedDelayedHistory|ToolbarPositions|Movement|LocalProgressiveStartInBrowser|AnchorFirstAndReplay|ListenerFlowsInBrowser)'` after staging the Linux helper. Check for skips. The delayed history test holds A until B plays, checks B then A, replays A and reopens the library. Unheard C stays out of History. Repeat on the local node and My Anchor. Check the full player at four sizes, including keyboard navigation.

The Android job uses generated audio and checks MediaSession progress, restart history and saved replay. Use the Actions results for the specific commit. Speaker output, a physical Pixel and live music providers remain unverified.

## Library playback history

- The Library button opens History. Saved and Downloads remain separate. Only advancing playback contributes a play. A stream waits for its saved ID and reports the delay so a late save can’t move above a newer play or undo an erase. Existing history is retained.
- Headless Chromium checks passed for local and paired Radio → Next → Library, replay order, a progressive local stream, first Anchor play and replay, and an unheard album saved on the Anchor before restart. The delayed stream test reopens the host data and verifies order after restart. Android CI checks the played row before and after force-stop. No personal library or hardware used.

## Radio movement labels and lyric retry

- On d5ba63c a split downloader sidecar with no album artist reproduced both reversed credits and both LRCLIB misses. See [listening guide](docs/listening.md) for upgrade behavior.
- Run `ARES_CHROMIUM=/path/to/chromium go test -v ./internal/node -run TestMovement`. Synthetic 526 s and 602 s saves and tagged M4A checks passed. Local and paired headless Chromium Radio → Next advanced the active line on both old saves. The provider and media are fixtures. No private phone data or real recordings were used.
- Local `make check` reached race tests. Both e2e process tests require Unix sockets unavailable here. See branch CI for host and Android checks. The emulator fixture uses Circuit One with a movement suffix and checks its canonical media-session title. Physical hardware and actual provider availability remain unverified.

## This device startup review, Dec 30, 2026

- [Final host and API 35 checks](https://github.com/apv022/ares/actions/runs/52696531175)
  passed on `e570b515128a0803cb48b1c373e28ea6a892337f`. The phone
  advanced before the server released the last 35,998 bytes. Restart
  and saved replay made no new media requests. Verified the test APK
  digest and the cached modules. [Android timing capture](docs/listening/start-android.png).
  Android Drive interruption was too fast to inject. The host covered it.
  Physical Pixel timing, speaker output and real-network costs remain open.
- Application `e570b51` passed all 21 selected Go and headless Chromium
  checks with 18 subtests and no skips. The interrupted stream recovered
  with 75 ms of silence and no further drift. Linux Chromium rendered
  the held AAC signal at 9.32 s, then replayed the saved file in 246 ms.
  A separate check compared identical audio with front and end MP4 indexes.
  See the [report and exact test selection](docs/local-start.md).
- Reproduced a startup pause during the save transition. The player
  discarded its scheduled retry when the pending row was replaced,
  even with the same audio source. The retry now follows the same tap.
  `TestTappedSongStartsWhenPausedBeforeItPlays` and
  `TestLocalStartRecoversAcrossSave` passed four consecutive runs each.
  Re-ran `ARES_REQUIRE_PAYLOAD=1 GOFLAGS=-p=2 make check` successfully.
- [API 35 baseline retry](https://github.com/apv022/ares/actions/runs/52691779692/attempts/2)
  passed unchanged, including both screen-off resumes. The origin saw
  the first request 12.86 s after input, Android advanced by 15.47 s
  and the server finished at 15.52 s. Replay advanced within 1.09 s.
  Treat the first attempt’s paired resume failure as intermittent.
- [Reproduction, measurements and commands](docs/local-start.md). Reproduced
  a stalled opening holding back real audio for another 2 s and an empty
  file being called ready. Covered both winners of the race, cancellation,
  interrupted transfers, replacement attempts and saved replay.
- The candidate passed `ARES_REQUIRE_PAYLOAD=1 GOFLAGS=-p=2 make check`,
  `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./internal/phone ./internal/listener`
  and headless Chromium `TestListenerFlowsInBrowser`. Verified the new
  Settings panel, its title-free copy, a prepared Anchor start and three
  Anchor replays. The APK module cache preserves all original ZIP entries.
- [First API 35 baseline](https://github.com/apv022/ares/actions/runs/52691779692/attempts/1)
  confirmed progress at 37.74 s with the last 35,998 bytes held back,
  then replay after restart within 1.35 s. The later paired check failed
  at the second screen-off resume. The session stayed paused at 100,634 ms.
- Baseline on v0.1.61, commit `c068532`. The Linux player rendered
  nonzero PCM in 6.96 s with 65,536 of 101,534 bytes released by the
  local test origin. The library entry appeared at 8.27 s. Replay took
  119 ms. The input was the original fragmented AAC tone.
- The API 35 test now withholds the tail until Android reports playback
  at a positive position. Its clock measures playback
  progress. Physical Pixel audio and timing remain open.

## Player and radio review, Dec 29–30, 2026

- [Host and API 35 APK checks](https://github.com/apv022/ares/actions/runs/52680688704) passed on application revision `346dc5b`. Automatic Anchor reconnect succeeded. Four native frames had zero repeated lines. The Drive transfer finished before an interruption could be triggered on Android. A separate host test covered interruption.
- [Current measurements](docs/player-review.md#verified-application-revision) include 44 selected Chromium and integration checks, the three-minute paired AAC join and four interruption runs. Hardware audio remains open.
- [Listening guide](docs/listening.md) and README screenshots use original covers and tagged synthetic FLACs. Checked the eight-track scan, display, touch swipe and queue in desktop and paired mobile Chromium. The album destination images are from the installed API 35 test APK.

- Verified overlapping 400 and 1,100 Hz tones with one- and three-second
  crossfades in Chromium. Delaying the next response preserves the tail.
- Through a paired listener, measured first rendered audio with the
  rest of the file held back. Checked range seek, one acquisition,
  three replays, saved timing labels and both Save album destinations.
  Verified that both saved files survived reopening the Anchor and an
  unheard track played from the library with the synthetic origin off.
  Checked offline-copy verification, cancellation, collision and retry.
- Measured paired ordinary and fragmented AAC joins on the audio thread.
  Checked a delayed three-minute signal, bounded playback during delivery
  and range recovery from a truncated saved response. Keep the opening
  audio available while a slow decoder finishes. Hold every header read
  for the seek test, including the native player’s second header probe.
- Defer outside-touch dismissal until a tap completes. The API 35 emulator
  exposed a single system swipe dismissing both the menu and its queue.
- API 35 confirmed two durable Anchor files, no phone copies and a
  successful first play of the unheard second track after restart.
  A later restart showed a transient offline prompt. Verified the
  bounded recheck, cancellation and changed selection in Go. The final app run reconnected without a tap.
- A fast reopen could leave Now Playing off screen. Reproduced the
  queued close event in Chromium and verified three consecutive runs
  with a rapid reopen and an interrupted dismissal.
- Verified nested Back, saved album and artist drill-down, Search filters,
  Library scroll restoration, non-editable artist focus and the queue in phone-size
  Chromium. See APK checks for the native API 35 gestures and storage test.

- Reproduced four gaps on 0.1.60 with generated audio. A healthy progressive
  download was continuous. Separate tests exposed stalls and lost seeks.
- Verified scheduled PCM joins, late saves, interrupted and slow transfers,
  radio replacement, playlist controls, phone gestures, responsive layouts
  and label review with isolated hosts and Chromium. The installed desktop
  Ares also switched between a private Sol peer and This device mid-song.
- After a native position timeout, separated buffering from playing in the
  Android session and added a positive position check. The staged-source
  tests verify bridge messages, seek retention and rendered recovery.
- The second emulator obtained an advancing position but missed the
  progressive start. A 28-second cold extractor reproduced this. Verified
  that a new readiness check uses the same save and starts before import.
- The third emulator played progressively and replayed without a download.
  A swipe rolled back to the cover despite an accessible lyrics control.
  Reproduced it with a slow touch drag in Chromium, then verified the fix.
  The emulator now requires a visible timed line and a return control
  near the top of the screen.
- The fourth emulator passed those controls, skip, restart, and paired
  checks. The Android screenshots still repeated tiles of the old view.
  Isolated panel painting and added a PNG check that rejects both affected
  images. On `c49583c` a menu row repeated two tiles above itself
  despite the queue check passing. Isolated the menu too and checked
  all four frames for copies one or two tiles away.
- Linux `make check`, installer checks and Android arm64 Go builds ran locally.
  [Reproduction, screenshots and limits](docs/player-review.md). See Android
  APK checks for native emulator results on the review branch. Physical
  speaker output, Bluetooth, TalkBack and OEM lifecycle checks remain open.
  No release or library migration.

## Split credits and paired playback

With synthetic tones and local yt-dlp inputs, reproduced split credits in
both v0.1.58 and v0.1.59. Tested a 12-track upgrade with FFmpeg-tagged files,
timestamp changes, paired playback and a restored queue. Verified unchanged
IDs, hashes, audio, likes and unrelated labels. Passed make check and focused
Chromium tests including TestPairedLabelReviewInBrowser. Android arm64 Go
packages built locally. Android emulator verification runs in CI. No physical
Pixel or original file metadata available.

## Album filenames with subtitles

Reproduced the v0.1.58 split with a generated AAC tone. Verified shared scans,
repeat repair, likes, playlists, manual edits and incoming lyrics. Passed make check,
scripts/test-install.sh, Android ARM64 Go cross-build, headless Chromium album,
karaoke and listener flows, and a Linux phone.Start browser smoke test.
Physical Android and real Sol Drive replication were not tested.

## Sol 0.3.39 update integration

Desktop and official Android Connect declare the established Ares publisher. The release must include the signed six-target offer, including CLI checksums. Keep the legacy verifier pinned for this layout. Test the installation boundary with `sh scripts/test-install.sh` and follow README for enrollment. Recheck Android package confirmation on a disposable phone after release.

## Next, in order (Dec 25, 2026; APV's voice notes, see `docs/HANDOFF.md` 0.1.51 and 0.1.52)

1. [x] Songs start faster: yt-dlp cache, uploads looked up ahead, start times in Settings (0.1.51).
2. [x] Play next / Add to queue songs made ready ahead like autoplay's (0.1.51).
3. [x] Phone: stays alive after a long pause; page reopens if Android closes its renderer (0.1.51).
4. [x] Phone player fills the screen (under the bars), smoother open and cover motion (0.1.51).
5. [x] Accent colour kept by Ares and the same on every device (0.1.51).
6. [x] Full discography: no 100 cap, by year, "See full discography" at the end of the albums row.
7. [x] Three-dot menu: Go to album, or Go to single.
8. [x] Swipe a song row to play it next (lists and Up next); easier Up next.
9. [x] Artist pictures on Home quicker.
10. [x] APV's real numbers (Dec 24, 0.1.51): 8 to 9 s from a search tap on My Anchor. Fixed in
    0.1.52: songs looked up ahead with their opening seconds (`internal/node/prepare.go`), Sol
    streams kept open between requests, a loaded song that didn't start is started.
11. [x] Artist pages open from YouTube Music when the music index is slow, down or busy (0.1.52).
12. [x] Anchor and phone on different Ares versions said plainly in Settings (0.1.52).
13. [x] 0.1.52 still ~9 s on APV's one-core homelab: 0.1.53 makes a tap go first (joins its
    song's lookup, stops others), uses Node/Deno/Bun when installed, and times yt-dlp's steps.
13b. [ ] Ask APV for Settings > How fast songs start > Copy as text on 0.1.53 (it now has each
    lookup's steps, cores and JS runtime) and decide: resolver that stays running, Node on the
    homelab, or both.
14. [x] The Anchor's music catalog (APV, Dec 25: "Build the catalog", 0.1.54): whole
    discographies for about 212,000 artists, built on GitHub twice a month
    (`.github/workflows/anchor-catalog.yml`), downloaded by the Anchor only, read from disk
    (`internal/node/catalog.go`). Still to see: the first real build's size, and APV's homelab
    opening an artist page from it.
14e. [x] Lyrics fixes from APV's Pixel (0.1.57): no gap above the lyrics, Earlier and Later in
    0.3 s steps kept with the song, the sung line above the seek bar shown in full.
14d. [x] Synced lyrics, karaoke style (APV, Dec 25; 0.1.56, see HANDOFF): timed lyrics from LRCLIB
    with every download, word by word where LRCLIB has word times. Still to see: live LRCLIB
    answers (this build machine can't reach lrclib.net) and the look on APV's Pixel.
14c. [x] Each version of a song is its own song (APV, Dec 25: Mr. Blue Sky 2012 played for the
    original; 0.1.55, see HANDOFF). Still to see: APV's own pairs on the homelab.
14b. [ ] Album pages from the catalog too: it has titles, kinds and years but no track lists
    (those still come from MusicBrainz when an album opens). Adding tracks roughly triples the
    file; measure before doing it.
15. Later, if APV's numbers say so: a resolver that stays running (saves yt-dlp's interpreter
    start, about half a second, on cold taps only).
16. Peers over Nostr (below).

## Peers over Nostr (APV, Dec 23, 2026; planned, not started)

APV wants peer-based connections found through Nostr relays, with Sol Nostr-native. Split:

- [ ] **Sol owns the Nostr connection:** the key, relays, publish and subscribe (in Sol's
  TASKS.md). Ares uses it through the Sol SDK and has no relay client of its own.
- [ ] **Ares decides what to publish and how to read it:** signed, opt-in records for songs,
  releases and artists, feeding the same static search index and the existing signed index
  records. Nostr is one more way to find records and peers, beside index nodes.
- [ ] **Audio moves directly between people over Sol**, never through a relay; relays only carry
  "here's how to reach me" and the records.
- [ ] **Only music the artist or licence allows is offered to strangers.** Files saved through
  yt-dlp, and a person's library, likes and history, are never announced or offered.
- [ ] **Peer music is another source** behind the "find audio for this song" interface from the
  search work, next to yt-dlp.
- [ ] Idea to evaluate: a source tag on each song (YouTube, peer, yours) with a small badge, and
  one song shown once across sources: match by MusicBrainz recording ID first, use an audio
  fingerprint only to confirm a match.

Open questions:
- Which Nostr event kinds (an existing one, such as NIP-94 file metadata, or a new one) and how
  Ares records map onto them; whether artist keys are Nostr keys or are linked to them.
- Which relays by default, who runs one for Ares, and how a person picks their own.
- How a stranger's Sol reaches a peer (Sol's own addressing over Tor) and rate limits for it.
- Spam and fake releases on public relays: trust only records signed by the artist key the index knows?
- Takedowns and withdrawals: how a withdrawal record spreads over relays.


## Live Songs follow-up

- [x] Separate host-only extractor and explicit listener approval tested with a synthetic source response, private FLAC playback and seek through mobile Chromium. Exact ID, corrupted copies, unavailable service, timeout and library order covered.
- [ ] Live service availability, direct audio permission and Android external browser handoff remain unverified. No public index or background requests.

## Sol listener candidate
- [x] Merged source kit rebuilt offline and matched the helper. Proposed release checks verify reviewed inputs, notices, compiled payload and transfer integrity. Production signing and publication remain unverified.

- [x] Local race suite and vet, Chromium listener and operator tests, synthetic
  audio quality and video rejection, two simulated devices, real paired Sol
  daemons, loopback signed indexes, installer fixture and official Linux helper
  with a local HTTP origin. See [phone measurements](docs/phone.md).
- [x] Android API 35 emulator launch to Connect to Sol, disposable signature,
  1080 × 2340, density 480, font scale 1.0. Both native ABIs inspected.
- [x] Pinned Sol Mobile test APK build and managed host private WAV setup verified locally.
- [x] KVM paired playback, named accessibility controls and sleep/resume passed on the pre-Songs candidate. Recheck these on each PR head.
- [ ] End-to-end Sol Mobile approval on device, WebView playback, TalkBack,
  media controls and insets on physical devices. No live Tor or public index.
- [ ] Review [rebuilt helper source kit](docs/payload.md), verify signing
  and attestations in GitHub CI and review remaining visual differences.

## Local CLI update

- [x] Installer fixture checks the exact archive digest, release commit and workflow policy. Missing or rejected evidence leaves Sol registration and the executable untouched.

- [x] Add `ares update [--check]` for the personal installer binary using the shared Sol CLI updater. Reject peer targeting. The transient attestation storage URL returned Forbidden. Verify the inline bundle from the digest API against the official workflow and exact tag commit. Verified the 0.1.4 Linux archive through the installer verification steps and replaced a disposable CLI. That release predates the command.
- [ ] Confirm the first released version containing the new command before directing users of older builds to it.


## Done in 0.1.0 (unreleased)

- [x] **M1: Publish and play.** Creator upload with audio and artwork sniffing, credits, rights and per-track draft or published visibility; atomic signed catalog publication; separate read-only media listener (loopback, opt-in by mode) with HTML artist and track pages, byte ranges and seek; share links; private UI and CLI; Sol app manifest, Sol blobs, Sol `catalog` feed and a request to Sol's public onion publisher for the media listener.
- [x] **M2: Stable identity and follows.** Canonical signed versioned records, artist key IDs, catalog and track IDs, media hashes, increasing sequence, endpoints and mirrors, signed withdrawal with `all` and `discovery` scopes; follows keyed by artist; replay, tampering, conflicts, endpoint moves and offline hosts handled.
- [x] **M3: Federated Discover.** Listener, creator, index and both modes; index nodes with operator-chosen peers (pull plus live stream), open or allowlist policy and deny list; dedupe by artist key; local cache; add, remove every index, custom index by link, discovery off with direct links working; empty shipped default list, overridable with `ARES_DEFAULT_INDEXES`.
- [x] **M4 (first pass): UI and operator usability.** Discover / Following / Library / Studio on true black with green actions, compact player with Media Session controls, mobile layout, settings sheet with network and index-operator sections, CLI parity with `--json`, bounded network, queue and disk use. Alkali-style logo and favicon (circle over an inverted V, green on black).

## Verification status (Dec 17, 2026)

Passed on the cloud dev machine (`make check`: gofmt; go vet for linux, darwin and windows; `go test -race`):

- Unit tests: record signing, canonical form, tampering, replay and conflicts; media sniffing; index accept rules (replay, bad signature, same-seq conflict, opt-out, withdrawal, deny and allowlist, persistence); listener keeps a catalog when only discovery is withdrawn; network policy (local, clearnet, onion without Tor, redirects, body limits); link parsing; substituted media refused and remembered; `app.json` matches the action table; two Sol devices (in-memory Sol) sharing one artist key serve the same catalog and media from Sol blobs.
- Acceptance test (`e2e`, real `ares` processes on loopback, standing in for onions): two artist hosts, two independent indexes. Submit to index A, found on index B; A shut down, B still finds it and the origin still plays (hash-checked download). Default index seeded, every index removed, Discover through a custom index only; one result per artist with both sources. Unauthenticated read of catalog, media, ranges and track page from a separate client. Private and draft routes unreachable on the public listener; POSTs refused; private UI refuses missing or wrong sessions; the key cannot be exported through the UI. Seek through the private UI (206). Replay and tampered records refused by an index and by the listener. Discovery off: search refused, direct links open. Follow from a link, endpoint moved with a newer record, follow kept and updated. Origin offline: saved-offline track plays, others report `origin_offline`, follow kept. Opt-out delists on the index and on the listener while the link still plays; full withdrawal served as a signed record and media gone.
- Headless Chromium (desktop 1100 px and phone 390 px): UI loads with no script errors; plays another artist's track through the node, seeks, shows verified artwork, artwork upload from Studio, settings sheet. Favicon checked at 16 px.

Not run:

- **Real Tor:** no onion service was created and no `.onion` fetch was made; all network tests used loopback with `allow_local`.
- **Real Sol daemon:** Sol was exercised through its in-memory SDK (`memsol`) only; installing the app in a running Sol, the UI under `<app>.localhost`, and `sol.onions.host` approval were not tried.
- **Android and physical devices:** no phone, Tor Browser or Sol Android test. Mobile layout was checked only in a headless browser at phone size.

## Studio and playback follow-up

- Headless Firefox against Ares’s authenticated private handler: 1440 px desktop and 500 px narrow viewport, no horizontal overflow, accent persists after reload, creator mode opens, profile saves, and the catalog artwork crop uploads. New Studio and narrow Following previews were captured separately.
- Small tracks (up to 2 MiB) verify before playback. A synthetic origin failure test verifies one transfer from an authorized mirror and cached range seeks; larger cold tracks retain range-first behavior.
- The current managed sandbox blocks Unix admin sockets, so the process acceptance suite could not be rerun here. Real Sol, Tor and physical Android remain unverified.

- Studio now fetches the approved media onion by the exact Ares service name and port and adds it to the draft, never publishing automatically. The address-filter test passed; real Sol approval remains unverified.

## Website

- [ ] Turn on the website. `site/` is the project website (muhssg; screenshots in `site/assets/screens/`, also used by README.md) and `.github/workflows/pages.yml` deploys it to https://apv022.github.io/ares/. The owner turns on Settings > Pages > Source: GitHub Actions, then re-runs the Pages workflow. Retake the screenshots when the UI changes.

## Next work

1. Run the first slice for real: Ares under a running Sol on two machines, publish the media listener through `sol.onions.host`, and play and seek a track from Tor Browser on a phone with no login. Record the result here.
2. Larger cold tracks still stream and verify separately. Malformed byte-range intervals, totals and declared lengths are rejected before proxying; a controlled HTTP test verifies mirror fallback. This does not authenticate the cold range. Metadata HEAD no longer starts a full fetch. For a future record version, sign fixed-size chunk digests or a Merkle root with a bounded proof format; verify each chunk before yielding it and cache those same checked bytes. Keep v1 behavior until both verification and seek are tested.
3. Index restart/offline peer regression confirms an ordinary signed discovery withdrawal persists and blocks stale replay; design signed history beyond the latest record per artist separately.
4. Expand browser verification to cover per-track crop, preserve original, and cancel.
5. Native `ares mirror` requires the artist’s signed nomination. Controlled HTTP regression covers verification, ranges, route isolation, withdrawal and replay; real onion mirror failover remains to be checked.
6. Bounded Discover paging lifts the 50-result index limit, with progressive rendering and per-index errors. Tune ranking with a larger real catalog.
7. `ares set` and `ares profile` need a running node; consider an offline mode for first-time setup.
8. `./scripts/demo.sh --check` passed with two disposable hosts, two indexes, signed discovery and authenticated byte-range playback. This complements, but does not replace, the real-process acceptance test.
9. Choose a license.

## Android and desktop release work

- [x] Embed Ares in Android with a local authenticated UI and optional Sol Mobile approval.
- [x] Build Android (arm64 and x86_64) and attested native Linux/macOS Sol bundles; add a verified installer and fail-closed installer tests.
- [ ] Complete emulator and real-device playback, Sol approval, and onion verification. Published v0.1.0 APK package, version, checksum, and production certificate were verified; launch and playback remain unverified.
- [x] Published signed v0.1.0 from the branch-restricted Ares signing environment and verified its release assets.
- [ ] Verify installation from the published desktop bundles under a real running Sol.

## Sol-first distribution

- [x] Prepared an offline record with the real Sol CLI and a disposable key from four desktop bundles; rejected overwrite and mismatched version.
- [x] Install the signed v0.1.0 Linux amd64 desktop artifact and update to a locally built v0.1.1 fixture in a disposable real Sol daemon. The daemon's supported TCP test API and fake-Tor transport were used; the disposable publisher key, registered version, and executable were verified. No consumer GitHub login or official channel publication.
- [ ] Verify hosted playback before opting the generated Sol manifest into
  `paired_ui`. Ares currently declares a local UI only. Use Sol’s verified
  `sol.CallerOf` identity for private requests and keep artist controls
  and the public listener separate. Open and seek a synthetic recording
  from a paired browser without installing Ares there. Reject a non-owner
  on the same private route and verify revocation stops new requests.
  Keep Android playback controls separate. For hosted updates, sign a
  Sol channel offer for the actual bundle and declare the exact compatible
  predecessor only after proving bundle rollback preserves the library
  and artist identity. A standalone CLI attestation cannot authorize it.
- [ ] Verify the installed child process and app UI on a real host; this runner blocks the Unix sockets used by the Sol app host and Ares CLI. Keep Android APK and channel-signing keys separate.


## Listener parity with SimpMusic's playback screens (Dec 21, 2026)

Reference: SimpMusic's playback and queue interactions, without its branding, YouTube backend, accounts or recommendations. Pushed to master in 872118c and 415d81c.

What existed before: session-only queue dialog (reorder, play now, previous, shuffle once, repeat track, auto-advance), private playlists, saves and host downloads, album labels, Discover search, follows, browser-only opt-in history, Media Session play/pause/next/previous/seek.

Built:
- [x] Phone mini player above a bottom bar, swipe left/right to skip, tap for the full player; artwork-first full player coloured from the cover, swipe the cover to skip and down to close; desktop sidebar, bottom bar and an Up next/lyrics sidebar.
- [x] Shuffle mode that restores order when turned off, repeat off/all/one, multi-step previous, speed 0.5–2×, sleep timer (minutes or end of track), keyboard shortcuts, Media Session artwork, position state and seek back/forward.
- [x] Host-private actions: `ares.session_save` and `ares.listening` (resume paused, never autoplay), `ares.history`, `ares.history_add`, `ares.history_set` (on by default; off erases), `ares.like`, `ares.radio`, `ares.lyrics`. CLI and Sol get them through the action table.
- [x] Home shelves, Search filters (All/Tracks/Artists/Albums) with a top result, artist pages (Play, Shuffle, Radio, Follow), Library tabs (Playlists, Liked, Saved, Albums, Artists, Downloads, History), track menus.
- [x] Radio from signed catalogs already on the host (shared credits, same artist, likes, follows, saves; artists spread out); an explicit note when there isn't enough metadata.
- [x] Lyrics from LYRICS/UNSYNCEDLYRICS comments in FLAC files that match the signed hash (own tracks and verified host copies), plain or LRC-timed with the current line highlighted.
- [x] Honest unavailable states: no lyrics field in v1 catalogs, albums are private labels, downloads are host copies only, radio without enough metadata.
- [x] Studio, publishing and the public listener are unchanged.

Verified (cloud dev machine):
- `make check` passed (gofmt, vet for linux/darwin/windows, race tests including e2e with real processes).
- New Go tests: session validation and resume after reopening the node, history bounds/dedupe/off-erases, like saves and unlike keeps, radio ordering and artist spread, lyrics only from verified FLAC, LRC parsing, FLAC lyrics tag validation.
- `TestListenerFlowsInBrowser` in headless Chromium (390 px phone emulation with touch, 1280 px desktop) against real nodes on loopback, three consecutive race runs: search and play, cover tint, like stored on the host, add to queue and play next from menus, reorder with focus kept, next/previous, repeat cycle, shuffle off restores order, 1.5× speed, timed lyrics, sleep timer stops at the end without advancing, radio, Ogg lyrics unavailable state, history, touch swipe on the mini player, session resumes paused with queue and speed after reload, desktop sidebar, Studio still lists and publishes, no duplicate ids or page errors.
- Before/after screenshots at 390×844 and 1440×900 from the `-rich` demo (`scripts/screens/after.json`).

Not verified (needs APV's devices):
- Android: added Dec 21 (`PlaybackService`): a foreground media service and MediaSession bridge for background playback, the media notification, lock-screen controls and headphone buttons. The Java compiles against the Android framework, CI builds and launches the APK on an emulator, and the browser test checks the page side of the bridge with a stand-in. Not yet run on a phone with the screen off or with headphones.
- Real touch swipe, haptics feel and Media Session hardware buttons on a phone or desktop keyboard media keys.
- Real Sol, Tor and paired-UI sharing of one session between phone and desktop.

Device checks for APV:
1. Pixel, Ares APK: play a track, swipe the mini player both ways, open the full player, swipe down to close, lock the screen for two minutes and note whether audio continues and whether lock-screen controls appear.
2. Pixel: set a 5-minute sleep timer, change speed to 1.5×, close and reopen Ares and check that the track, position, queue and speed come back paused.
3. Desktop browser: keyboard media keys and Space/Shift+arrows, the Up next sidebar at your usual window width, and lyrics on a FLAC you embedded LYRICS in.

Still lacks parity:
- Device-local offline downloads (only host cache copies).
- Background playback service and system media notification on Android: built, needs a phone check (screen off for 10 minutes, Bluetooth buttons, lock-screen seek).
- Lyrics beyond file tags: FLAC, Ogg and MP3 tags are read (Dec 21); no catalog lyrics field until a record version bump, no M4A tags. Third-party lyrics: YouTube Music (untimed, Dec 23) and LRCLIB (timed, 0.1.56, APV Dec 25: synced lyrics like SimpMusic, no "random API"), one song at a time, switch in Settings.
- Signed album metadata, saving albums, charts, moods/genres and personalised "quick picks" (v1 catalogs have no such metadata).
- Equalizer. (Crossfade, ReplayGain leveling, sleep-timer fade-out and a desktop volume slider were added Dec 21.)
- Playlist covers. (Drag-to-reorder in Up next, search history and suggestions were added Dec 21.)
- Radio across catalogs the host hasn't seen. (Radio and autoplay now refill as Up next runs low.)

## Library folder, torrents, downloader and search program (Dec 21, 2026, `library` branch)

Built on the `library` branch, not master (pushes to master publish a release):
- [x] Keep what you play: verified copies in `Artist/Album/NN Title.ext` under the library folder, on by default, FLAC-only option; kept copies play with the origin and cache gone and are re-hashed when they change on disk.
- [x] Import: drop audio in the browser, or the `.incoming` folder (`ares library import`); FLAC tags or folder/file names label it; duplicates and filtered formats are skipped; imported tracks can go in playlists.
- [x] Torrent lists through a loopback Transmission daemon (magnet text files, pasted links, `.torrent` files); finished torrents are imported.
- [x] Downloader with yt-dlp's command syntax and a search program answering yt-dlp searches (`--flat-playlist --dump-json "KEYN:query"`), both set only from the local CLI. The setup guide is in Settings and in `docs/downloader.md`; a test runs its sample script.
- Verified: `make check`; unit tests with a fake Transmission, fake downloader and search scripts; `TestListenerFlowsInBrowser` covers the Kept badge, drop-to-import and play, search then download, library settings and the guide (headless Chromium, not a device).
- Not verified: a real Transmission daemon, real yt-dlp (not run here by design), large libraries, or the Android app's file picker for drops.

## Stats, agent playlists and playback settings (Dec 21, 2026, `library` branch)

- [x] Private play log (`plays.json`): seconds heard per listen, 30 s or half the track counts as a play, 20,000 events or 400 days plus all-time totals per track; erased with history, skipped during a private session (`ares.private_session`, six hours).
- [x] `ares.stats`: minutes, plays, top tracks and artists, listening clock (hour and weekday, in the listener's offset), days listened, streak, fingerprint traits, genres from FLAC GENRE tags, credited people, library counts. Library → Stats and a Home card.
- [x] `ares.playlist_make`: on_repeat, mix, discover, forgotten; picks are saved to the Library. Agents can also compose their own with `ares.search`, `ares.stats` and `ares.playlist_save`.
- [x] Settings → Playback: crossfade (second audio element fades out), gapless (preloads the next track with `?preload=1`, which the host doesn't count as a play or keep), volume leveling from REPLAYGAIN_TRACK_GAIN (FLAC only, quieter only), autoplay from catalog radio, private session.
- Verified: unit tests for stats, windows, time zone, private session, history-off erase and all four playlist kinds; ReplayGain/GENRE tag parsing; browser test covers the Stats screen, On repeat, Playback settings, the private session on the host, autoplay filling Up next and a 3 s crossfade starting the next track early.
- Limits: no genre or mood in v1 catalogs, so the fingerprint uses plays, times, formats, follows and credits; leveling needs ReplayGain tags and can't raise volume; browsers can still leave a short gap between files; Spotify-style shareable Wrapped cards aren't built.

## Player parity priorities

Match the useful [Spotify queue](https://support.spotify.com/us/article/play-queue/) and
[YouTube Music offline library](https://support.google.com/youtubemusic/answer/6313535?co=GENIE_PLATFORM%3DAndroid)
workflows without adopting accounts, cloud recommendations or commercial-stream harvesting.

1. **Queue and player:** authenticated Firefox at a narrow 500 px verified queue, play-next, reorder, remove, advancing muted fixture audio and repeat. The queue is session-local; no history or suggestions run by default. Add back, shuffle and opt-in suggestions as separate controls; test physical touch, background audio and no-playback-on-open.
2. **Offline library:** Firefox verified bookmarks versus explicit host downloads, artist filtering,
   and title sorting over two signed fixtures. A real FLAC Go race test verified range playback
   after restarting Ares with the origin down, oversize refusal before networking, and that a
   truncated cache is not reported or played. The existing cache is evictable, not a pin; an
   Anchor copy is not a copy on the phone. Add signed album/track metadata and playlists next.
   Test long playback, interrupted download recovery and physical-device offline behavior separately.
3. **Discovery without AI:** opt-in Play Next from already saved, still-published Library
   entries only; explicit queue wins, a different artist is preferred, and up to 50 recent track
   IDs are kept only in the current browser session while enabled. The reason is shown; Off
   disables suggestions and clears the recent list. Firefox verified opt-in and Off, artist
   variety and exclusion of the two just-played fixtures. Add authenticated category metadata
   and user-controlled likes/follows ranking separately; no unsigned tags or hosted tracking.
4. **Authorized sources and storage:** start with local licensed/owned files and rights-cleared
   direct sources. Any future Anchor storage is explicit per device, quota-bound, with no
   unintended replication and reverified transfers. No public tracker or blanket third-party
   downloads. No AI or runtime dependency for ordinary playback.

### Private import and album organization

- Studio can add an authorized local audio upload directly to the Library without
  publishing, downloading, or replacing the saved published variant. The library
  reference uses the existing authenticated draft playback route and stops being
  playable when its Studio source is removed. Verified with original FLAC, private
  byte-range playback, and unauthenticated/public rejection in Go race tests.
- Edit private album and track-number labels after saving, browse albums grouped
  by stable artist key, sort tracks by number, and export metadata-only JSON.
  Same-name albums from different artists are kept separate. Firefox verified
  editing, grouping and the downloaded JSON, and Go verified persistence, validation
  and dry-run. No catalog schema or publisher metadata is modified.
- Native FLAC title, artist, album, and track-number tags are bounded, validated private suggestions.
  No source bytes, signed records, identity, or existing labels are changed by inspection.
  Firefox verified showing proposed tags, explicitly choosing the title field, and confirming
  suggested private album/track labels from a tagged original fixture. Go race tests cover bad UTF-8,
  controls, oversized/truncated metadata and duplicate fields/blocks.
- Queue album adds the displayed, artist-key-scoped playable tracks to Up next without starting
  playback or exceeding the existing 100-entry cap. Firefox verified selecting one of two
  same-name albums added only that publisher's tracks.
- Next: persisted playlists, other local tag formats, and truly device-local offline playback.

### Private playlists

- Save an explicit Up next queue of bookmarked tracks as a private host playlist.
  Stable artist/track IDs preserve order and repetitions. A playlist has 1–100
  entries and each host has up to 50 playlists. Unavailable or removed entries
  stay referenced but do not queue; a playlist can be deleted without deleting
  saved tracks. Verified Go race persistence, dry run, order and removal,
  plus Firefox saving, clearing the queue, and getting it back from the playlist.
- Next: playlist editing and direct selection, then opt-in shuffle and physical
  phone/offline verification. No playlist federation or remote publish.

### Playlist controls and local play history

- Rename, reorder or remove entries in a private playlist. Saving checks its revision,
  preserves ordering on disk, and rejects stale saves or newly injected references.
  Firefox verified requeue after rename/reorder and removing a track. Go race tests
  verified revision conflict, dry-run, ordered subset, and persistence on reopen.
- Shuffle Up next explicitly without reordering saved playlists. Repeat current
  track remains separate. Recent-play storage is off by default, capped at 50
  successful plays in this browser only when enabled, and Off erases it.
  Firefox exercised shuffle, enabling history, and storage removal on Off.
- Untouched public master 401b3cb and this source both passed platform vet and
  internal race checks but cannot pass the process acceptance test here: the
  runner denies Unix sockets and index-a never starts its admin socket.

- Saved Library entries can be added directly to a chosen private playlist.
  The server rejects unsaved tracks or stale revisions; no automatic playing,
  fetching or publishing. Firefox verified an explicit append from Library;
  Go race tests verified order after reopening, dry-run and stale rejection.

- Up next offers a session-only switch to stop automatic advance while
  leaving the queue intact and manual Play next available. Repeat current is
  independent. Reordering and removing tracks keep keyboard focus in the
  queue and announce the change. Narrow Firefox verified focus, polite
  status, enabled/disabled end-of-track handling, and normal playback.

### Two-host verification on the queue and playlist update

- Passed make check including real processes and race tests. At 390 px in headless Chromium, uploaded a generated FLAC through Studio, accepted title and album/track suggestions, queued the album and saved a private playlist. Published the fixture only to loopback. A separate listener followed and bookmarked via CLI, labeled the track independently in Library, queued and saved the album, appended a repeat and used Download on host.
- Stopped both processes and restarted only the listener. A fresh browser loaded the playlist, moved a track by keyboard, played the cached FLAC to its natural end with automatic advance off, then played the next entry manually. This verifies host caching. Device-local offline, Android hardware, Tor and live Sol remain untested here.

### Collection playback and Android diagnostics

- Play an album or private playlist immediately, keeping the previous queue behind it. Filter Library and playlist choices to local sources and verified host copies. Tested a private album, an excluded remote bookmark, cached playlist repeats, preserved queue, natural advance and viewport width at 390 px in Chromium. The process acceptance test now restarts the listener after stopping the origin.
- Job 154705883138 timed out waiting for ADB with the emulator already gone. Bound AVD creation, use the Android emulator software GPU mode, detect early exit and print the emulator log on failure. YAML and Bash syntax checked, simulated early exit and boot success checked. Actual boot and Android playback require separate verification.

### Player controls and interrupted transfers

- Chromium at 390 px verified creating the first and another private playlist directly from saved tracks, keyboard selection of a later Up next entry with focus retained, one-step Previous across a local import and a verified cached FLAC, forward playback, no persisted history by default and no autoplay on reload. Media Session hardware buttons remain unverified.
- The offline Library regression now interrupts the HTTP response halfway through the FLAC. The incomplete copy stays unverified and a fresh user retry succeeds without clearing the signed hash. This retries from the start.
- CI job 154720444070 identified a missing ares-ci.ini before boot. Use one explicit AVD home, an explicit device profile and preflight both the file and emulator device list. YAML and Bash syntax verified locally. Cloud has no KVM device.

### Verified checkpoint at ef093f1 (v0.1.4)

- GitHub Actions [Android job 154722352999](https://github.com/apv022/ares/actions/runs/50172045567/job/154722352999) passed on API 35 x86_64. The emulator found ares-ci, installed the disposable test build, cold-launched MainActivity (2554 ms) and found Discover via UI Automator. This covers startup only. The existing automatic release workflow published v0.1.4 at the same source SHA.
- Local make check, scripts/demo.sh --check and scripts/test-install.sh passed. In a 390 px Chromium window against real processes, a 100-entry queue refused an overflowing Play playlist without starting audio. Removing one entry retained keyboard focus and then playing a two-entry list left exactly 100 queued.
- Repeated the isolated two-host test with a generated 135-second FLAC (13,759,265 bytes). After stopping the origin, restarting the listener and opening a fresh browser, audio advanced through 120 seconds and a keyboard seek reached 133.95 seconds without a media error.
- Next device check requires an Android target. Import an original tagged FLAC through the system picker into the local profile, close and reopen Ares with networking off, then verify seek, audio output, background controls and queue behavior. No physical handset, device-offline audio, hardware controls, live Sol approval or real onion tested here.

### Paired Sol verification on Linux

- The v0.1.4 tag resolves to ef093f16341baef0f67cc30f85d867d21b23430e (queue selection, Previous, direct playlist creation and CI emulator location). The following 4c93118 commit changed only this file. Tested those same Ares runtime sources built from the checkout, with Sol built from the pinned v0.3.2 module.
- TestPairedSol passed three consecutive race-enabled runs with real separate Sol people and app processes on one Linux host. The test pairs through a one-time invite, checks app launch and Sol status, rejects a foreign Origin (403), checks the Ares sol.onions.host approval in Sol Inbox and denies it. The FLAC is only served over loopback. The listener follows, downloads, saves private labels, and reopens after both daemons stop. With the artist still down, the full FLAC matches and bytes 0–3 return 206 and fLaC. See README for the command.
- Independently used Chromium on both ares.localhost origins. Studio accepted the synthetic FLAC title and published one track. The listener followed, saved and downloaded it. After listener restart a fresh browser retained the follow, title, artist, performer credit, rights, private album Waves and track number 3. The FLAC matched all 153534 bytes, played and sought. Album and track number were entered separately by the listener and remain private.
- The local transport and Sol app launch are verified. Separate physical devices, device-local offline audio, actual onion approval and Tor playback remain open. No public hosting was enabled.

## Operator acquisition
- [x] Keep listener playback independent of yt-dlp/Transmission. Only the authenticated human creator operator can stage link and torrent imports; drafts stay private and require documented redistribution rights and a separate explicit publish.
- [x] Review a pasted link or bounded playlist, queue selected entries, cancel/retry jobs, preserve original FLAC/WAV in lossless mode, and deduplicate Studio drafts.
- [x] Stage magnet lists and metainfo paused. Allow explicit start/pause/seed/forget with files kept; setting a zero seed ratio doesn't prevent uploading pieces during the download.
- [x] Regression coverage: two separate loopback nodes and the signed artist range path; draft bytes unavailable through the public media listener; mock Transmission RPC, and source MP3/M4A/FLAC through stock yt-dlp on local fixtures, and both 390px Studio import and full listener flows in headless Chromium.
- [ ] Run the real-process Unix-socket acceptance suite in a normal runner. The Dot Cloud runner denies Unix socket bind. Real Transmission, Android hardware, and real Tor have not been verified for this change.

## Additional release verification

- [x] Replaced the previous Linux PyInstaller payload. Compared two isolated
  builds and a network-free source kit rebuild. All four payload files matched.
  Verified independent managed install, unchanged MP3, AAC/M4A and FLAC,
  and rejection of combined video in the restricted import path.
- [x] Anonymous public track playback and seek on Chromium and the verified
  Tor Browser Linux 16.0.4 binary in a disposable loopback profile. JavaScript
  was disabled for pages in the Tor Browser run. No live onion network test.
- [x] Rechecked foreground control hit targets and quick access to history,
  followed artists, albums, playlists, likes and verified host copies.
