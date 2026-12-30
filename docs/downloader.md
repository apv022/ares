# Operator imports and the listener library

**Listeners** choose **This device** or **My Anchor**. The selected Ares node handles authorized song acquisition and album saves. The phone can run its own node. A paired listener has no access to the operator’s filesystem or downloader settings. See the [storage and playback guide](listening.md).

**Node operators** can prepare audio in **Studio → Operator imports** (creator
or both mode). Only an authenticated owner can queue work on that node. Import
only music you can download. Imports create unpublished drafts; the operator
must record the redistribution permission, select tracks for inclusion, then
separately publish a signed catalog. The downloader does not prove rights.

## Add audio by link

A staged Linux x86-64 host includes a [pinned helper](payload.md). Check
`ares downloader show`. An existing explicit operator override takes priority.
When listener playback needs yt-dlp, it uses the pinned helper on the selected node.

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

**Find in Library** filters saved music. Submitting a query in **Search** also requests online results, including YouTube Music songs, albums and artists. The selected node checks its music index and available catalogs alongside those requests. It can use yt-dlp’s flat search if song metadata is unavailable. The **YouTube** filter covers uploads beyond the music catalog. Use **Open in YouTube** where offered to open a result externally.

Only choose material you have permission to save. Playing an unsaved online song can start an audio acquisition, and the node may prepare upcoming tracks. Supported Linux x86-64 builds and Android’s **This device** include the pinned helper. The listener uses that helper independently of any custom Studio override. Source restrictions, unavailable formats, matching errors or network problems can prevent playback. There is no conversion fallback.

For **My Anchor**, the acquisition runs on the Anchor. Playback can begin from the growing file when its opening bytes can be decoded safely. Repeated requests for an active song use the same job. A matching saved file can be served directly by authenticated byte ranges. **Save album to My Anchor** writes completed tracks to the private library. This is separate from the bounded catalog cache and Studio drafts. See [offline copying](listening.md#make-a-separate-phone-copy) for the Android confirmation.

The optional **Timed lyrics from LRCLIB** setting can send the track title, artist, album and length to LRCLIB. Turn it off in **Settings → Playback** if you prefer to use local lyrics or lyrics already supplied with the song. Listening through a private Sol connection still allows the serving node to contact external services for searches, covers, lyrics and recommendations.
