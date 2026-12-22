#!/usr/bin/env bash
# Build on Linux x86-64 only. Rebuild offline with ARES_AUDIO_SOURCES pointing
# to the extracted source kit. The installed host never runs this script.
set -euo pipefail
cd "$(dirname "$0")/.."
[[ $(uname -sm) == 'Linux x86_64' ]] || { echo 'Build the Linux helper on Linux x86-64.' >&2; exit 1; }
root=$PWD
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
mkdir -p "$scratch/kit/scripts/audio" "$root/build"
cp scripts/audio/{python.sh,pack.py} "$scratch/kit/scripts/audio/"
cp scripts/stage-audio-helper.sh "$scratch/kit/scripts/"
cp docs/payload.md "$scratch/kit/README.md"
mkdir -p "$scratch/kit/docs"
cp docs/payload.md "$scratch/kit/docs/"
cd "$scratch"
fetch() {
  local name=${1##*/}
  if [[ -n ${ARES_AUDIO_SOURCES:-} ]]; then
    cp "$ARES_AUDIO_SOURCES/$name" "kit/$name"
  else
    curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' "$1" -o "kit/$name"
  fi
  printf '%s  %s\n' "$2" "kit/$name" | sha256sum -c -
  tar xf "kit/$name"
}
fetch https://www.python.org/ftp/python/3.13.18/Python-3.13.18.tar.xz abb0102e6d4ae027509bcb82327d9dd85515b44a3ba8ad538cfc5e9847029f68
fetch https://files.pythonhosted.org/packages/70/4b/123639aafe53ea7809ab37f48ffbaaa455335aa519f48d1bc255119a684b/yt_dlp-2026.12.12.tar.gz 972667be758bdcecc53a45bd8cadd16b90f36acc8d8e3678bda3edbb7fe44b0a
bash kit/scripts/audio/python.sh >compile.log 2>&1 || { tail -40 compile.log; exit 1; }
python3 kit/scripts/audio/pack.py generated
readelf -d generated/python | sed -n 's/^.*(NEEDED).*\[\(.*\)\].*$/\1/p' | LC_ALL=C sort >kit/NEEDED
diff -u <(printf '%s\n' libc.so.6 libcrypto.so.3 libm.so.6 libssl.so.3 libz.so.1) kit/NEEDED
[[ $(env -i PATH='' generated/python -I -S -B -m yt_dlp --version) == 2026.12.12 ]]
env -i PATH='' generated/python -I -S -B -c 'import ssl,sys; assert len(sys.path)==1 and sys.path[0].endswith("/modules.zip")'
cp generated/{SHA256SUMS,NOTICES} kit/
{ uname -sm; gcc --version; ld --version; python3 --version; openssl version; ldd --version; } >kit/toolchain.txt
tar --sort=name --mtime=@1704067200 --owner=0 --group=0 --numeric-owner -C kit -cf - . | gzip -n > "$root/build/ares-helper-sources.tar.gz"
mkdir -p "$root/cmd/ares/audio/runtime"
cp generated/{python,python._pth,modules.zip,NOTICES,SHA256SUMS} "$root/cmd/ares/audio/runtime/"
