# Ares

Ares is a private music player for desktop and Android. Play your own files, build playlists and follow artists. Keep your library on your phone or stream from your always-on computer through [Sol](https://github.com/apv022/sol).

[Install](#install-a-release) · [Listening guide](docs/listening.md) · [Android](android/README.md) · [Try a demo](#try-a-disposable-demo) · [Playback review](docs/player-review.md)

**Playback changes.** Library opens your listening history. Select Saved for the entire collection. In the expanded player, Lyrics and Up next sit on the right. [Startup checks](docs/local-start.md) explain how to read the playback and download timings.

**Playing in [0.1.61](https://github.com/apv022/ares/releases/tag/v0.1.61).** Open Library, choose a track and expand the player. The desktop and phone-width browser views use the original demo tone *Saltwater Static* by the fictional Glass Harbor.

<p align="center">
<a href="docs/tour/ares-desktop.webp"><img src="docs/tour/ares-desktop.webp" alt="Saltwater Static playing in the expanded player" width="75%"></a>
<a href="docs/tour/ares-mobile.webp"><img src="docs/tour/ares-mobile.webp" alt="Now Playing at phone width" width="21%"></a>
</p>

<p align="center">
<a href="docs/tour/ares-library.webp"><img src="docs/tour/ares-library.webp" alt="Saved tracks, sorting and filters" width="48%"></a>
<a href="docs/tour/ares-stats.webp"><img src="docs/tour/ares-stats.webp" alt="Local listening history and play counts" width="48%"></a>
</p>

The covers, library and history are synthetic. See the [Android emulator walkthrough](docs/listening.md#make-a-separate-phone-copy) for device storage controls.

## Choose a library

| Where you want the files | What to do |
| --- | --- |
| On your phone | Choose **This device**. The Android app runs Ares and yt-dlp itself. Sol Drive sync is optional. |
| On the current computer | Open **Ares** in Sol and choose **This device**. Import audio from **Library → Downloads**. |
| On an always-on computer | Run Ares on your Sol Anchor. Pair the phone using Sol Mobile and choose **My Anchor**. |

Switch in **Settings → Where your music lives**. With **My Anchor** selected, an authorized first play saves on the Anchor and can stream while the file is growing. Replays read the existing file there. **Save album to My Anchor** stores every completed track in that library, including songs you have never played. Neither action makes a permanent phone copy.

For offline listening, open a saved album in the Android app, choose **Download to this phone** and confirm. Wait for completion, then select **This device**. [See the storage and playback walkthrough](docs/listening.md#save-an-album-on-my-anchor).

With **This device** on Android, the phone can play compatible audio while saving it. A saved replay reads the library file. [How to check where a slow first start spent time](docs/listening.md#read-startup-times)

## Install a release

### Android

Install `ares.apk` from the [latest signed release](https://github.com/apv022/ares/releases/latest). For an existing installation, upgrade in place with the same signing identity. Uninstalling can erase the phone library. **This device** works without pairing. To use **My Anchor**, approve Ares in Sol Mobile. Keep Ares current on both the phone and the Anchor.

### Desktop

Start Sol 0.3.39 or newer on Linux or macOS. For a new install, review the script and confirm the publisher fingerprint against a trusted earlier release before running it.

```sh
curl -fsSLO https://raw.githubusercontent.com/apv022/ares/master/install.sh
# Review install.sh and its publisher fingerprint.
sh install.sh
```

Sol verifies the publisher and archive digest. The installer registers Ares, checks that it is running and places the CLI in `~/.local/bin`. Open Ares in the Sol sidebar.

Check an existing installation with `sol apps`. If the app has no publisher binding, verify the original publisher first. Replace `VERSION` with the exact installed version in this one-time command.

```sh
sol app trust-updates ares VERSION apv022/ares xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa
```

To check and update only Ares, run

```sh
sol update --app ares --check
sol update --app ares
```

The Linux x86-64 release and the Android app include a pinned audio helper. Other desktop builds can play existing files and use a supported Anchor. See [platform support and source](docs/payload.md).

## Update the standalone CLI

On versions with this command, run `ares update --check` to check the latest stable build without replacing anything, then `ares update` to replace only the personal executable in `~/.local/bin`. Use a recent authenticated GitHub CLI with attestation support. Verification requires the official Ares workflow and release commit on Linux or macOS. A missing build attestation blocks replacement.

The previous executable stays beside it as `ares.previous`. Restart running CLI sessions deliberately. This leaves Sol app data, other devices and running services alone. For a Sol-managed bundle use `sol update --app ares`. Source and package installs should use their original build or package manager. Older versions need the verified distribution path for the first upgrade.

## Search and listen

**Find in Library** filters what you already have. **Search** can send your query to online services, including YouTube Music, and checks the music index and available catalogs. Its filters include Songs, Albums, Artists and YouTube. [MusicBrainz](https://musicbrainz.org) supplies CC0 core metadata. [Cover Art Archive](https://coverartarchive.org) images retain their own rights.

Ares uses yt-dlp for supported sources. Only download material you are authorized to save and observe the source’s terms. Search results can be unavailable or differ from the intended recording. [How search and saving work](docs/downloader.md#live-songs-on-an-authorized-host)

![Ares Library with the desktop Up next sidebar open](docs/listening/desktop-sidebar.webp)

- **Now Playing** opens from the cover or mini player. Scroll down for lyrics, tap a timed line to seek or open **Up next**. **Go to album** and **Go to artist** take you out of the player. Use Android Back or desktop Escape to step back through open panels.
- **Start radio** replaces the pending queue. It keeps the current position for the same seed and plays a different seed first. **Play next** inserts at the front. **Add to queue** appends after your choices and before automatic picks.
- **Settings → Playback** offers a 1–12 second crossfade or, with crossfade off, **No gap between songs** for compatible saved tracks at 1×. Late downloads and unsupported formats can still pause at a join. See [transition settings](docs/listening.md#tune-transitions) and [what we measured](docs/player-review.md).
- **Library** opens your playback history, newest first. **Saved** shows your complete saved collection. Playlists, likes, albums, artists, downloads and stats are separate tabs. A playlist or a cache entry alone does not guarantee offline playback. Check the destination on the album. A private session pauses history and stats for six hours.
- **Session** restores the current track and queue paused after a reload. The queue holds up to 100 tracks. Save it as a playlist before replacing it. The player also offers shuffle, repeat, playback speed and a sleep timer.

## Artists, catalogs and Studio

Use **Studio** in creator mode to upload audio, add artwork, credits and rights, and choose which tracks to publish. [Operator imports](docs/downloader.md) produce private drafts. Only explicit publication signs a catalog and makes the chosen media available on the separate read-only listener. A private library, listening history and drafts stay private.

A public artist page at `http://<onion>/` or a track at `http://<onion>/t/<track>` works in Tor Browser without a Sol account or a script. A follow pins the artist’s signing key so a newer signed catalog can point to a new address. Optional Discover indexes exchange opt-in records. They store no audio. See [how it fits together](#how-it-fits-together).

## Share a track with anyone

Studio can export a share page: a folder with `index.html`, your published tracks and their covers. It has no scripts and needs no Ares, no Sol and no account, so anyone with a normal browser can open the link and press play. Download it from Studio ("Download a share page") or run `ares share --out ares-share.zip`. Only tracks marked Published in Studio go in, so keep it to music you made or have the right to share.

Ares doesn't host the page. Unzip it on any static host, such as GitHub Pages, Codeberg Pages, Netlify or Cloudflare Pages, or your own web server, and send people that address.

## Try a disposable demo

Run `./scripts/demo.sh` from a source checkout with Go installed to start two fixture artist hosts, two independent indexes and the private player on loopback. No real accounts, Tor, credentials or your Ares data are used. Run `./scripts/demo.sh --check` for an automated discovery and seek smoke test. Use `./scripts/demo.sh -rich -listener` to try the compact player with five fictional artists, generated covers, short test tones and a saved queue. Open the private loopback link printed by the demo. The [illustrated guide](docs/listening.md) uses a separate eight-cover library.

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

For staged Linux builds, install the [audio helper build prerequisites](docs/payload.md). Use the Go version in [go.mod](go.mod), which pins the Sol SDK, x/image and YAML dependencies. Tor is required for onion addresses. FFmpeg generates the test signals and is used by some browser tests. Ares uses an embedded web interface with no Node, npm or CDN.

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

### Sol Drive and streaming

A shared Sol Drive folder can sync music and private listening state across your own devices. Each node indexes available files in place. Likes, playlists, history and compatible saved queues can travel with the shared library. On Android, configure **This device → Settings → Sol Drive folder → Choose folder** to opt into folder copying. Check which folder you selected before enabling sync.

With **My Anchor** selected, the phone uses a private Sol connection to the Anchor. Playback and Save album leave the phone library alone. Existing Sol Files replication policies and **This device** folder sync are independent of streaming. See [offline copies](docs/listening.md#make-a-separate-phone-copy) and [desktop offload](docs/anchor-offload.md).

### Under Sol

Install Ares as a Sol app; `app.json` is its manifest and Sol starts `ares serve` with `SOL_APP_LISTEN` set. Sol serves the UI to your own devices only, media goes into Sol blobs, and each published record is appended to your `catalog` feed, so another of your devices that holds the same artist key (`ares keys export` / `ares keys import`) serves the same catalog. Every CLI command has a matching Sol action (`sol do ares.publish`, `sol do ares.search`, and so on).

To publish the media listener, press **Request onion address from Sol** in Studio or run `ares onion`. Ares asks Sol's own public onion publisher (`sol.onions.host`) to publish its separate read-only listener; Sol asks you to approve, and refuses Sol's and apps' own ports. Ares never exposes Sol, the app port, admin routes, drafts or uploads.

### Check the paired Sol workflow on Linux

With Go, FFmpeg and a trusted Sol executable built from the version in `go.mod`, run from the Ares checkout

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
