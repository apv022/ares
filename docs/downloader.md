# Library folder, torrents, downloader and search program

Ares keeps your music in one folder on the machine that runs it, sorted as
`Artist/Album/NN Title.ext`. By default this is `library` inside the Ares data
folder. Change it on that machine with `ares library dir /path` (or
`ares library dir default`).

Four things fill it:

1. **Keep what you play** (on by default). Each track you play from an artist's
   catalog is copied in after its SHA-256 matches the signed catalog. A kept
   copy plays when the artist is offline, and is checked again whenever the file
   changes on disk. Turn it off in Settings → Library and downloads.
2. **Your own files.** Drop audio on Library → Downloads → Add music, or put
   files in the `.incoming` folder inside the library folder and choose
   *Import the incoming folder* (or run `ares library import`). FLAC tags label
   the track; otherwise the folder and file names do (`Artist - Album/03 Title.flac`).
3. **Torrent lists**, through a [Transmission](https://transmissionbt.com/)
   daemon on the same machine. Ares never runs BitTorrent itself.
4. **A downloader and a search program** that you choose, using yt-dlp's
   command syntax. Ares ships neither and names no site.

**Format:** with *FLAC only* selected (`ares set --keep-format lossless`), only
FLAC and WAV are kept or imported, and the downloader is asked for
`--audio-format flac`. *Any format* keeps MP3, Ogg and M4A too.

Use torrents, the downloader and the search program only for music you're
allowed to download, such as Creative Commons releases.

## Torrent lists

Start Transmission with RPC on loopback, then in Settings → Library and
downloads → Torrent lists, enter its address, for example
`http://127.0.0.1:9091/transmission/rpc`, plus a user name and password if you set
them. Or use the command line:

```sh
ares set --torrent-rpc http://127.0.0.1:9091/transmission/rpc --torrent-user me --torrent-pass secret
```

Only loopback `http` addresses are accepted. The password is never shown back
or exported.

A torrent list is a text file with one magnet link per line. Blank lines and
lines starting with `#` are skipped. Drop the file (or `.torrent` files) on
Add music, paste the links, or:

```sh
ares torrent add my-list.txt
ares torrents
```

Each torrent downloads into its own folder under `.incoming/torrents`. When it
finishes, Ares imports the audio (checking every 30 seconds while the app runs,
or whenever you open Downloads).

## The downloader

Any executable that accepts yt-dlp's options works: yt-dlp itself or your own
script. Ares runs it like this, with no shell, a 30-minute limit, at most two at
once, and only `PATH`, `HOME` and `LANG` in its environment:

```
PROGRAM -x --audio-format best --no-playlist --no-progress \
  -o "DIR/%(artist,uploader)s - %(album,playlist_title)s/%(track_number)02d %(title)s.%(ext)s" -- LINK
```

- `--audio-format` is `flac` when FLAC only is selected.
- Write audio files under the `-o` path. Fill fields you don't know with `NA`,
  like yt-dlp does. Ares drops `NA` when it labels the track.
- The link always comes after `--`. Only `http` and `https` links are passed.
- Ares imports whatever audio lands there, even if the program exits with an
  error, and keeps the last 16 KB of its output for the job list.

Set it on the machine running Ares (the browser and Sol agents can't change it):

```sh
chmod +x ~/bin/my-downloader
ares downloader set ~/bin/my-downloader
ares downloader show
ares download https://example.org/some-album
ares downloads
```

The program must be a regular executable file that isn't writable by everyone.

### Sample script

This fetches a direct link to an audio file into the folder Ares asked for:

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

## The search program

Library → Downloads → Add music shows a search box once a search program is set.
Ares runs it the way yt-dlp searches:

```
PROGRAM --flat-playlist --dump-json --no-warnings -- "KEY10:your search"
```

`KEY` is yours to choose, and the number is how many results to return. The
program prints one JSON object per line (or one object with an `entries`
array, like `yt-dlp -J`). Ares reads these yt-dlp fields:

| Field | Used as |
| --- | --- |
| `track` or `title` | Title |
| `artist`, `creator`, `uploader` or `channel` | Artist |
| `album` | Album |
| `duration` | Length in seconds |
| `webpage_url`, `original_url` or `url` | The link handed to the downloader |

Only `http` and `https` links are shown. Thumbnails are ignored, so the browser
never contacts a third party. *Get* on a result runs the downloader for its link.

```sh
ares search-source set ~/bin/my-search --key mykey
ares find "artist name album"
ares search-source clear
```
