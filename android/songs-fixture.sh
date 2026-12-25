#!/bin/sh
# This executable only goes into the disposable CI host build. No network.
set -eu
test "$1" = -I && test "$5" = yt_dlp
for last; do :; done
# Ares warms yt-dlp's cache with a lookup that downloads nothing (starttime.go).
for arg; do
  if [ "$arg" = --simulate ]; then echo warm >> "$work/requests"; exit 0; fi
done
case "$last" in
  'https://music.youtube.com/search?q=Harbor#songs')
    echo search >> "$work/requests"
    echo '{"entries":[{"id":"testAudio01","title":"Harbor","artist":"Fixture Singer"}]}' ;;
  'https://music.youtube.com/watch?v=testAudio01')
    echo audio >> "$work/requests"
    /bin/cp "$work/original.wav" "Harbor.wav"
    echo testAudio01 ;;
  *) exit 1 ;;
esac
