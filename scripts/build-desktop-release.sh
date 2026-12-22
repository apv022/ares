#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?usage: scripts/build-desktop-release.sh VERSION}
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
# Build from the committed source, changing only the embedded release version in a disposable copy.
git archive HEAD | tar -x -C "$scratch"
sed -i "s/^var Version = \"[^\"]*\"$/var Version = \"$version\"/" "$scratch/ares.go"
grep -qx "var Version = \"$version\"" "$scratch/ares.go"
sed -i "s/^  \"version\": \"[^\"]*\"/  \"version\": \"$version\"/" "$scratch/app.json"
mkdir -p build
out=$(realpath build)
cd "$scratch"
scripts/stage-audio-helper.sh
if [[ -f "$out/../cmd/ares/audio/runtime/SHA256SUMS" ]]; then
  cmp "$out/../cmd/ares/audio/runtime/SHA256SUMS" cmd/ares/audio/runtime/SHA256SUMS || { echo "Clean helper rebuild differs from tested payload" >&2; exit 1; }
fi
cp build/ares-helper-sources.tar.gz "$out/"
mkdir bundle
cp app.json icon.svg bundle/
for os in linux darwin; do
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -buildvcs=false -trimpath -o bundle/ares ./cmd/ares
    tar -czf "$out/ares-$os-$arch.tar.gz" -C bundle app.json ares icon.svg
  done
done
