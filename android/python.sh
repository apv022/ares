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
mkdir -p "$out/assets/python"
cp "$work/target-3.13.16-0-stdlib-pyc.zip" "$out/assets/python/stdlib.zip"
cat "$root/android/licenses/README.md" "$root/android/licenses/CHAQUOPY-LICENSE.txt" "$root/android/licenses/PYTHON-LICENSE.txt" > "$out/assets/python/NOTICES"
tar -xzf "$work/yt_dlp-2026.12.12.tar.gz" -C "$work"
{ printf '\n\n==== yt-dlp ====\n'; cat "$work/yt_dlp-2026.12.12/LICENSE"; } >> "$out/assets/python/NOTICES"
(cd "$work/yt_dlp-2026.12.12" && find yt_dlp -name '*.py' ! -path '*/__pyinstaller/*' | LC_ALL=C sort | zip -q -X -@ "$out/assets/python/yt-dlp.zip")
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
done
