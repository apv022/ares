#!/usr/bin/env bash
# Stages yt-dlp for phone-only mode into an APK build folder: CPython 3.13 for Android
# (Chaquopy's MIT-licensed target build of upstream CPython, from Maven Central), the same
# yt-dlp source release the desktop helper uses, and a small launcher compiled here.
#   android/python.sh CLANG_DIR OUT_DIR
# OUT_DIR gets lib/<abi>/*.so (installed by Android, run from its native library folder) and
# assets/python/* (unpacked into app storage on first start). Every download is pinned by
# SHA-256. Set ARES_ANDROID_PYTHON_SOURCES to a folder holding the files to build offline.
set -euo pipefail
clang=${1:?usage: android/python.sh CLANG_DIR OUT_DIR}
out=${2:?usage: android/python.sh CLANG_DIR OUT_DIR}
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
maven=https://repo1.maven.org/maven2/com/chaquo/python/target/3.13.16-0
fetch() {
  local url=$1 sum=$2 name=${1##*/}
  if [[ -n ${ARES_ANDROID_PYTHON_SOURCES:-} ]]; then cp "$ARES_ANDROID_PYTHON_SOURCES/$name" "$work/$name"
  else curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' "$url" -o "$work/$name"; fi
  printf '%s  %s\n' "$sum" "$work/$name" | sha256sum -c - >/dev/null
}
fetch "$maven/target-3.13.16-0-arm64-v8a.zip" fae8cfd4d3910b6f978b22279fe820c0c6ba49d0ea20f7b106aa6130f1c8f355
fetch "$maven/target-3.13.16-0-x86_64.zip" 77a6a3325aff0a171c36c11c8c3b2204a53783a3d42c29cff10a5ddecee5bfb6
fetch "$maven/target-3.13.16-0-stdlib-pyc.zip" 170942687a810350589202a65b4ee3b4b4c6344c5ddd750cdef35ab6cb727066
fetch https://files.pythonhosted.org/packages/70/4b/123639aafe53ea7809ab37f48ffbaaa455335aa519f48d1bc255119a684b/yt_dlp-2026.12.12.tar.gz 972667be758bdcecc53a45bd8cadd16b90f36acc8d8e3678bda3edbb7fe44b0a
# YouTube's player hides its audio links behind JavaScript challenges. Without a JavaScript
# runtime yt-dlp falls back to a single player client whose links YouTube now often refuses
# (HTTP 403). QuickJS (quickjs-ng, MIT) runs yt-dlp's challenge solver from yt-dlp-ejs
# (Unlicense, MIT and ISC parts), the way yt-dlp documents for QuickJS.
fetch https://github.com/quickjs-ng/quickjs/archive/refs/tags/v0.18.0.tar.gz 28bcd89aa3683fd2a946537e5ce3f11cc46b5cbf3383c7561aaef3df5ff9f1dd
fetch https://files.pythonhosted.org/packages/96/5b/283da7401a1450e3da44781dc95c6877ffb66769094e4cccf2a3f5443a66/yt_dlp_ejs-0.9.0-py3-none-any.whl 26645e3c6ef8cf9fe1ecd99fbbc56c4e2571ee00d0e405bf042b8ceeed55659b
mkdir -p "$out/assets/python"
cp "$work/target-3.13.16-0-stdlib-pyc.zip" "$out/assets/python/stdlib.zip"
cat "$root/android/licenses/README.md" "$root/android/licenses/CHAQUOPY-LICENSE.txt" "$root/android/licenses/PYTHON-LICENSE.txt" > "$out/assets/python/NOTICES"
tar -xzf "$work/yt_dlp-2026.12.12.tar.gz" -C "$work"
{ printf '\n\n==== yt-dlp ====\n'; cat "$work/yt_dlp-2026.12.12/LICENSE"; } >> "$out/assets/python/NOTICES"
(cd "$work/yt_dlp-2026.12.12" && find yt_dlp -name '*.py' ! -path '*/__pyinstaller/*' | LC_ALL=C sort | zip -q -X -@ "$out/assets/python/yt-dlp.zip")
mkdir "$work/ejs" && (cd "$work/ejs" && unzip -q "$work/yt_dlp_ejs-0.9.0-py3-none-any.whl")
(cd "$work/ejs" && find yt_dlp_ejs -type f \( -name '*.py' -o -name '*.js' \) | LC_ALL=C sort | zip -q -X -@ "$out/assets/python/yt-dlp.zip")
# Release and CI builds already have the pinned, isolated Linux interpreter.
# A standalone APK build without that tool still runs the original sources.
compiler="$root/cmd/ares/audio/runtime"
if [[ -x $compiler/python ]]; then
  (cd "$compiler" && sha256sum --quiet -c SHA256SUMS)
  "$compiler/python" -I -S -B "$root/android/cache_modules.py" "$out/assets/python"
fi
{ printf '\n\n==== yt-dlp-ejs ====\n'; cat "$work/ejs/yt_dlp_ejs-0.9.0.dist-info/licenses/LICENSE"; } >> "$out/assets/python/NOTICES"
tar -xzf "$work/v0.18.0.tar.gz" -C "$work"
qjs=$work/quickjs-0.18.0
{ printf '\n\n==== QuickJS (quickjs-ng 0.18.0) ====\n'; cat "$qjs/LICENSE"; } >> "$out/assets/python/NOTICES"
for pair in arm64-v8a:aarch64 x86_64:x86_64; do
  abi=${pair%%:*} cpu=${pair##*:}
  t=$work/$abi
  mkdir -p "$t" "$out/lib/$abi"
  (cd "$t" && unzip -q "$work/target-3.13.16-0-$abi.zip")
  for lib in libpython3.13.so libssl_python.so libcrypto_python.so libsqlite3_python.so; do
    cp "$t/jniLibs/$abi/$lib" "$out/lib/$abi/"
  done
  "$clang/$cpu-linux-android24-clang" -O2 -fPIE -pie -I"$t/include/python3.13" "$root/android/launcher/pylaunch.c" \
    -L"$t/jniLibs/$abi" -lpython3.13 -Wl,-rpath,'$ORIGIN' -o "$out/lib/$abi/libpylaunch.so"
  (cd "$t/lib-dynload/$abi" && find . -name '*.so' | LC_ALL=C sort | zip -q -X -@ "$out/assets/python/lib-dynload-$abi.zip")
  # The qjs command line, installed like the launcher so Android lets the app run it.
  "$clang/$cpu-linux-android24-clang" -O2 -fPIE -pie -D_GNU_SOURCE -I"$qjs" \
    "$qjs/qjs.c" "$qjs/gen/repl.c" "$qjs/gen/standalone.c" "$qjs/quickjs.c" "$qjs/libregexp.c" \
    "$qjs/libunicode.c" "$qjs/dtoa.c" "$qjs/quickjs-libc.c" -lm -ldl -o "$out/lib/$abi/libqjs.so"
done
