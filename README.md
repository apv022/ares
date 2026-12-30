# Ares

Choose one authorized Ares host in Sol. Use the same host from your laptop and
phone for one library, playback history and playlists. A laptop running Sol is
enough. An always-on Anchor keeps that library available while the laptop sleeps.
Open the selected host in Sol Apps on desktop. On Android, choose **Use this phone**
to run Ares and yt-dlp on the phone itself and keep the library in Sol Drive, with
no host needed (decided Dec 21, 2026, so people can just install and play). Or
approve Sol Mobile and pick a host to share that host's library.

The same desktop executable provides the listener, Studio and optional signed
catalog hosting. A public read-only artist page needs no Sol registration.
Only explicitly published music belongs there. See [Android](android/README.md),
[phone measurements](docs/phone.md), [packaging and distribution hold](docs/payload.md)
and [verification](TASKS.md).

The optional [YouTube Music Songs search](docs/downloader.md#live-songs-on-an-authorized-host)
runs only when requested on a supported Linux x86-64 host. Use Open in YouTube
or explicitly save permitted audio to the private library.

## What works today

- **No install:** open a share page that someone exported from Ares, and press play. It works in any browser.
- **Needs Sol:** the desktop app. A clean Linux install of Sol and then Ares from the commands below took under 5 seconds on Dec 22, 2026. Search, artist and album pages, playing a song through yt-dlp, your library, likes and playlists all run on that host.
- **Android:** install `ares.apk`. "Use this phone" runs Ares and yt-dlp on the phone itself and can copy your library to a folder in Sol Drive; checked on an Android emulator, not yet on a real phone. Pairing the phone with a Sol host also works.
- **Untested:** how often yt-dlp picks the right YouTube video for real songs (tests use fixtures), macOS installs, and phone-only mode on real hardware.

## Install

Start Sol 0.3.39 or newer. Confirm the publisher fingerprint independently against an earlier trusted Ares release. With the first release declaring its source, use the reviewed installer for a new installation and the optional personal CLI.

```sh
curl -fsSLO https://raw.githubusercontent.com/apv022/ares/master/install.sh
# Review install.sh and the pinned fingerprint before running it.
sh install.sh
```

Sol verifies the signed offer and exact archive digest before registration or CLI extraction. For an existing direct installation, check the installed version with `sol apps`. Only if unbound, approve its original publisher once (replace 0.1.57 with the exact installed version).

```sh
sol app trust-updates ares 0.1.57 apv022/ares xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa
sol update --app ares --check
sol update --apps
```

On Android, connect the official signed Ares APK to Sol Mobile. Review the app and publisher and confirm upgrades in Android. The APK keeps its existing package and signing lineage. Debug builds omit the production update source. No paired web UI access is added.

Ares downloads with yt-dlp on your behalf. You are responsible for complying with copyright law and with the terms of the sites you download from.

## Update the standalone CLI

On versions with this command, run `ares update --check` to check the latest stable build without replacing anything, then `ares update` to replace only the personal executable in `~/.local/bin`. Use a recent authenticated GitHub CLI with attestation support. Verification requires the official Ares workflow and release commit on Linux or macOS. A missing build attestation blocks replacement.

The previous executable stays beside it as `ares.previous`. Restart running CLI sessions deliberately. This leaves Sol app data, other devices and running services alone. For the Sol-managed bundle use the original verified bundle installer or `sol do sol.apps.update --id ares` if listed by `sol do sol.apps.updates`. Source and package installs should use their original build or package manager. Older versions need the verified distribution path for the first upgrade.

## Reviewing playback changes

In this candidate, **My Anchor** streams existing files from that node.
First play saves there and streams while saving when the file supports
it. **Save album** shows which node will store the tracks. On Android,
use **Download to this phone** on a saved album and confirm for an
offline copy. Choose **This device** to use the phone library. While
using My Anchor, playing or saving an album leaves the phone library
alone. A configured This device Drive sync remains separate.


See the [player review](docs/player-review.md) for paired phone and desktop screenshots, the generated audio continuity test, fallback conditions and device checks.

## Earlier desktop screenshots

The website is [apv022.github.io/ares](https://apv022.github.io/ares/), built from
[`site/`](site/) with [muhssg](https://github.com/apv022/muhssg). The artists shown, Glass
Harbor and Ember Lines, are made up; their tracks are original test tones with generated covers.

<p><img src="site/assets/screens/home.png" alt="Home, with recent plays, liked tracks and the player bar"></p>
<p><img src="site/assets/screens/full-player.png" alt="The full player, coloured from the cover" width="49%">
<img src="site/assets/screens/queue-sidebar.png" alt="Library with the Up next sidebar" width="49%"></p>
<p><img src="site/assets/screens/phone-home.png" alt="Home on a phone with the mini player" width="24%">
<img src="site/assets/screens/phone-full-player.png" alt="The full player on a phone" width="24%">
<img src="site/assets/screens/phone-queue.png" alt="Up next on a phone" width="24%">
<img src="site/assets/screens/phone-lyrics.png" alt="Timed lyrics on a phone" width="24%"></p>

More: [artist](site/assets/screens/artist.png), [studio](site/assets/screens/studio.png),
[public artist page](site/assets/screens/artist-page.png), [track page](site/assets/screens/track-page.png),
[settings](site/assets/screens/settings.png), [studio on a phone](site/assets/screens/phone-studio.png).
The Studio, settings and public-page shots predate the new player layout.
Retake them with `go run ./cmd/aresdemo -rich -addr 127.0.0.1:8090 -token devtoken` and
`ARES_CHROMIUM=/path/to/chromium go run ./cmd/aresshots -token devtoken -scenes scripts/screens/after.json`.

## Search and play with yt-dlp

Search covers a music index of artists, albums and songs built from [MusicBrainz](https://musicbrainz.org), whose core data is public domain (CC0). Ares asks MusicBrainz only when you search or open a page, at most once a second, and keeps the answers on your host, so search and artist pages keep working offline. The index holds metadata only. Album covers come from the [Cover Art Archive](https://coverartarchive.org), fetched by your host when shown and kept privately; the archive grants no license for the images, which belong to their artists and labels, and Settings can turn them off.

Tapping a song asks yt-dlp (bundled in the Linux x86-64 build) to search YouTube for that recording. Ares keeps a result only when its title, channel and length agree with the index, so live versions, covers and long mixes are skipped, and a song that finds no match says why. The song is saved privately in your library under Artist/Album with the index's labels and the video's cover art, and it plays from there afterwards without fetching again. Autoplay continues with other indexed songs by the same artist, then by artists in your library.

Peer catalogs, torrents and following artists by hand still work; they sit under Library and "More ways to find music".


- **Studio (creator mode):** upload audio (Ogg/Opus, MP3, FLAC, WAV, M4A, checked by content rather than file name), set title, credits and rights per track, add artwork, keep tracks as drafts or mark them published, then publish. Publishing signs one catalog record and serves it, with only the published tracks' media, on a separate read-only listener. Drafts never leave the private side.
- **Share links:** `http://<onion>/` (the artist page) and `http://<onion>/t/<track>` (one track). Both are plain HTML with a native audio player. Open a published onion link in Tor Browser. No JavaScript, login or pairing with the artist is needed. The private Android listener separately requires a reachable host on your Sol network.
- **Follow:** following stores the artist's signing key, not a URL. When the artist moves to a new address and publishes a newer record, followers pick it up from the old address, an index, or the new link, and keep the follow.
- **Discover:** one search box. Results come from the private host library, signed catalogs and optional configured indexes; each is verified, merged by artist key and playable at once.
- **Listening:** Home shows recent plays, liked tracks, new tracks from artists you follow and your playlists. Search has All, Tracks, Artists and Albums filters, a top result and artist pages with Play, Shuffle, Radio and Follow. Tap any track row to play it; its menu has Play next, Add to queue, Start radio, Save, Like, Add to playlist and Download on host.
- **Player:** on a phone, a mini player sits above the bottom bar; swipe it left or right to skip, tap it for the full player. The full player is artwork-first and takes its colour from the cover, with seek, shuffle, repeat (off, all, one), Up next, lyrics, radio, a sleep timer (minutes or end of track) and playback speed (0.5× to 2×). Swipe the cover sideways to skip. Scroll down for lyrics or choose **Up next**. Tap the song name to return, then pull down from the top to minimize. **Go to album** and **Go to artist** close the overlay and open the destination. On a desktop the player is a bottom bar with an Up next and lyrics sidebar. Page Down opens lyrics in the full player. Escape returns to the cover and then closes it. Space, the arrow keys and Shift+arrows control playback, and the browser's media controls get the cover, position and next/previous where it supports them.
- **Session and history:** the current track, position, Up next, shuffle, repeat and speed are saved on this host and come back paused after a reload. Listening history is kept on this host (on by default; turning it off erases it) and is never published or sent to indexes or artists.
- **Library:** Playlists, Liked, Saved, Albums, Artists, Downloads and History. Liking saves the track; likes stay on this host. Add a private Studio import, confirm suggested FLAC tags, and set private album labels and track numbers. **Download on host** saves verified audio in the host’s bounded cache, which plays while the origin is down until evicted. A paired phone streams those tracks from My Anchor. For albums saved in its library folder, **Download to this phone** makes a separate offline copy after confirmation.
- **Up next** keeps explicit choices: drag by the grip or use the buttons to reorder, remove, play any entry now, or save it as a private playlist. Shuffle reorders Up next and turning it off restores the order. **Play album**, **Play playlist** and artist **Play** start at once and put the rest ahead of your queue; Queue adds at the end; nothing ever overflows the 100-track cap. Previous restarts the track after 3 seconds, otherwise goes back through what played this session.
- **Start radio** replaces Up next and opens the new queue. The current song stays at its position when it is the seed. Choosing a different seed plays it first. Ares uses the existing song mix and can fall back to related tracks from signed catalogs on the host. **Play next** inserts first. **Add to queue** appends to your selections ahead of automatic picks.
- **Lyrics** can come from verified copies, your own files, matching sidecars and the optional lyrics lookup. Tap a timed line to seek. Scroll down from the artwork or choose **Lyrics**. The second page includes playback controls and a shortcut to Up next.
- **Stats:** Library → Stats (and a card on Home) shows minutes listened, plays, top tracks and artists, a streak, your listening clock by hour and weekday, and a fingerprint of listening traits (variety, on repeat, night owl, early riser, lossless, loyal, explorer) with genres from FLAC tags and the people credited on what you play. Pick the last 7 days, 30 days, year or all time. It comes from a private play log on the host: a listen counts after 30 seconds or half the track, turning off history erases it, and a **private session** pauses it for six hours. **Make a playlist** builds On repeat, Your mix, Discover or Forgotten favourites from it; Sol agents get the same through `ares.stats` and `ares.playlist_make`.
- **Playback settings:** crossfade (0–12 s), gapless playback for compatible saved tracks queued at normal speed with crossfade off, volume leveling from ReplayGain tags in FLAC and MP3 files, and autoplay of related tracks from catalogs on the host when Up next runs out. They’re saved on the host, so every device uses them.
- **Library folder:** music lives in one folder on the host, sorted as Artist / Album / NN Title. **Keep what you play** (on by default) copies each played track in after it matches the signed hash, so it plays when the artist is offline; **Lossless only** skips lossy formats. On desktop, drop your own audio in Library → Downloads, or import the incoming folder. Operator acquisition is separate in Studio and produces private drafts. See [operator imports](docs/downloader.md).
- **Index mode:** run your own Discover index. You choose your peers, your listing policy (open or allowlist) and your deny list. Indexes exchange only signed, opt-in records and never store or proxy audio.
- **Design:** Home, Search, Library, Following and Studio in a sidebar on desktops and a bottom bar on phones, on Sol's UI kit, with a customizable accent under Settings → Appearance. The mark is a hollow circle over an inverted V, drawn as a small SVG.

## Share a track with anyone

Studio can export a share page: a folder with `index.html`, your published tracks and their covers. It has no scripts and needs no Ares, no Sol and no account, so anyone with a normal browser can open the link and press play. Download it from Studio ("Download a share page") or run `ares share --out ares-share.zip`. Only tracks marked Published in Studio go in, so keep it to music you made or have the right to share.

Ares doesn't host the page. Unzip it on any static host, such as GitHub Pages, Codeberg Pages, Netlify or Cloudflare Pages, or your own web server, and send people that address.

## Try a disposable demo

Run `./scripts/demo.sh` from a source checkout with Go installed to start two fixture artist hosts, two independent indexes and the private player on loopback. No real accounts, Tor, credentials or your Ares data are used. Run `./scripts/demo.sh --check` for an automated discovery and seek smoke test. Add `-rich -addr 127.0.0.1:8090 -token devtoken` for five made-up artists with generated tones and covers and a lived-in listener (follows, saves, likes, a playlist, history and a saved session), as used for the screenshots and browser test.

## Authorized mirrors

For catalogs you have permission to redistribute, the artist adds the mirror's onion URL
with `ares profile --mirror URL` and republishes. Start the mirror on the separate mirror host:

```sh
ares mirror --origin http://ARTIST.onion --artist ARTIST_KEY --as http://MIRROR.onion
```

The mirror checks the pinned artist key, the signed nomination and every blob before serving.
It listens on loopback only; explicitly route your onion service to that listener if you want
to make it reachable. It has no upload, management or private routes. It checks the origin
every five minutes, stops serving on a signed full withdrawal or removal, and stops serving an
unchanged cached revision after 24 hours without a successful origin check. A cold mirror needs
the origin on first start. This is an availability aid, not a guarantee of anonymity.

## How it fits together

```
artist host (creator mode)            index node (index mode)              listener
private UI / CLI ──publish──▶ signed record ──submit──▶ /ares/v1/index ◀──search── Discover
blobs (drafts + media)                       ▲  peer sync (pull + stream)          │
read-only media listener ◀───────────────────┼────────── play / follow ────────────┘
  /ares/v1/catalog, /ares/v1/media/<hash>, /, /t/<track>
```

- **Records** are canonical JSON signed with Ed25519 under the `ares-record-v1` domain. The artist ID is the base32 public key. A catalog carries its catalog ID, an increasing sequence number, the artist's name, bio, artwork, endpoints and mirrors, whether it may be listed in Discover, and each track's ID, title, credits, rights and media hash, type and size. A withdrawal is its own signed record with scope `all` (unpublish) or `discovery` (delist only; followers keep the catalog). The highest sequence wins; an equal sequence with different content is refused as a conflict.
- **Verification:** every record is verified wherever it arrives (index, listener, Sol feed). Older records are refused as replays, bad signatures and tampered payloads are refused, and media is checked against the signed hash, size and type. A host that serves different bytes is marked bad and that track is refused from then on.
- **Indexing is not hosting.** An index holds records, not audio. When an index goes down, search keeps working through other indexes and the local cache, and playback still comes from the artist's own listener.

## Trust model

- Indexes are untrusted. They can only hand you records signed by artist keys. A result is as trustworthy as the artist key that signed it; an index cannot change a title, swap media or move an artist to another address.
- Fetched catalogs, text and artwork are untrusted data. Text is length-checked and rendered with `textContent` only. Artwork is fully downloaded, hash-checked and content-sniffed before it is shown, and served under a sandboxing CSP. Audio is size- and hash-checked against the record.
- Following an artist means trusting their key to say where their music is. There is no other trusted party: no central directory, no blockchain, no global consensus.
- The default index list ships **empty**. Ares does not invent an official index. A distribution can set one with `ARES_DEFAULT_INDEXES` (comma-separated URLs); those entries are marked as defaults, can all be removed, and are never authoritative.
- Network, queue and disk use are bounded: onions go through Tor's SOCKS proxy, local and clearnet addresses are refused unless you allow them, redirects are never followed, response bodies have size limits, index submissions are rate limited, the media cache is capped (512 MB by default, least recently used trimmed first), uploads are capped (200 MB by default), and Discover, peers and streams have fixed limits.

## Run it

For staged Linux builds, install the [audio helper build prerequisites](docs/payload.md). You need **Go** at the version in `go.mod`; the only module dependency is the Sol SDK (`github.com/apv022/sol` commit de5e9fbc8068). To reach or publish onion addresses you need **Tor**. `ffmpeg` is used only to regenerate the test fixtures. There is no Node, npm or CDN in the app.

```sh
make build          # builds ./ares
make check          # gofmt, go vet (linux, darwin, windows), go test -race (includes the acceptance test)
```

### Library location

The selected host keeps verified tracks in `$SOL_FILES/Ares/Music/Artist/Album/NN Title.ext`.
An explicit library directory takes precedence. Existing host data under
`<data>/library` and legacy `Ares/Music` folders are preserved. Inspect the
active folder on the host before changing it. For a reversible move, stop the
host, back up its complete data and configuration, copy the active tree to
an empty destination, verify relative paths and hashes, then set `library_dir`
on the host and restart. Revert the configuration to roll back. Never merge
into an occupied tree or erase the original automatically.

Keep what you play can be disabled. It is distinct from the bounded playback
cache, private imports and public catalogs.

For untagged files in `Artist/Album`, Ares keeps subtitles like `Song - Part Two`
together. Flat `Artist - Title` files and individual credits in `Various Artists`
folders still work. Embedded tags take precedence. Keep timed lyrics beside the
audio with the same filename stem and a `.lrc` extension. The next shared library
scan corrects unambiguous old filename splits in place.

If a subtitle still appears as the whole title, open **Now Playing → ⋯ → Check
track labels**. Check the artist and full title before choosing **Use file name**.
This saves a correction for just that track without rewriting the file or lyrics.
For My Anchor, update Ares on the host too. The host supplies the library and player.

### One library on every device

Under Sol the library is `Sol Drive/Ares/Music`, which Sol keeps the same on all your
devices. Each device indexes songs it finds there in place, so a song saved on one
device shows up on the others once Sol has copied the file. Likes and playlists travel
in `Sol Drive/Ares/.ares/devices`: each device writes only its own file and reads the
others', and for each song or playlist the newest change wins. Nothing is moved or
deleted, and a library a device already had stays as it is. Labels you edit by hand and
listening history stay on the device where you made them. The phone in "Use this phone"
mode copies the same folders to and from the Sol Drive folder you pick.

### Under Sol

Install Ares as a Sol app; `app.json` is its manifest and Sol starts `ares serve` with `SOL_APP_LISTEN` set. Sol serves the UI to your own devices only, media goes into Sol blobs, and each published record is appended to your `catalog` feed, so another of your devices that holds the same artist key (`ares keys export` / `ares keys import`) serves the same catalog. Every CLI command has a matching Sol action (`sol do ares.publish`, `sol do ares.search`, and so on).

To publish the media listener, press **Request onion address from Sol** in Studio or run `ares onion`. Ares asks Sol's own public onion publisher (`sol.onions.host`) to publish its separate read-only listener; Sol asks you to approve, and refuses Sol's and apps' own ports. Ares never exposes Sol, the app port, admin routes, drafts or uploads.

### Check the paired Sol workflow on Linux

With Go, FFmpeg and a trusted Sol executable (tested with Sol commit de5e9fbc8068), run from the Ares checkout

```sh
scripts/stage-audio-helper.sh
ARES_TEST_SOL="$(command -v sol)" go test -race -count=1 -v ./e2e -run '^TestPairedSol$'
```

Check for PASS. Without ARES_TEST_SOL the test skips. It creates two disposable homes, pairs two Sol daemons over loopback, installs the current checkout and opens both app origins. The test rejects a foreign origin and denies a media-hosting request in Sol Inbox. It uses no Tor transport or public index. It publishes a generated FLAC on loopback, follows and saves it, stops both daemons and restarts only the listener. It checks metadata and full and partial audio responses through Sol. A browser or device test is still needed to check decoding and controls.

## CLI

Every command takes `--json` for machine-readable output and `--dir` for the data directory. In JSON mode errors are `{"error":{"code":"…","message":"…"}}` with exit code 1 (2 for usage errors). `ares help` lists everything.

```
ares profile --name N [--bio B] [--endpoint URL]... [--discoverable=true|false] [--artwork FILE]
ares upload FILE [--title T] [--credit "Name:Role"]... [--rights R] [--publish]
ares tracks | edit ID ... | delete ID | publish [--dry-run] | links | submit [--index URL]
ares withdraw [--scope all|discovery] [--reason R]
ares open LINK | follow LINK|KEY | unfollow KEY | follows | refresh [KEY]
ares search WORDS | fetch KEY TRACK --out FILE | library | save KEY TRACK [--offline] | unsave KEY TRACK
ares set [--mode listener|creator|index|both] [--discovery=true|false] [--tor-socks URL] ...
         [--keep-played=true|false] [--keep-format any|lossless] [--torrent-rpc URL --torrent-user U --torrent-pass P]
ares library folder | dir PATH|default | import    ares keep KEY TRACK
ares torrent add FILE|-    ares torrents
ares downloader set PATH|clear|show    ares download URL    ares downloads
ares index list | add URL | remove URL|all | defaults
ares keys show | export --out FILE | import FILE [--force]
ares config | config export
ares node info | rules ... | peer add URL | peer remove URL | sync | delist KEY
```

`ares keys export` writes the signing key to a new 0600 file and refuses to overwrite one; the browser UI never receives the key. `ares config export` never includes keys. `ares fetch` waits for a hash-checked copy before writing anything.

## Public HTTP API (read-only)

Media listener: `GET /ares/v1/catalog` (the signed record, CORS open), `GET /ares/v1/media/<sha256>` (only media named in the served catalog, byte ranges supported), `GET /` and `GET /t/<track>` (HTML pages). Everything else is 404, and anything but GET or HEAD is 405.

Index listener: `GET /ares/v1/index`, `/ares/v1/index/search?q=`, `/ares/v1/index/artist/<key>`, `/ares/v1/index/records?since=&log_id=` (export for peers), `/ares/v1/index/stream` (server-sent events), and `POST /ares/v1/index/submit` (one signed record, rate limited and size limited).

## Fixtures

`fixtures/audio` holds four short tones generated for this repository and `fixtures/art/cover.png` a generated cover, all CC0 (see `fixtures/audio/README.md`). `scripts/make-fixtures.sh` regenerates the audio.

## Design credit

The listening experience (the player, its gestures and its motion) is inspired by
[SimpMusic](https://github.com/maxrave-dev/SimpMusic), an open source YouTube Music client.
Ares contains none of SimpMusic's code or artwork; its own interface is written from scratch
for the web. SimpMusic's authors have no part in Ares and do not endorse it.

## License

Original Ares code is licensed under [Apache 2.0](LICENSE). See [NOTICE](NOTICE) and [component terms](docs/payload.md).
