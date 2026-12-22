#!/usr/bin/env bash
# Run before attestation on a Linux x86-64 builder. Never execute a downloaded
# build recipe before checking its digest against the reviewed input list.
set -euo pipefail
cd "$(dirname "$0")/../.."
root=$PWD
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
kit=build/ares-helper-sources.tar.gz
payload=cmd/ares/audio/runtime
test -s "$kit"
mkdir -p "$scratch/scripts/audio" "$scratch/docs"
for item in NEEDED NEEDED-qjs NOTICES README.md SHA256SUMS toolchain.txt docs/payload.md \
            Python-3.13.18.tar.xz yt_dlp-2026.12.12.tar.gz v0.18.0.tar.gz yt_dlp_ejs-0.9.0-py3-none-any.whl \
            scripts/audio/{pack.py,python.sh,qjs.sh} scripts/stage-audio-helper.sh; do
  tar -xOzf "$kit" "./$item" > "$scratch/$item"
  test -s "$scratch/$item"
done
(cd "$scratch" && sha256sum --strict -c "$root/scripts/audio/reviewed.sha256")
for item in docs/payload.md scripts/audio/{pack.py,python.sh,qjs.sh} scripts/stage-audio-helper.sh; do
  cmp "$scratch/$item" "$item"
done
cmp "$scratch/README.md" docs/payload.md
cmp "$scratch/NOTICES" "$payload/NOTICES"
cmp "$scratch/SHA256SUMS" "$payload/SHA256SUMS"
chmod +x "$scratch/scripts/stage-audio-helper.sh"
# Rebuild from only the supplied source kit. The staging script's local mode
# checks each archive digest and never falls back to a network download.
(cd "$scratch" && ARES_AUDIO_SOURCES="$scratch" bash scripts/stage-audio-helper.sh)
for item in python python._pth modules.zip NOTICES SHA256SUMS qjs; do
  cmp "$scratch/$payload/$item" "$payload/$item"
done
# This also checks the exact inventory, recipe, toolchain record and notices.
cmp "$scratch/$kit" "$kit"
python3 - "$payload" <<'PY'
from pathlib import Path
import sys
import tarfile
payload = Path(sys.argv[1])
with tarfile.open('build/ares-linux-amd64.tar.gz') as archive:
    binary = archive.extractfile('ares').read()
for name in ('python', 'python._pth', 'modules.zip', 'NOTICES', 'SHA256SUMS', 'qjs'):
    data = (payload / name).read_bytes()
    if not data or data not in binary:
        raise SystemExit('Linux archive lacks verified ' + name)
print('Verified source rebuild, notices and embedded Linux helper')
PY
