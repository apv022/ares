#!/bin/sh
# This executable only goes into the disposable CI host build. No network.
set -eu
test "$1" = -I && test "$5" = yt_dlp
for last; do :; done
case "$last" in
  'https://music.youtube.com/watch?v=signal0000'[12])
    if [ -f "$work/origin-off" ]; then echo origin-off >> "$work/requests"; exit 1; fi ;;
esac
# Ares warms yt-dlp's cache with a lookup that downloads nothing (starttime.go).
# Songs looked up ahead (prepare.go) download nothing either; this stand-in writes no
# details, so the tap downloads as usual.
for arg; do
  if [ "$arg" = --simulate ]; then echo warm >> "$work/requests"; exit 0; fi
  if [ "$arg" = --write-info-json ]; then info=1; fi
  if [ "$arg" = --skip-download ]; then skip=1; fi
done
if [ "${skip:-}" = 1 ] && [ "${info:-}" = 1 ]; then echo prepare >> "$work/requests"; exit 0; fi
case "$last" in
  'https://music.youtube.com/search?q=Harbor#songs')
    echo search >> "$work/requests"
    echo '{"entries":[{"id":"testAudio01","title":"Harbor","artist":"Fixture Singer"}]}' ;;
  'https://music.youtube.com/watch?v=testAudio01')
    echo audio >> "$work/requests"
    echo '{"id":"testAudio01","title":"Harbor","artist":"Fixture Singer","ext":"wav"}' > Harbor.info.json
    head -c 720000 "$work/original.wav" > Harbor.wav.part
    i=0
    while [ ! -f "$work/finish-audio" ]; do
      i=$((i+1)); [ "$i" -lt 45 ] || exit 1
      sleep 1
    done
    tail -c +720001 "$work/original.wav" >> Harbor.wav.part
    mv Harbor.wav.part Harbor.wav
    echo testAudio01 ;;
  'https://music.youtube.com/watch?v=signal0000'[12])
    i=${last#*signal0000}
    echo "signal$i" >> "$work/requests"
    mkdir -p "Test Lab - Calibration"
    f="Test Lab - Calibration/0$i Signal $i"
    printf '{"id":"signal0000%s","title":"Signal %s","artist":"Test Lab","album":"Calibration","ext":"wav"}\n' "$i" "$i" > "$f.info.json"
    /bin/cp "$work/signal$i.wav" "$f.wav"
    echo "signal0000$i" ;;
  *) exit 1 ;;
esac
