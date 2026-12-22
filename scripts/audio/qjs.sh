# QuickJS (quickjs-ng 0.18.0, MIT): the qjs command line yt-dlp runs its YouTube challenge
# solver with. Without a JavaScript runtime yt-dlp falls back to one client that YouTube
# refuses (HTTP 403). Upstream source is unchanged; this builds the same files as the
# Android app (android/python.sh).
set -e
export SOURCE_DATE_EPOCH=1704067200 LC_ALL=C
cd quickjs-0.18.0
gcc -O2 -g0 -ffile-prefix-map="$PWD"=/usr/src/ares -D_GNU_SOURCE -I. \
  qjs.c gen/repl.c gen/standalone.c quickjs.c libregexp.c libunicode.c dtoa.c quickjs-libc.c \
  -lm -ldl -lpthread -o qjs
strip --strip-unneeded qjs
