# Audio fixtures

Original test tones generated with ffmpeg's `sine` source for this repository. They contain no
third-party recordings and are dedicated to the public domain (CC0 1.0): use them anywhere.

| File | Format | Length | Made with |
|---|---|---|---|
| `first-light.ogg` | Opus in Ogg, 24 kb/s | 12 s | 220 Hz + 330 Hz, faded |
| `harbor-drift.mp3` | MP3, 32 kb/s mono | 10 s | 261.63 Hz + 392 Hz, faded |
| `low-tide.flac` | FLAC 8 kHz mono | 6 s | 174.61 Hz, faded |
| `beep.wav` | PCM WAV 8 kHz mono | 2 s | 440 Hz |
| `youtube-style.m4a` | AAC 64 kb/s in fragmented DASH MP4 (brand `dash`, with `sidx`), like YouTube's audio format 140 | 12 s | 330 Hz; `ffmpeg -f lavfi -i sine=frequency=330:duration=12 -c:a aac -b:a 64k -ac 2 -f mp4 -movflags dash+global_sidx -brand dash` |

Regenerate with `scripts/make-fixtures.sh` (needs ffmpeg; only used to make these files, never at run time).

`../art/cover.png` is a 256 px cover drawn with Python's Pillow for this repository, also CC0 1.0.
