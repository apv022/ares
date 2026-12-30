# Handoff: where Ares stands

## Playback integration

The release candidate combines playback history, movement credits and timed lyrics, full player toolbar changes and the This device startup work. See [combined checks](../TASKS.md#combined-playback-release-checks). The isolated review instructions below are historical. A code push to master starts the signed release workflow, which increments the patch version. Verify both APK and Linux checks on the combined commit before promoting it.

## Playback review, Dec 29–30, 2026

APV requested an isolated candidate on `ci/player-review` based on
`1457673` (0.1.60). Leave master, releases, signing and user libraries alone.
Review the [evidence and reproduction steps](player-review.md) first.
The [host and emulator run](https://github.com/apv022/ares/actions/runs/52680688704)
passed on the last app change, `346dc5b`. The later [guide](listening.md)
and screenshot update changes documentation only.
Keep My Anchor playback and Save album on that node. The only Android
library copy from that view is the separate, confirmed offline action.
The phone always retains its own This device path. Check saved starts
and crossfade with a held response and actual rendered audio. The native
test image has no audio sink. Android 13+ handles internal Back only
while there is an overlay or a previous route. Leave an outside touch
pending until the tap completes. Android can claim it as a Back gesture.
When checking a paired AAC join, include a delayed response and verify
the opening bytes reach the audio thread before releasing the file.
`sequence.js` schedules bounded saved audio. The existing media element
continues progressive playback, with recovery from the saved copy only when
needed. Both paths use the same controls, lyrics and private listening state.
A stalled source can switch immediately once the file is complete.
An extractor still starting after 25 seconds now returns `pending` from
`song_stream`. Recheck the same job while the save is outstanding. A
completed save or a different selection ends the readiness checks.
The Android notification keeps its wake lock during buffering and
starts the timeline only when playback actually advances.
Check the lyrics screenshot, too. Native snap could roll a deliberate
slow pull back to the artwork. Complete that scroll on release and keep
the inactive sheet out of the focus order. Keep the second page on its own
paint layer. Inspect both Android queue screenshots. The fourth emulator
run had correct controls but repeated raster tiles, now checked from PNGs.
The session fields for radio replacement are optional. Read legacy sessions,
but do not allow stale autosaves to undo a replacement. Check the Android APK
checks run for the specific head, then verify hardware output and lock-screen
behavior on a physical phone before making device-wide claims.

## Split credits and paired playback

Ares writes its own M4A tags. Only replace an extractor split when the
listing, display title and album artist corroborate it. Existing embedded
credits can be genuine. For conflicts use Now Playing → ⋯ → Check track labels
on the device serving the library. The private ares.song_labels action
previews one track and saves only a confirmed suggestion. Keep the edited
flag across scans. A timestamp change used to reapply conflicting tags even
when the hash was unchanged. That path predates v0.1.59. The collection heading
can be correct while an individual track or restored queue has stale labels.
Run TestPairedLabelReviewInBrowser with ARES_CHROMIUM set to Chromium.

## Album filenames with subtitles

Shared scans repair an exact old filename split when a specific artist folder
resolves it. Edited pairs and uploads are left alone. Test with
`ARES_CHROMIUM=/path/to/chromium go test ./internal/node -run TestAlbum`.
Use the original synthetic M4A fixture and a matching test LRC.

## Sol 0.3.39 update integration

Desktop and official Android Connect declare the established Ares publisher. The release must include the signed six-target offer, including CLI checksums. Keep the legacy verifier pinned for this layout. Test the installation boundary with `sh scripts/test-install.sh` and follow README for enrollment. Recheck Android package confirmation on a disposable phone after release.

Read this first if you are picking Ares up. Keep it current: update it in the same commit as
each finished step. Commit as `apv022 <200345005+apv022@users.noreply.github.com>`, with no AI
co-author or credit line.

## Goal and APV's decisions (newest wins)

**Dec 23, 9:12 PM (APV, newest), after 0.1.44:** yes to all of: whole albums in one tap
(done, 0.1.44), artists with full discographies, peers and Studio under Advanced, the search
index (its real song list built on GitHub, so their machines do no work), and "the ability to
just search YouTube itself": a pill at the top of search beside songs, albums, artists, with
one short word, for obscure uploads the index doesn't have (their example: the Alan Parsons
Project album Freudiana). What plays from it also downloads "under its own name. You don't
need to do that whole scripting to find out, oh, which artist did this... Just send it, bro."
So: no matching or relabelling for those files, and the library's lookups leave them alone.
The phone fetching a song when YouTube refuses the Anchor is left to our judgement: last, and
only if small; the error must say plainly that YouTube refused. Order now: YouTube pill, then
artists (follow, discography), then Advanced, then the search index, then that fallback.
Lock screen, Bluetooth buttons and streaming on mobile data worked for APV on an older
version; they'll recheck on the new one. Still unanswered: what This device keeps on the phone
(leave it as it is).

**Dec 23, 7:35 PM (APV, newest):** "we shouldnt even think about peers yet lets just make this
as good as possible for listneing on demand AND growing your music library in one go without
having to organize shit and stuff so make it easy for users to own thier libraries".
So: no peer work now. On demand first (search, tap, hear it; speed first). The library builds
itself (played or liked songs saved with artist, album, track number, year, cover, lyrics; no
sorting by hand). People own their library (ordinary audio files in the one Ares folder, tags,
cover and lyrics embedded so other players read them). Saving an album or discography is one
tap with progress and retry. Peer features (torrents, peer catalogs, follow by link or key,
Studio, publishing) move out of the main navigation to an Advanced place; no code or data
deleted, existing follows and catalogs keep working.

Order, a release after each group:
1. Player fixes (cover with video bars, volume slider and repeat-one "1" placement), play
   delay (measure tap to sound on desktop, My Anchor, This device), Radio button, lyrics saved
   with downloads and linked to songs (no syncing yet), existing songs included.
2. Library that organizes itself, embedded tags/cover/lyrics (existing files too, audio
   unchanged), one-tap album saving.
3. Follow any artist from its page (Following tab, Library Artists, Home "Your artists", new
   songs on Home checked sparingly, synced on all devices); Discography button (all albums, EPs,
   singles, newest first, loaded only when opened, cached); "Search all of YouTube" on tap for
   underground uploads (and pasted YouTube links), editable title and artist after saving.
4. Navigation cleanup (peer features to Advanced).
Open: what This device keeps on the phone (today it copies all of Sol Drive) is APV's call.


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
- v0.1.41 (Dec 23) is released from branch `ci/anchor-send`: one Ares folder and the instant
  switch to My Anchor (section below). Before it, v0.1.40 (master 039bed0). It has no
  `sol-channel.bin` yet (no channel key secret), so Sol's update list doesn't offer it; install
  by hand. The "Real services" workflow fails on every push (live services from CI); it was
  failing before this work too.
- Sol SDK: `github.com/apv022/sol` v0.3.30 (commit 473e258), which trusts Ares's update key.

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

## 0.1.57: lyrics fixes from APV's Pixel (Dec 25, 10 PM PT)

APV had 0.1.56's timed lyrics working from the live LRCLIB on the Pixel, then asked for three
fixes.
- **Empty space above the lyrics** ("Gap is abysmal"): the karaoke panel had 28vh of top padding
  so the first line could sit in the middle. Now it starts right under the tabs (4px), and
  `holdLine` (app.js) scrolls the panel's own scrolling box so the line being sung rests about 30%
  down; early lines stay at the top while the highlight moves down. 62vh of bottom room lets the
  last line reach that spot. Blur and dimming now grow with distance up to 6 lines
  (`data-d` 1 to 6), not just 3.
- **Timing control** ("move the lyrics up 0.3 seconds, back 0.3 seconds... from then on, it will
  sync that way"): a small sticky pill at the top of the lyrics: Later, the fix (tap resets),
  Earlier, in 0.3 s steps, applied at once. A saved song keeps it in its own .lrc as LRC's
  `[offset:+300]` tag (`ares.lyrics_offset`, `SetLyricsOffset`, `lrcOffset`, `withOffset` in
  lrclib.go), so it lasts after a reload, follows the song through Sol Drive to the person's
  other devices, works offline, and survives the lyrics being written again (`keepLyrics` keeps
  the tag). Positive means earlier, as in LRC. Songs that aren't saved here (an artist's own FLAC)
  keep the fix in the browser. 0.1.56's browser-only half-second fixes move into the song's file
  the first time its lyrics open.
- **Line above the seek bar cut off** (Pixel screenshot): `.np-line` wraps, keeps room for two
  rows so the player doesn't jump, and a line that needs more gets 13px (`.small`). On a phone it
  lines up with the title and the seek bar (it started 6px left of them). The full player no
  longer lets the page behind it scroll (`html:has(dialog.np[open])`).
- **Tests:** `karaoke_browser_test.go` adds no gap above the first line (phone, desktop, long
  song), the sung line held at 22 to 38% in the middle and at the end of a 34-line song, an early
  line not pulled down, blur growing with distance, the timing pill staying in view, the fix saved
  in the file, kept after a reload and reset; `TestFullPlayerLyricLineShowsInFull` (Pixel width,
  a 320x640 phone, desktop: whole line, no ellipsis, aligned with the title, no scrolling, bottom
  row on screen; fails on 0.1.56); `TestLyricsOffsetIsKeptWithTheSong`.
- **Not seen:** on APV's Pixel, or with Android's larger text setting (tested at 320 px wide).

## 0.1.56: synced lyrics, karaoke style (APV, Dec 25, 8 PM PT)

APV: synced lyrics like SimpMusic's, "as long as they don't use like a random API"; don't
download a lyrics database; "every single time you download a song... you download the whole
baggage" (audio, cover, labels, timed lyrics); "animated, like karaoke style".

**Source: LRCLIB only** (lrclib.net, free and open, MIT server). SimpMusic asks its own server,
then LRCLIB and several unofficial endpoints; Ares asks LRCLIB alone. SimpMusic is GPL-3.0 and
Ares is Apache-2.0, so nothing of theirs was copied: same behaviour, our own code. LRCLIB's rules
(lrclib.net/docs.txt, read Dec 25): name the client (User-Agent `Ares/<version>
(https://github.com/apv022/ares)`), one request at a time with 200 to 500 ms between, about 90 a
minute, honour Retry-After on 503. `internal/node/lrclib.go` does all of that (`lrclibGate`).

**Matching:** `/api/get` with title, artist and length (LRCLIB allows 2 s), then `/api/search`
if not found. An entry counts only if it's timed, within 2 s, the same artist and the same version
(versions.go): a remaster or re-recording never takes another version's timing. The title sent
drops upload notes ("Official Video", "feat.") and keeps version notes. Songs without a known
length aren't looked up. Word times come from the entry's Lyricsfile (YAML, `lines[].words`,
ms) when `hasWordSync`; they're kept as enhanced LRC (`[mm:ss.xx]<mm:ss.xx>word ...`), which
`parseLRC` reads into `LyricLine.Words`. Line-timed entries are kept as plain LRC.

**When:** with every download (`importDownloaded` always calls `lyricsLater`, in the background,
so a slow LRCLIB never holds up the song); when lyrics are opened (`fetchLyrics`); and a daily pass
over saved songs (`FillTimedLyrics`, 2 s apart, stops when LRCLIB is busy). A song LRCLIB didn't
have is asked again after 30 days (`lyrics-lrclib/<id>.none`); one it couldn't be asked about
(offline, busy) at the next pass. Kept beside the song as `name.lrc`, so it travels with the file
through Sol Drive and offload and works offline.

**Never replaced:** lyrics embedded in the file (FLAC, Ogg, MP3 tags), timed lyrics already kept,
and an untimed `.lrc` beside a song that didn't come from YouTube (the person's own). Ares's own
copy of YouTube Music's untimed text gives way to timed lyrics. With LRCLIB off or empty, songs
keep YouTube Music's text.

**Settings:** "Timed lyrics from LRCLIB" switch (on by default; `ares.lyrics_lrclib`, file
`lyrics-lrclib-off`), with a line saying what is sent. The lyrics view says "Timed word by word,
from LRCLIB", "Timed line by line, from LRCLIB" or "From YouTube Music, not timed".

**The view** (app.js `refreshLyrics`, `buildKaraoke`, `syncLyrics`; app.css "Karaoke lyrics"):
each word is a span whose sung part fills left to right (`--p`, a gradient clipped to the text),
updated every frame from `audio.currentTime` while lyrics are on screen and playing (so playback
speed and seeks just work). Line-timed lines sweep from the line's start toward the next line
(capped at about 70 ms a letter): an estimate, never presented as word times. The line being
sung is lit, slightly larger and glows in the cover colour; others dim and blur by distance
(no blur while scrolling by hand, 3 s); three dots fill breaks of 3 s or more (an empty timed
line, or the gap after a word-timed line); tap a line to play from it; "−0.5 s / +0.5 s"
moves the timing per song (localStorage `ares.lyricOffset.<song>`). Reduced motion: words light
at once, no blur, scale or smooth scrolling. Ares has one theme (dark), so there's no light check.

**Tests:** `lrclib_test.go` (right version, length, instrumental, word times, User-Agent,
Retry-After and spacing, every download brings timed lyrics and they work offline, the person's
own lyrics stay, the switch sends nothing when off), `TestEnhancedLRC`, and
`karaoke_browser_test.go` (phone and desktop, paused at set times, the break's dots, a wrapped
line, tap to seek, playing frames, double speed, pause, offset, reduced motion).
`ARES_SHOTS=dir` saves screenshots and the frames.

**Not seen:** live LRCLIB answers (lrclib.net is closed to this build machine; the client follows
its docs and is tested against a stand-in), and the view on APV's Pixel.

## 0.1.55: each version of a song is its own song (APV, Dec 25, 6:46 PM PT)

APV: playing "Mr. Blue Sky" after its 2012 version played the 2012 version and never
downloaded the original; the same with re-recordings and remasters; "it doesn't happen every
single time. It happens often enough for me to notice."

**Cause.** Ares took two titles for one song after removing everything in brackets, so
"Song (2012 Version)", "Song (Taylor's Version)", "Song (Remastered 2009)" and "Song (Live)"
all matched a saved "Song". Four places did this:
1. `localSong` (songs.go), the check before a download: the second version found the first
   saved copy and played it. Its 4 s length check was the only guard.
2. The app's search (`songKey` in app.js): a YouTube Music row for one version was replaced by
   the saved copy or index song of another, so the tap played the saved one.
3. Links made by 1: the second version's YouTube id was kept as an alias of the first copy
   (`LocalTrack.Aliases`), and an index song's recording link (`LocalTrack.Recording`), so the
   app played the wrong copy every time after that, without asking the Anchor.
4. Index search and artist pages dropped one version as a duplicate (`searchKey`).

**Why it came and went.** It went wrong only when the version was in brackets and the two
lengths were within 4 s (most re-recordings and year versions); a version after a dash
("Song - Remastered 2011") or 4 s or more apart was already kept apart; songs from an artist
page or album (index songs) had no length check at all; and once it had gone wrong for a song,
the link in 3 made it go wrong every time for that song.

**Fix.** `internal/node/versions.go`: `splitVersion` reads a title's version notes (in
brackets or after a dash) when they hold a version word (version, remaster, remix, live,
acoustic, demo, mono, edit, re-recorded and others, see `versionMarker`) or a year; filler words
(version, original, album) are dropped and the rest sorted, so "Remastered 2009" and
"2009 Remaster" agree and "(Original Version)" is the plain song. Upload notes ("Official
Video", "feat.", "Lyrics") still don't count. `songTitleKey` keeps the version, `localSong`
also compares the album's version when both are known, index search and artist pages
dedupe by version, and YouTube's "(2012 Version)" upload is never picked for the plain index
song (a remaster still may be). The app has the same rule (`songVersion`, `songKey`,
`libItem` in app.js; `TestAppSongVersionMatches` keeps them in step).

**Old wrong links.** Undone when they're met: tapping the version that was linked to the wrong
copy drops the alias and saves it as itself (`dropWrongAliases`), an index song linked to another
version is unlinked (`indexSongLocal`), and the app ignores an alias whose version differs. Saved
files are untouched; nothing to do on APV's side. A copy saved from the wrong version's tap
doesn't exist: the second version was never downloaded.

**Tests** (`internal/node/versions_test.go`, made-up songs): 6 pairs in both orders through the
real save path. On 0.1.54, 8 of 12 failed (brackets, lengths within 4 s) and 4 passed (dash form,
lengths apart), matching APV's "not every time". Plus: the same version from a Topic upload, an
official video and a lyric upload saves once; an old wrong alias is undone and the saved copy
still plays; index songs and YouTube picks keep versions apart; the app's rule matches Go's.

Not seen: APV's own pairs on the homelab or Pixel.

## 0.1.54: the Anchor's music catalog (APV, Dec 25: "Build the catalog")

APV picked the cut measured in 0.1.52 below ("seed-or-5"): every artist in the phone's search
index plus every artist with five or more albums, EPs or singles. About 212,000 artists and
2.9 million release groups, about 110 MB to download and about 200 MB on disk.

- **Built on GitHub:** `.github/workflows/anchor-catalog.yml`, on the 4th and 19th of each
  month and on dispatch (or a push to `build/anchor-catalog`). It downloads MusicBrainz's
  newest full export (CC0 core data), keeps seven tables, runs
  `go run ./cmd/aresdisco -cut seed-or-5 -file ares-anchor-catalog.tsv.gz`, and attaches the file
  and `ares-anchor-catalog.sha256` to the `music-index` pre-release (never "latest", so app
  releases are untouched). Never download MusicBrainz dumps outside that workflow.
- **Anchor only:** `internal/node/catalog.go`. `StartCatalogFetch` looks 90 s after start and
  daily; `FetchCatalog` does nothing unless Sol says this device is the Anchor. It downloads
  when there is no copy or the copy is two weeks old and the checksum changed, streams the gzip
  to a temp file, checks the sha256, unpacks to `anchor-catalog.tsv` beside the node's data. A
  bad or mismatched download changes nothing. Phones never get it.
- **Read from disk:** one artist per line, `artist-mbid TAB name TAB rg|kind|year|title ...`,
  newest first. Memory holds only each line's offset and a 3-letter word-prefix index of names:
  at full size (made-up 212,000 artists, 222 MB, `ARES_CATALOG_SCALE=1 go test -run
  TestCatalogScale ./internal/node`) it reads in about 1 s and keeps 38 MB; an artist lookup is a
  seek, about 0.06 ms; a name search about 1 ms.
- **Used by:** `IndexArtist` opens a stale or unknown artist from the catalog first (no
  MusicBrainz wait), saves the discography into the normal index, and the page then fills in as
  before (YouTube Music pictures, songs from the index). `SearchIndex` adds catalog artists when
  the index has fewer than 10. Album pages still fetch track lists from MusicBrainz (TASKS 14b).
- **Settings:** a line says how many artists the Anchor's catalog has, its size and date
  (`ares.catalog_status`, also allowed through the listener so the phone on My Anchor sees it).
- **Tests:** `internal/node/catalog_test.go` with made-up artists: opens offline while
  MusicBrainz hangs, newest first with kinds and years, the last line by offset, search, no second
  download, bad checksum refused, never on a non-Anchor.
- **Not yet seen:** the first real build's size, and APV's homelab opening an artist page from it.

## 0.1.53: a tap goes first on a one-core Anchor (APV, Dec 24, 10 PM: still about 9 s)

APV on 0.1.52, every device updated: about 9 s a song (Eleanor Rigby, never played), on all
devices. Their homelab VM has one core (they're adding more); Ethernet straight to the router.

YouTube can't be reached from the machines that test Ares (the agent proxy refuses youtube.com
and googlevideo.com), so real yt-dlp can't be timed there. `TestTapToSoundThroughMyAnchor` now
has `ARES_TAP_ONECORE=1`: the stand-in's lookup is processor work pinned to one core (taskset),
so two lookups at once take twice as long. `ARES_TAP_ROW=2` taps the second result.

What 0.1.52 got wrong on one core, and the fix:
- A tap waited 1.5 s for its own song's lookup under way, then stopped it and started over.
  On a slow core that threw away most of a lookup. Now a tap joins it (up to 25 s) and
  downloads from its details (`waitPrepared`, `infoReady`).
- Lookups ahead of other songs kept running beside the tap. Now a tap stops them and drops the
  queue (`tapPriority`), and lookups ahead start only while no tapped song is being looked up,
  at most cores minus one at a time.
- A song looked up whose opening seconds hadn't been fetched (or couldn't be) still went to
  the page as "ready"; the page asked for the stream before the download had a file, got
  "no longer downloading", and waited for the whole saved copy. Now "ready" means the opening
  seconds are there, and the stream waits for the file instead of refusing.
- If the Anchor has Deno, Node or Bun, yt-dlp uses it for YouTube's challenge instead of the
  bundled QuickJS (`fastjs.go`, checked with yt-dlp at start, logged). QuickJS takes seconds
  of a core per song.
- Settings > How fast songs start > Copy as text adds the host's cores, the JavaScript runtime
  and the last six yt-dlp lookups with every step timed from yt-dlp's start (`ares.lookups`).
  That shows where a real Anchor's seconds go.

One core, stand-in lookup of 3 s of processor work, link 150 ms each way:

| Tap | 0.1.52 | 0.1.53 |
|---|---|---|
| first result, 2 s after the results (its lookup half done) | 6.3 s | 1.7 s |
| first result before any lookup started | 4.8 s | 3.2 s |
| second result, 2 s after (first result's lookup running) | 3.3 s | 3.4 s |
| either, 9 s after (looked up) | 0.4 s | 0.4 s |

Song switching test (search tap mid-song): 2.0 s before, 0.4 s now.

A song tapped before its lookup is done still waits for the rest of it. If APV's copied
steps show the lookup itself is several seconds on one core, the next steps are a resolver
that stays running (no interpreter start per song) and, if Node isn't on the homelab, asking
APV whether to install it there.

## 0.1.52: songs on tap for real, and artist pages that always fill in (APV, Dec 24 evening)

APV's numbers on 0.1.51 (phone and homelab both on 0.1.51, through My Anchor): 8 to 9 s from a
search tap, about 8 s from an artist page; one song sat loaded at 0:00 until the player bar was
tapped; Dion's artist page waited a long time, then showed one song, a letter for a picture and
"The music index didn't answer".

Where the seconds went, measured with `TestTapToSoundThroughMyAnchor`
(`internal/node/tapstart_browser_test.go`): a stand-in yt-dlp that takes real-world time
(interpreter 0.5 s, YouTube lookup 3 s, thumbnail 0.25 s, first bytes 0.3 s; change with
`ARES_TAP_*_MS`) and a stand-in Sol that adds delay each way and a round trip per new stream.

| Link each way | 0.1.51 | streams kept open | + looked up ahead |
|---|---|---|---|
| 150 ms | 5.4 s | 4.8 s | 0.4 s |
| 400 ms | 7.3 s | 5.8 s | 0.8 s |

A song tapped before its lookup could start (under a second after the results show) still takes
the lookup: 5.8 s at 400 ms. That is the floor for a cold song: yt-dlp's interpreter start and
YouTube's lookup, plus two round trips.

What changed:
- `internal/node/prepare.go`: `ares.song_prepare` looks up the page's likeliest songs (first two
  search results, first two songs of an artist or album page, a row being pressed) with
  `yt-dlp --skip-download --write-info-json`, then fetches the first 192 KB from the address in the
  info file. A tap streams those bytes at once (`servePartial` head mode) while yt-dlp downloads
  from the same info file (`--load-info-json`, no second lookup); the file must start with the
  same bytes or the stream stops and the saved copy plays. Limits: one at a time, 12 per 10 min,
  queue of 3 newest, once an hour per song, kept an hour. A tap waits at most 1.5 s for its own
  song's lookup under way, then stops it and downloads as before. The 0.1.51 warm-up after a
  search is gone (the lookup ahead fills the cache).
- `internal/listener/client.go` and `internal/node/listener.go`: the phone keeps up to 8 Sol
  streams open (45 s idle; the Anchor keeps them 90 s). Before, every request opened a new
  stream, a round trip each. Older Anchors still close after one answer; that works as before.
- The page asks for `/api/partial/<id>` at the same moment as `ares.song_stream` for a song it
  knows is ready; the host waits up to 4 s for the start to arrive.
- A tapped song that loaded but didn't start is started 0.6 s later unless the person paused it;
  a lock-screen pause while a tapped song is starting is ignored. Both are logged, and the start
  time is marked `nudged`. Test: `TestTappedSongStartsWhenPausedBeforeItPlays`.
- Settings > How fast songs start: "Copy as text", step by step, with both versions.
- Settings says when the phone app and the Anchor's Ares differ (`AresNative.appVersion`), and
  device rows say "Ares X when it last synced" (the phone's row was stale in My Anchor mode).
- Artist pages: `mbGet` books its turn and waits outside the lock (one slow request held the
  gate through its retries). `IndexArtist` waits 2.5 s (8 s for an artist never fetched) and
  the fetch carries on behind it (`Refreshing`). The page opens the same artist's YouTube Music
  page (`ares.yt_artist_find`, cached like Home's pictures) when the index is slow, down or has
  only part of the page; with neither, it shows what's saved and Try again. Tests:
  `TestArtistPageWhenTheIndexIsDownSlowOrBusy`, `TestArtistPageWithoutTheIndexInBrowser`.

Needs APV's phone and homelab: the real start times (Copy as text), whether the lock-screen pause
was what held songs, and whether Sol streams kept open stay healthy over a long session.

### A bigger local catalog for the Anchor, measured (Dec 25; not built into the app yet)

APV asked to have MusicBrainz local ("vendor it into the app or something"). The whole mirror is
about 100 GB, so not that. The canonical data the phone's index comes from has no release years
or kinds, so the measurement reads the core dump (mbdump.tar.bz2, CC0) on GitHub:
`.github/workflows/music-catalog-measure.yml` (run by hand or by pushing `measure/catalog`) with
`cmd/aresdisco`. Run 51726616314, export 20261216-002810: the dump is 7,858 MB; downloading it
and keeping the seven tables took 13 min; reading them 94 s and 3.3 GB of memory on GitHub.
3,651,372 albums, EPs and singles (no live, compilation or remix releases); 1,047,608 artists
with at least one; 97 to 98% have a year.

| Cut | Artists | Albums, EPs, singles | Raw | Download (gzip) |
|---|---|---|---|---|
| the phone index's artists | 28,771 | 614,602 | 42 MB | 23 MB |
| 10 or more releases | 89,272 | 2,185,761 | 144 MB | 80 MB |
| 5 or more | 203,643 | 2,924,705 | 196 MB | 109 MB |
| phone's artists or 5 or more | 211,800 | 2,942,896 | 197 MB | 110 MB |
| 3 or more | 352,535 | 3,428,304 | 234 MB | 132 MB |
| every artist | 1,047,608 | 4,296,254 | 323 MB | 185 MB |

Suggested cut, waiting on APV's yes: "the phone's artists or 5 or more", about 110 MB to
download and about 200 MB on the Anchor's disk, searched from disk (not loaded into memory),
as its own file on the music-index release, updated twice a month, not in the APK. The phone
keeps today's 28 MB index.

## 0.1.51: songs on tap, Play next ready, alive after a pause, full-screen player, accent (APV, Dec 25)

- Start time. YouTube can't be reached from the build machines, so nothing here measures a
  real start; the cause found in the code: yt-dlp ran with --no-cache-dir, so every song
  fetched YouTube's player script again and solved its JavaScript challenges in QuickJS
  (seconds). Songs now use a private cache (yt-dlp-cache in Ares's folder). A search (or an
  index song's lookup) warms it in the background at most every 6 hours (starttime.go
  warmYTDLP). Index songs' uploads are looked up for the first three on an artist or album
  page, and as soon as a row is pressed; the host keeps them an hour (foundVideo).
- Each tapped song's wait is measured: the page reports find, ready and first sound
  (ares.start_time), the host adds yt-dlp's time to the first audio bytes; Settings > How fast
  songs start lists the last 20, and each is logged. Use these numbers on APV's Anchor
  before deciding on a long-running yt-dlp process or fetching opening seconds ahead.
- Up next: prefetchNext ran only after a song loaded, so Play next / Add to queue songs added
  while a song played weren't fetched ahead. Now any change to Up next prefetches its first
  song (not while the playing song is itself still being found).
- Phone, long pause: PlaybackService left the foreground the moment playback paused, so
  Android could close Ares (the player and the Anchor connection live in its process). It
  now stays in the foreground for 45 minutes paused (PAUSED_FOREGROUND_MS), with no wake
  lock. If Android closes the WebView's renderer anyway, onRenderProcessGone opens the page
  again (it used to take the whole app down). Not tried on a real phone.
- Phone player: the app draws under the status and navigation bars; MainActivity tells the
  page their heights as --safe-top / --safe-bottom (CSS uses them over env(safe-area-*)).
  Test: TestPlayerFillsPhoneScreen (Pixel 9a size; ARES_SHOTS saves it). The player slides
  up from the bottom, covers settle in, buttons give under a finger.
- Accent: kept in the browser's storage, which on the phone belongs to a 127.0.0.1 address
  whose port changes every start, so it was lost at each start. Now ares.accent_set keeps it
  in appearance.json and shares an "accent" event (newest wins); /api/state carries it.
  A colour this browser kept before is sent once when Ares has none. Test:
  TestAccentOnEveryDevice. Other per-browser settings on the phone have the same problem
  (search history, the saved home choice); not changed yet.
- Discography: ytmReleases followed only the grid's old "continuations" token, so it stopped
  after the first page of about 100; it now also follows the newer token in the grid's last
  item (continuationItemRenderer, answered by appendContinuationItemsAction), up to 30
  pages. Cached lists moved to discography-v2 so lists cut at 100 are read again. The artist
  page has no Discography button: "See full discography" sits at the top of its releases and
  as the last tile of each row; the page groups releases by year (albums, then EPs, then
  singles). Tests: TestDiscographyPastOneHundred (230), TestFollowAndDiscographyInBrowser.
- Menus: Go to album, or Go to single when the song is its own release (goAlbum: its YouTube
  Music or index album, else found by artist and album name).
- Swipe (swipeRow): a song row swiped right plays next, left goes to the end of Up next; in
  Up next, right plays next and left removes. Finger or pen only; a vertical move or a
  start within 28 px of the screen's edge (Android's back gesture) is ignored. On a phone,
  Up next shows grip, cover, title and remove; the step buttons stay for keyboards and
  screen readers. Test: TestSwipeToPlayNext.
- Home artist pictures: looked up only for the artists shown, four at a time, at tile size;
  the page asks again a few times and puts pictures into the tiles already shown.

## 0.1.50: Home led by what you play, with artist pictures (APV, Dec 24: "relavant")

- ares.home_listening (homelisten.go): the artists and albums of the songs in the shared
  listening history, newest first, so the same on every device. Each artist gets its picture
  and YouTube Music page from a YTM artist search by name (exact lead-artist match), looked up
  in the background a few at a time and kept in artist-pictures.json (retried after 7 days).
- Home: Listen again, then Most played (this month's top songs played more than once), then
  Artists from listening (then index artists opened), then Albums from listening (they play
  the saved songs; then index albums opened). Index artists show the same YTM pictures.
- Test: TestHomeFromListening (fake YTM; ARES_SHOTS saves Home at desktop and phone size).
- Recently added (saved songs, newest first) shows before anything is played, so a library
  that came over through Sol Drive isn't an empty "Find something to play".

## 0.1.50: switching mid-song between My Anchor and This device

- The page about to switch saves its player, asks its Ares for it in portable terms
  (ares.session_handoff: songs by file hash) and keeps that in localStorage, or with
  AresNative.keepHandoff on the phone (the two pages have different origins there). The new
  page gives it to its own Ares first (ares.session_take, kept only if newer) and plays on
  if the old page was playing. The pagehide save is skipped while switching: after
  ares.anchor_open the old page's address already reaches the other Ares.
- A saved song is found by its file's hash even when its ID changed (the folder was read
  again): resolveLocked and syncRefOf no longer insist on the old ID.
- Test: e2e TestSwitchMidSong (real Sol, real browser; ARES_TEST_SOL, ARES_CHROMIUM,
  ARES_SHOTS): This device to My Anchor and back mid-song (same song, place, Up next,
  still playing, about 0.6 s), a like on one side shown on the other (about 4 s), the
  Anchor off (This device keeps playing, My Anchor says it's offline) and back.
- A handoff whose current song isn't on the receiving Ares yet (still going up through Sol
  Drive) is not taken: that Ares keeps its own player rather than starting something else.
- The phone's WebView may start playback without a tap (setMediaPlaybackRequiresUserGesture
  false), for the song carrying on after a switch. paired.py switches mid-song both ways on
  the emulator and checks the same song plays on from where it was (media session).
- e2e TestPairedSol fails on a machine without the staged yt-dlp build (not configured);
  CI stages it.

## 0.1.49: one Home and one player on every device (APV, Dec 24: three different Homes)

A computer now reads the others' changes every 30 s (was 90 s); the player is shared at most
every 15 s; the phone copies on every resume and every 30 s while open. Add Sol Drive's own
copy time (not measured here).

APV's home lab (the Anchor), laptop and phone, all on 0.1.48, showed different Homes. With My
Anchor on laptop and phone (APV's main use) every device shows the home lab's own Ares, so they
match by construction; the differences came from This device and from these bugs, each
reproduced in internal/node/syncrace_test.go before the fix:

1. A like whose log line reached a device before the song (Sol copies the small log first) was
   marked applied with no song to put it on, and never applied until Ares restarted. Playlists
   dropped such songs the same way. Now both wait and are tried at every sync.
2. Rewriting a saved file (labels written in by 0.1.44's RetagFiles, covers by 0.1.48's
   RefetchCovers, a rename) gives it a new hash. History, plays, the player and other devices'
   notes still named the old one: Listen again hid the song, stats said "Unknown track", the
   player lost its song. Now each device keeps hash-aliases.json (old -> new, from its own
   rehash and from "alias" notes in the shared logs) and every lookup by hash follows it
   (localByHash, hashIndex, /api/draft, /api/owned; views carry the current hash).
3. Home's Artists and Albums rows came from index artists and albums opened on that device
   only. Now an opened one is shared ("idx_used" notes, names only; the page fetches the rest).
4. Every device rewrote the same shared files, so Sol carried each change back and forth. Now
   only the Anchor (or the only device) rewrites shared files (rewritesSharedFiles); the phone
   never rewrites its private copies; a cover already in the file isn't written again.
5. The phone's DriveSync.run copied all songs down before the logs, and one song Sol couldn't
   give stopped the whole run. Now the logs go first and one song's failure skips that song.
6. Other devices listed the phone as "this phone": the app sets ARES_DEVICE_NAME (Android's
   device name, else the model) and sharedName uses it. The phone's note says "Sol Drive".

backfillShared2 (marker sync-backfill-v2) tells the others once more what each device has, by
each file's current hash: likes, playlists, history and opened index artists and albums, each
with its own time, so a newer change made elsewhere still wins. Listens aren't sent again, so
plays aren't counted twice; listening totals from before can still differ by device.

Test: TestThreeDevicesConverge (three nodes, a Sol Drive stand-in that copies logs before songs
and the newer file over the older): likes made apart, index rows, a song rewritten after it was
played and paused (Listen again, stats names, player at 0:42 on all three), the laptop's newer
pause carried to the others, the phone's name. ARES_SHOTS saves Home from each.

Real Sol: e2e TestSolLibrariesJoin (two real Sol 0.3.32 daemons, fixed ports since both
restart): each device used while the other is off, a like removed before they meet, the laptop
killed and restarted right after they meet. Both end up with all songs, both likes, the removed
like still removed, both plays and the newest player, about 3 s after meeting.
ARES_TEST_OLD_BUNDLE=<unpacked 0.1.48 release> runs the apart part on 0.1.48 and updates both
first (passes).

Not covered: Home led by listening (artists and albums from plays rather than opened pages);
artist pictures on index artists (the index has none, so initials show).

## 0.1.49: the music index, measured (Dec 24)

The Music index workflow (run 51500895371) published the "music-index" pre-release: 200,000
songs, 31,746 artists, 94,140 albums, 28.2 MB gzip, from 32.3 million canonical rows (3.59
million recordings with redirects). The first run built it and failed on `zcat | head` under
pipefail before uploading; fixed.

Measured on this machine with the real file: load and index 1.5 to 1.8 s, about 106 MB of
heap. Search took 0.4 to 1 s because every query fuzzy-matched all seed artists and albums;
seedArtistPrefix and seedAlbumPrefix now narrow them by word prefix like the songs, so the
same queries take 1 to 120 ms ("eye in the sky" is the slowest: two short words). Top results
unchanged (Eye in the Sky, The Alan Parsons Project, Bohemian Rhapsody, Love Story, Around the
World). Phone memory not yet measured on a device.

## 0.1.48: whole covers (APV, Dec 23, 5:33 PM: "Before web was too big now mubile is squished")

The Eye in the Sky cover was cut on all sides in the phone's full player. Cause: media.trimBars
(0.1.42) cut any flat-coloured rows and columns off every picture, so a square cover with a
plain border lost it; covers-v2 then cut stored copies again, and YTThumb's 400 px copies,
cached in thumbs-v2, were cut too.

- trimBars now leaves a square picture whole. A wider picture loses only dark, even rows, top
  and bottom together, never past 16:9; the centre square crop then takes the cover from
  between a video picture's side bars.
- RefetchCovers (marker covers-v3, progress in covers-v3.json) replaces RepairCovers: a song
  saved from YouTube gets its cover from YouTube Music again (YTMRadio's first item, 1000 px),
  else the video's maxresdefault or hqdefault picture; a song you added gets it from its own
  file. The new cover goes into the library and into the M4A file (audio unchanged, rehashed).
  Offline it retries at the next start; a song whose picture fails three starts keeps its own.
- Album saves use the 1000 px cover (useAlbumCover, ytPicture + bigCover), not the 400 px copy.
- YTThumb's cache is thumbs-v3.
- Tests: TestSquareCoverKinds (already square with a flat border, 16:9 with bars, 16:9
  without bars, a dark cover black to its edge, square and letterboxed), TestRefetchCovers,
  and TestCoverShotsInBrowser (ARES_SHOTS: full player at 412x915 and 1280x800).

## 0.1.48: My Anchor on a computer stays on Ares's own address (APV, Dec 24)

APV, laptop on 0.1.47: opening Ares from Sol "will take me to a 127.0.0.1 site". Since 0.1.42
My Anchor on a computer went to listener.ConnectBack's own loopback page (127.0.0.1, random
port), and a page set to My Anchor jumped there at every start.

- Now the computer's Ares serves the Anchor's Ares on its own Sol address: OpenAnchor sets
  n.anchorView (listener.Bridge, the same listener paths and Sol stream as before) and returns
  url "/". PrivateHandler hands the person's own browser requests to it; agents, Sol's actions
  (/_sol/actions/), the CLI's admin socket and listeners are never sent on. Cookies, Origin,
  Referer and Sol-* headers don't go to the Anchor; Set-Cookie doesn't come back.
- "This device" (/__ares_back) is answered by the computer's Ares: anchor view off, back to "/".
- The Anchor stops answering: the page comes back as the computer's own with
  ?anchor=unavailable (a toast, no reconnect loop); other requests get 503.
- After an update nothing needs clearing: the view isn't kept across restarts, and the page's
  saved choice (localStorage ares-home=anchor) opens it again on the same address.
- An Anchor on an older Ares (tested with the 0.1.46 release) works the same.
- Test: e2e TestDesktopMyAnchor (real Sol 0.3.32) over HTTP and, with ARES_CHROMIUM, in a real
  browser opened from `sol open --print ares` with My Anchor chosen: the address stays on
  ares.localhost, the Anchor's song plays, This device comes back.
  ARES_TEST_ANCHOR_BUNDLE=<unpacked release> puts an older Ares on the Anchor.

## 0.1.48: My Anchor on the phone with Sol 0.3.31+ (APV's Pixel, Dec 23, 5:31 PM)

APV's Pixel said "Your Anchor, Homelab, is on, but Ares isn't answering there" after they
updated Sol to 0.3.31 everywhere. Cause: Sol 0.3.31 (commit 964d8c2, internal/appapi/dial.go)
lets an app dial only the same app on the person's own devices. The phone connected to Sol as
external app "ares-mobile" and dialed "ares" on the Anchor, so Sol refused with `forbidden: on
your own devices an app may only dial itself`. CI missed it: build-test-peer.sh builds the
emulator's Sol from go.mod, which was still v0.3.30.

- The phone connects to Sol as "ares" (MainActivity connect(); Sol binds "ares" to package
  io.solarae.ares). A phone still holding an "ares-mobile" token gets state `reconnect`: the
  app forgets the token and asks for one more Allow in Sol.
- internal/listener/anchor.go: ConnectAnchor (30 s per try, a second try after a timeout or an
  unnamed failure) and AnchorProblem, which names the cause: reconnect, anchor_no_ares,
  anchor_old, anchor_slow, anchor_unreachable (with Sol's words). MainActivity.anchorFailed
  says the step that fixes each.
- The send bar ("Checking which of this phone's songs are in Sol Drive…") waited on
  DriveSync's lock while a This device copy-down of the whole Sol Drive held it. Moving to the
  Anchor now stops the copy-down at the next file (DriveSync.stopPulling); SendService always
  ends its run, so the bar and the running flag can't stay on.
- go.mod: Sol v0.3.32, so memsol and the emulator's Sol enforce the rule.
- Tests: TestOldPhoneIDIsRefusedAndNamed, TestAnchorProblem, and e2e TestDesktopMyAnchor's
  phone part (a joined Phone on real Sol 0.3.32: "ares-mobile" refused, "ares" plays the
  Anchor's song). Run with ARES_TEST_SOL built from the v0.3.32 module.

## 0.1.47: the search index (APV, Dec 23: "Search index, yes, do that", built on GitHub)

- Merged branch `search-index` (on-device seed search, suggestions while typing that ask
  nobody, `seedfetch.go`, `cmd/aresseed`, the `audioSource` interface; see its notes below).
- The song list is built by `.github/workflows/music-index.yml` on GitHub (manual or on the
  3rd and 18th): it finds the newest MusicBrainz canonical dump on data.metabrainz.org
  (`canonical_data/musicbrainz-canonical-dump-<date>/...tar.zst`, CC0), unpacks only
  `canonical_musicbrainz_data.csv` and `canonical_recording_redirect.csv`, runs `aresseed
  -redirects` and attaches `ares-music-index.json.gz` and `SHA256SUMS` to the `music-index`
  release: a pre-release, never "latest", so app versions, Sol's update list and the app
  release workflow are untouched (that one runs only on pushes to master and ignores this
  workflow's files). `seedfetch.go` now reads from `releases/download/music-index/`.
- Ranking without listen counts: `-redirects` counts how many recordings point at each
  canonical recording (re-releases, compilations, remasters) and keeps the top `-songs`
  (200000) in a heap while reading the tens of millions of rows. Test:
  `TestBuildSeedFromRedirects`. Popularity from listens (ListenBrainz) can replace it later
  with `-popularity`; MetaBrainz publishes no ready per-recording listen counts that I found.
- Suggestions while typing are dropped when a search is sent or the box loses focus, so they
  never cover the results (found by `TestFingerTapPlaysSongRowsInBrowser` after the merge).
- To check after the workflow's first run: the dump's real column names (the run log prints
  the first rows), the file size, and search speed on a phone.

## 0.1.46: following artists and full discographies

- Discography: ytartists.go `YTMDiscography`. `YTMArtist` now keeps each shelf's "See all"
  link (`ytBrowse`); the discography opens those pages (grid plus up to five continuations),
  merges the shelves, sorts newest first, keeps the list a day in `discography/<id>.json`,
  shows the kept copy (saying so) when YouTube Music is down, and marks a partial list. App:
  "Discography" on every YouTube Music artist page opens `#yt-disco/<id>` with All, Albums,
  EPs, Singles chips (counts); if the list fails, the artist page's short list shows with why.
  Action `ares.yt_discography`. Test: `TestYTDiscography`.
- Following: `ares.yt_follow` / `ares.yt_follows`. Each follow or unfollow is a `yt_follow`
  event in `yt-follows.jsonl` and in this device's shared log, so every device sees the same
  list (newest change per artist wins). Following seeds the artist's current releases as
  known; `watchFollowed` checks every followed artist twice a day, one artist page every 20 s,
  and records new releases for a month (`yt-follow-news.json`). App: Follow/Following on every
  YouTube Music artist page; the Following tab shows New releases and followed artists with
  their pictures, and the Ares link-or-key follow moved into a closed "Ares artists" section;
  Home shows "New from artists you follow" and "Your artists"; Library's Artists include them.
  Tests: `TestFollowYTAcrossDevices`, `TestFollowAndDiscographyInBrowser`.
- Advanced (group 4, same release): Studio and "Host your own music" left the navigation and
  Home; they are in Settings > Advanced > "Ares artists, peer to peer" (`#s-open-studio` shows
  in Creator/Both mode, `#start-hosting` otherwise; `#studio` still opens Studio), with the
  follow-by-link-or-key form, the open-an-Ares-link form (was "More ways to find music" in
  Search) and "Save songs from Ares artists you play". The Following tab shows Ares artists
  only when some are followed. Nothing was deleted; torrents, indexes, modes and network were
  already under Advanced. `android/paired.py` now waits for the sending bar to go before
  tapping Settings (the bar going away moved the page under the tap).
- Index (MusicBrainz) artist pages have no Follow yet; search opens YouTube Music artist
  pages first, which do.
- Real check of the YouTube pill (Real services run on 0.1.45): "alan parsons project
  freudiana" finds a 75-minute full-album upload and a 54-minute special edition, both
  savable (under 3 hours).

## 0.1.45: the YouTube pill (APV, Dec 23, 9:12 PM)

- Search has a "YouTube" pill beside All, Songs, Albums, Artists (app.js `setFilter`,
  `loadUploads`, `drawUploads`). It runs `ares.yt_uploads` (uploads.go, `YouTubeUploads`:
  yt-dlp `ytsearch20:` flat search) only when the pill is tapped or a search is sent with it
  chosen, never while typing. All and Songs end with "Not the one? Search all of YouTube", also
  shown when nothing is found. A pasted YouTube link (watch, youtu.be, shorts, live, music)
  opens that upload (`youTubeLinkID`). Live streams and uploads over 3 hours are listed with
  why and aren't offered, so they can't be saved.
- Saved under its own name: offers from the pill carry `upload`; `downloadSong` then downloads
  from www.youtube.com (any video), writes only title and channel (`uploadLabels`, nothing
  yt-dlp guessed, no album), marks `LocalTrack.Upload`, and `localSong` never matches an upload
  to another song or the reverse. The Library shows "From YouTube" (collection and tab).
- Rename: the song menu's "Edit title, artist, album" (saved files) calls `ares.song_rename`
  and `ares.library_edit`; both now work on saved files (library_edit refused them before) and
  write the labels into the file (`rewriteFileTags`); `rehashChanged` reads M4A labels back,
  so a rename on one device reaches the others through the file.
- Error text from the host no longer shows Go's "sol: code:" prefix (`plainError`).
- Tests: `TestYouTubeLinkID`, `TestYouTubeUploads`, `TestYouTubePillInBrowser` (phone and
  desktop). YouTube itself can't be reached from the cloud machine; the Real services workflow
  logs what the pill finds for "alan parsons project freudiana".

## 0.1.44: group 2 (a library that organizes itself)

- Labels inside the files: filetags.go and `media/mp4tag.go`. Before a downloaded song enters
  the library, `tagDownloaded` writes title, artist, album, album artist, track number, year,
  the square cover and YouTube Music's lyrics into the M4A (iTunes `moov/udta/meta/ilst`), so
  any player shows them; the hash is final from the start. `WithMP4Tags` changes only the
  metadata: when moov comes before the audio it moves `stco`/`co64` offsets and a fragment
  index (`mfra`/`tfra`) by the same amount; the decoded audio is bit for bit the same (test
  `TestWithMP4Tags`: moov last, faststart, fragmented, YouTube-style dash with sidx).
  `RetagFiles` does songs saved earlier once (marker `tags-v1`, after `FillLyrics`, on Start
  and in phone mode): only M4A files Ares saved from YouTube that carry no labels yet; the song
  keeps its ID, place and like and the library takes the new hash (`rehashChanged`). Files
  people added themselves are never written. Tests: `TestSavedSongFileCarriesLabels`,
  `TestRetagSavedFiles`. FLAC/Opus/MP3 downloads are not written (Ares saves M4A).
- Reading: `readFileLabels` (one helper for import and Sol Drive adoption) now also reads
  M4A labels, and the year and album artist (`release_year`, `album_artist`/`album_artists`
  in yt-dlp's info). `LocalTrack.AlbumArtist`, `LocalTrack.Year`; the library rows carry
  `album_artist` and `year`.
- Compilations: a song with an album artist other than its own artist is filed under the
  album artist (`Various Artists/Album/...`), and the Library's Albums group by album artist
  or artist plus album (app.js `albumKey`), so a compilation is one album and two artists'
  albums with the same name stay apart. Test: `TestCompilationFiledTogether`.
- One song across uploads: `localSong` compares `songTitleKey` (featured credit outside
  brackets dropped too: "Song feat. X") and `leadArtistKey` ("A, B", "A & B", "A feat. B",
  "A - Topic" are A), still within 4 s of length. Not cut at "with". Test: `TestSameSongKeys`.
  A single and its album version of the same length are one song (the first saved file).
- Save a whole album: saveall.go. `ares.save_all` {title, songs[{video, recording, title,
  artist}]} saves the songs one after another on the host (goes on with the app closed, up
  to 300, songs already saved count at once, a second tap on the same title joins the run);
  `ares.save_runs` shows saved, failed with reasons, and the current song; `ares.save_retry`
  and `ares.save_stop`. The album pages (YouTube Music and index) have "Save album" (or
  EP/single) beside Play and Shuffle; it shows "Saving 3 of 12", then "Saved". The Library
  shows a card per run with a progress bar, failed songs and Try again. Tests:
  `TestSaveAllRun`, and the desktop part of `TestIndexSearchPlayAndPagesInBrowser`.
- Fixed: `ares.index_find` (0.1.43's quick start for index songs) was refused through the
  listener (My Anchor from a phone) because it wasn't in `listenerAction`; it is now, with the
  save actions.

## 0.1.43: group 1 (player fixes, play delay, Radio, lyrics)

- Covers: `media.SquareCover` trims flat bars (`trimBars`: black above/below, grey at the
  sides of a YouTube video picture) when what's left is square; a plain cover keeps its frame.
  `RepairCovers` (coverrepair.go) redoes saved covers once (marker `covers-v2`), on Start and
  in phone mode. YouTube thumbnails are cached again (`thumbs-v2`, `/api/ytimg?v=2`).
  Tests: `TestSquareCoverDropsVideoBars`, `TestRepairCovers`.
- Full player on wide screens: the volume slider and the lyric line have grid places (they
  were auto-placed at the top); the repeat-one "1" sits inside the icon. `TestPlayerShot`
  (ARES_SHOTS) takes the player at 412, 1024, 1280, 1642 and 1920 px.
- Radio button: `startRadio` (app.js) plays YouTube Music's mix for the song (ares.song_radio),
  after songs queued by hand, turns repeat off, falls back to Ares catalogs, and says when
  nothing was found. Before, it asked only Ares catalogs and the toast was hidden. Test:
  `TestRadioButton`.
- Play delay: an index song used a yt-dlp search run and then waited for the whole download.
  `ares.index_find` (`FindIndexVideo`, mbplay.go) finds the upload with YouTube Music's API
  and the same matching rules; the app then streams it like a Songs result and `song_save`
  with `recording` links it. Test: `TestFindIndexVideo`. Real YouTube times can't be measured
  from the cloud machine (YouTube's bot check); saved songs and My Anchor start at once.
- Lyrics: songlyrics.go. A song saved from YouTube gets YouTube Music's lyrics (watch page,
  lyrics tab) beside the audio as `<name>.lrc` in the library folder; `Lyrics()` reads it (or
  fetches it once); `FillLyrics` does earlier songs once, 5 s apart (marker `lyrics-v1`); a
  song with none is not asked again for 30 days. Not synced yet. Test: `TestSavedSongLyrics`
  (made-up text).

## 0.1.42: My Anchor on computers (APV, Dec 23, laptop "solarae", server "Homelab")

My Anchor on a computer did nothing, with no message. Three causes, all fixed:
- app.json lacked Sol's "people" scope (GET /v1/devices) and "dial" scope (POST /v1/dial), so
  `AnchorInfo` said "Sol couldn't list your devices." and the dial for `anchor_open` and
  `anchor_check` failed. The Android tests register their own "ares-mobile" app with both, so
  they never saw it. Now in app.json and `Manifest()` (actions.go).
- `listener.ConnectBack` refused the back address `http://ares.localhost:PORT/...` (Sol serves
  each app at `<app>.localhost`); *.localhost is now accepted (loopback, RFC 6761).
- Toasts sat under modal dialogs (Settings, the full player), so the error never showed. The
  toast is now a popover, shown again on each message. Settings shows the reason beside My
  Anchor and "Connecting to …" while it connects.
Test: `e2e/anchor_desktop_test.go` (real Sol daemons, the real app.json; first the 0.1.41
manifest, then the update), `TestToastAboveDialogs` (pixel under the toast).
Update: `sol update --app ares` on each computer installs it and files a notice that it may now
also use people and dial (a manual update isn't held; an automatic one waits in Sol's Inbox).

## 0.1.41: moving the phone to My Anchor (APV's Pixel, Dec 22, 9:10 PM)

APV saw "Sending this phone's songs, likes and history to Sol Drive…" for minutes on 0.1.40.
Cause: `MainActivity.sendThenAnchor` blocked the whole screen on `DriveSync.run`, which first
**copied every song in Sol Drive down to the phone** (`pull`), then sent, wrote over files in
place (a killed run left a cut-short song under its real name) and saved progress only at the end.

Then APV on a call (Dec 23, 4:22 AM): "Just use one folder... New folder, Sol Drive root,
called Ares. That's it." Old libraries don't matter to them (they wiped them): no merging, no
rescue code, nothing deleted by Ares.

Fix (branch `ci/anchor-send`, based on master; no search-index work):
- One folder: under Sol, `LibraryDir` is always `Sol Drive/Ares/Music` on every device (config
  and the old "Areēs" spelling ignored; removed from keep.go, actions.go, app.json). Test:
  `TestOneAresFolderUnderSol`.
- Phone: the Sol Drive pick must be Sol Drive itself (`DriveSync.isSolDriveTop`: authority
  app.sol.documents, document "drive:"); another pick reopens the picker. A saved folder that
  isn't (the old Areēs, maybe gone) is forgotten at start (`dropOtherFolder`), no error.
- `sendThenAnchor` starts `SendService` and opens the Anchor's player at once.
- `SendService` (foreground, type dataSync, notification with a count) runs
  `DriveSync.sendOnly`: likes/playlists/history logs, then `SongSender.send`. Nothing comes
  down; nothing is deleted. A bar over the app counts what's left (`MainActivity.showSend`).
- `SongSender` (plain Java): each folder listed once; a song goes up as `.Name.part` and is
  renamed when whole; progress (`drive_done`) saved after each file; a name already in Sol
  Drive counts as sent and is never written over.
- `send_pending` pref: if Android or the person stops the send, `onResume` starts it again.
- Tests: `android/test/run.sh` (no SDK needed; CI host job): 3,000 songs, app killed in the
  4th song, same name, slow drive. `android/paired.py` `move()` (CI emulator, real Sol peer,
  real Android folder picker): stale Areēs folder forgotten, 160 songs, player up while
  sending, killed halfway, reopened, every copy byte-identical, the phone's music unchanged,
  then This device and back show the same history. The CI test APK is debuggable
  (`ARES_DEBUGGABLE=1`) only so the test can place songs with run-as.
- This device: while Ares is open the phone copies Sol Drive's changes every 30 s
  (`MainActivity.tick`), Home asks the node to merge them first (`ares.sync_status`) and
  redraws when new ones arrive (`window.aresSynced`). Not while a move to the Anchor is
  pending: Android resumes Ares right after the folder picker, still in This device mode, and
  that sync copied the whole shared library down (found by the emulator test).
- Sol SDK v0.3.30 (473e258), which trusts Ares's update key; the release signs
  `sol-channel.bin` with secret ARES_CHANNEL_KEY_B64 and checks it with that Sol.
- Not changed (said in the report): **This device** mode (`syncDrive`, every resume) still
  runs `DriveSync.run`, which copies every song in Sol Drive down to the phone (`pull`), so a
  big shared library can fill the phone. Its upload half now uses `SongSender`.

## In progress (exact next step)

1. YouTube pill: done in 0.1.45 (above). Possible later: split a full-album upload by its
   chapters.
2. Artists: done in 0.1.46 (above).
3. Advanced: done in 0.1.46 (above).
4. Search index: built in 0.1.47 (above); run the Music index workflow and check its log.
5. Last, if small: the phone fetches a song when YouTube refuses the Anchor.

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
- Lock screen, Bluetooth buttons and streaming on mobile data worked on APV's Pixel (GrapheneOS)
  on an older version (Dec 23); APV rechecks on the new one.
