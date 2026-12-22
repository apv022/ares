# Operator imports and the listener library

**Listeners** use a selected Sol host. On desktop an owner can add their
own audio in Library. Phone users can listen, search and follow, with no
filesystem, downloader or transfer management access.

**Node operators** can prepare audio in **Studio → Operator imports** (creator
or both mode). Only an authenticated owner can queue work on that node. Import
only music you can download. Imports create unpublished drafts; the operator
must record the redistribution permission, select tracks for inclusion, then
separately publish a signed catalog. The downloader does not prove rights.

## Add audio by link

A staged Linux x86-64 host includes a [pinned helper](payload.md). Check
`ares downloader show`. An existing explicit operator override takes priority.
The listener Songs option below always uses the pinned host payload.

Paste a link and choose **Review** to see up to the first 24 playlist entries
that expose usable web links, then choose the tracks to queue. **Import one link**
works for sources that don't provide preview metadata. Ares runs two jobs
at a time, with queued, running, failed, cancelled and completed states. Cancel
a queued/running job or retry a failed one. Repeated active URLs and duplicate
draft bytes aren't queued/imported twice. Jobs are local to the current server
session. In the private CLI:

```sh
ares download preview https://example.org/authorized-playlist
ares download https://example.org/authorized-track
ares downloads
ares download cancel JOB_ID
ares download retry JOB_ID
```

Any format requests an audio-only source. Combined video, WebM and unsupported
streams are rejected. There is no extraction or transcoding fallback. The host
measures finalized audio including average file bitrate, sample rate, channels
and meaningful bit depth. Unknown values remain unknown. Older records may lack
these measurements. Lossless only selects **original** FLAC or WAV; importing
an MP3 or AAC source cannot create real lossless quality. Upload original FLAC
in Studio if you or the artist have it. Embedded timed or plain lyrics remain
artist-provided metadata; the importer does not look them up.

Ares starts the configured executable with bounded jobs, no shell, no inherited
credentials/config, and an isolated output folder. The per-job web proxy pins
public DNS results and checks destinations again across redirects, rejecting
local/private and onion hosts by default. Only usual web ports 80/443 are
allowed; the existing allow-local testing option relaxes the address restriction
for test hosts. This proxy is not a sandbox: install only a trusted,
proxy-aware yt-dlp or compatible local wrapper; integrations outside proxy-aware
networking are not covered. Link imports go directly to the selected source,
not through Sol or Tor. Ares does not ship cookies, account integration, source
lists, or background search.

### Custom wrapper example

A wrapper can implement the direct-download subset without playlist previews.
The example requires curl and inherits the Ares HTTP proxy environment:

```sh
#!/bin/sh
# my-downloader: fetch a direct audio link into the -o folder.
out=""; link=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    --) link="$2"; break ;;
    *) shift ;;
  esac
done
# Fill the template fields this script doesn't know with NA.
dir=$(dirname "$out" | sed 's/%([^)]*)s/NA/g')
mkdir -p "$dir"
cd "$dir" && curl -fsSLO "$link"
```

## Stage authorized torrent lists

Ares uses a separately installed Transmission daemon on **the same machine**.
Point Settings → Torrent lists at its HTTP loopback RPC address, for example
`http://127.0.0.1:9091/transmission/rpc`. Configure the daemon's storage,
network/peer settings and access controls yourself; its peer traffic does
not go through Sol, Ares's web proxy or Tor. Starting a BitTorrent **download**
can upload pieces and disclose the host’s network address to swarm peers.

Paste one magnet per line (blank lines and comments are ignored), or choose
a `.torrent` file or text list in Studio. They are **staged paused**. Choose
Start for a selected transfer, or Pause to stop it. Ares requests a zero
seed ratio for normal downloading; Seed explicitly enables continued
sharing once complete, only for material you're authorized to redistribute.
This does not disable peer uploads during the download. Forget removes the
transfer from Transmission but leaves files in place. Completed audio is copied
into private Studio drafts, so pausing or forgetting doesn't delete drafts.
Ares doesn't bundle trackers, lists, Transmission, or a peer client.

```sh
ares torrent add authorized-magnets.txt
ares torrents
ares torrent start INFO_HASH
ares torrent pause INFO_HASH
ares torrent seed INFO_HASH
ares torrent forget INFO_HASH
```

Existing transfers are not stopped, deleted, or restarted as part of upgrading.
Check any legacy torrent already running in Transmission before assuming it is
paused or has the new seeding limit. The Library incoming-folder action does
not sweep operator torrent/download folders.


## Live Songs on an authorized host

Enter a query in Search. Normal submission searches your library and configured
catalogs. **Search YouTube Music** also sends that query from the host to
YouTube Music. The pinned yt-dlp YoutubeMusicSearchURL extractor uses
`https://music.youtube.com/search?q=…#songs` with flat metadata for up to 20
songs. Only the offered IDs are retained in memory for up to ten minutes.
There is no background query, public index, upload or listening history sent.

Use **Open in YouTube** for playback there. Only if permitted, check permission
for a single song and choose **Save & play**. The host requests original
audio only, checks the returned ID, verifies the audio container and stores
a private SolDrive copy. Replay reuses an exact source ID after hashing the
copy. This explicit save is independent of automatic Keep. No publication or
Studio draft is created. No cookies, optional runtimes or conversion tools are
provided. Unsupported, restricted, timed-out or unavailable audio can fail.
Search waits up to 15 seconds and saving up to 35 seconds on the host.
