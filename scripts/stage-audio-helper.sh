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
cp scripts/audio/{python.sh,qjs.sh,pack.py} "$scratch/kit/scripts/audio/"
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
  case $name in
    *.whl) mkdir -p ejs && (cd ejs && python3 -I -m zipfile -e "../kit/$name" .) ;;
    *) tar xf "kit/$name" ;;
  esac
}
fetch https://www.python.org/ftp/python/3.13.18/Python-3.13.18.tar.xz abb0102e6d4ae027509bcb82327d9dd85515b44a3ba8ad538cfc5e9847029f68
fetch https://files.pythonhosted.org/packages/70/4b/123639aafe53ea7809ab37f48ffbaaa455335aa519f48d1bc255119a684b/yt_dlp-2026.12.12.tar.gz 972667be758bdcecc53a45bd8cadd16b90f36acc8d8e3678bda3edbb7fe44b0a
fetch https://github.com/quickjs-ng/quickjs/archive/refs/tags/v0.18.0.tar.gz 28bcd89aa3683fd2a946537e5ce3f11cc46b5cbf3383c7561aaef3df5ff9f1dd
fetch https://files.pythonhosted.org/packages/96/5b/283da7401a1450e3da44781dc95c6877ffb66769094e4cccf2a3f5443a66/yt_dlp_ejs-0.9.0-py3-none-any.whl 26645e3c6ef8cf9fe1ecd99fbbc56c4e2571ee00d0e405bf042b8ceeed55659b
bash kit/scripts/audio/python.sh >compile.log 2>&1 || { tail -40 compile.log; exit 1; }
bash kit/scripts/audio/qjs.sh >qjs.log 2>&1 || { tail -40 qjs.log; exit 1; }
python3 kit/scripts/audio/pack.py generated
readelf -d generated/python | sed -n 's/^.*(NEEDED).*\[\(.*\)\].*$/\1/p' | LC_ALL=C sort >kit/NEEDED
diff -u <(printf '%s\n' libc.so.6 libcrypto.so.3 libm.so.6 libssl.so.3 libz.so.1) kit/NEEDED
readelf -d generated/qjs | sed -n 's/^.*(NEEDED).*\[\(.*\)\].*$/\1/p' | LC_ALL=C sort >kit/NEEDED-qjs
diff -u <(printf '%s\n' libc.so.6 libm.so.6) kit/NEEDED-qjs
[[ $(env -i PATH='' generated/python -I -S -B -m yt_dlp --version) == 2026.12.12 ]]
env -i PATH='' generated/python -I -S -B -c 'import ssl,sys; assert len(sys.path)==1 and sys.path[0].endswith("/modules.zip")'
# QuickJS runs, yt-dlp's solver scripts load from the zip, and yt-dlp accepts QuickJS.
mkdir js-check
env -i PATH='' HOME="$PWD/js-check" generated/python -I -S -B - "$PWD/generated/qjs" "$PWD/js-check" <<'PY'
import pathlib, subprocess, sys
p = pathlib.Path(sys.argv[2]) / "t.js"
p.write_text("console.log(6*7)")
out = subprocess.run([sys.argv[1], "--script", str(p)], capture_output=True, text=True, timeout=20).stdout.strip()
assert out == "42", "QuickJS printed " + repr(out)
import yt_dlp_ejs, yt_dlp_ejs.yt.solver as s
assert len(s.core()) > 1000 and len(s.lib()) > 1000, "solver scripts missing"
from yt_dlp import YoutubeDL
info = YoutubeDL({"quiet": True, "js_runtimes": {"quickjs": {"path": sys.argv[1]}}})._js_runtimes["quickjs"].info
assert info and info.supported, "yt-dlp did not accept QuickJS"
print("ok", info.name + "-" + info.version, "solver", yt_dlp_ejs.version)
PY
cp generated/{SHA256SUMS,NOTICES} kit/
{ uname -sm; gcc --version; ld --version; python3 --version; openssl version; ldd --version; } >kit/toolchain.txt
tar --sort=name --mtime=@1704067200 --owner=0 --group=0 --numeric-owner -C kit -cf - . | gzip -n > "$root/build/ares-helper-sources.tar.gz"
mkdir -p "$root/cmd/ares/audio/runtime"
cp generated/{python,python._pth,modules.zip,NOTICES,SHA256SUMS,qjs} "$root/cmd/ares/audio/runtime/"
