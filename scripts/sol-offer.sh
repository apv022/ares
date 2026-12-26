#!/usr/bin/env bash
# Signs the Sol update offer (sol-channel.bin) for a release, the way Sol's own apps do
# (sol/scripts/release/prepare): the APK, the four desktop bundles and SHA256SUMS, each with
# its one GitHub download address. Sol's updater installs only offers signed with the key it
# trusts for Ares.
#   scripts/sol-offer.sh SOLBIN KEYFILE VERSION DIR
set -euo pipefail
sol=$1 key=$2 version=$3 dir=$4
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
base="https://github.com/apv022/ares/releases/download/v$version"
# Every bundle holds app.json at its root, saying id ares and this version: Sol refuses
# an offer whose bundle says otherwise.
for t in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64; do
  tar xOzf "$dir/ares-$t.tar.gz" app.json | python3 -c 'import sys, json; m = json.load(sys.stdin); assert m["id"] == "ares" and m["version"] == sys.argv[1] and m["updates"] == dict(method="github-channel", repository="apv022/ares", format="sol-app", publisher="xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa"), m' "$version"
done
args=(--artifact "android-arm64=$dir/ares.apk" --mirror "android-arm64=$base/ares.apk"
      --artifact "checksums=$dir/SHA256SUMS" --mirror "checksums=$base/SHA256SUMS")
for t in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64; do
  args+=(--artifact "$t=$dir/ares-$t.tar.gz" --mirror "$t=$base/ares-$t.tar.gz")
done
"$sol" channel publish --key "$key" --app ares --version "$version" "${args[@]}" --out "$dir/sol-channel.bin" >/dev/null
test -s "$dir/sol-channel.bin"
