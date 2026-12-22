#!/bin/sh
# Regenerates fixtures/audio: original sine-tone test files (CC0). Needs ffmpeg.
set -eu
cd "$(dirname "$0")/../fixtures/audio"
q="-hide_banner -loglevel error -y"
ffmpeg $q -f lavfi -i "sine=frequency=220:duration=12,aformat=channel_layouts=mono" -f lavfi -i "sine=frequency=330:duration=12" \
  -filter_complex "[0][1]amix=inputs=2,volume=0.6,afade=t=in:d=1,afade=t=out:st=11:d=1" -c:a libopus -b:a 24k first-light.ogg
ffmpeg $q -f lavfi -i "sine=frequency=261.63:duration=10" -f lavfi -i "sine=frequency=392:duration=10" \
  -filter_complex "[0][1]amix=inputs=2,volume=0.6,afade=t=in:d=1,afade=t=out:st=9:d=1" -ac 1 -c:a libmp3lame -b:a 32k harbor-drift.mp3
ffmpeg $q -f lavfi -i "sine=frequency=174.61:duration=6" -af "volume=0.5,afade=t=in:d=1,afade=t=out:st=5:d=1" -ac 1 -ar 8000 -sample_fmt s16 -c:a flac low-tide.flac
ffmpeg $q -f lavfi -i "sine=frequency=440:duration=2" -ac 1 -ar 8000 -c:a pcm_s16le beep.wav
ffmpeg $q -f lavfi -i "sine=frequency=330:duration=12" -c:a aac -b:a 64k -ac 2 -f mp4 -movflags dash+global_sidx -brand dash -map_metadata -1 -fflags +bitexact -flags:a +bitexact youtube-style.m4a
ffmpeg $q -f lavfi -i "sine=frequency=590:duration=3" -c:a libmp3lame -q:a 4 vbr.mp3
ffmpeg $q -f lavfi -i "color=c=blue:s=64x64:d=1" -f lavfi -i "sine=duration=1" -c:v mpeg4 -c:a aac ../video-rejected.mp4
