#!/usr/bin/env bash
# Prepare a signed, offline release record from already-reviewed desktop bundles.
# This command never publishes, creates a key, or adds the Android APK to Sol.
set -euo pipefail
if [[ $# != 4 ]]; then
  echo "usage: $0 VERSION EXISTING_CHANNEL_KEY BUILD_DIRECTORY NEW_RECORD_FILE" >&2
  exit 2
fi
version=$1 key=$2 dir=$3 record=$4
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
[[ -f $key && ! -e $record && ! -L $record ]]
# Use a temporary file beside the output and link without overwriting, including on a race.
tmp=$(mktemp "$(dirname -- "$record")/.ares-record.XXXXXXXX")
trap 'rm -f -- "$tmp"' EXIT
args=()
for platform in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64; do
  bundle="$dir/ares-$platform.tar.gz"
  [[ -f $bundle && ! -L $bundle ]]
  manifest=$(tar -xOzf "$bundle" -- app.json)
  grep -Eq '^[[:space:]]*"id":[[:space:]]*"ares",' <<<"$manifest"
  [[ $(sed -nE 's/^[[:space:]]*"version":[[:space:]]*"([^"]+)".*/\1/p' <<<"$manifest") == "$version" ]]
  args+=(--artifact "$platform=$bundle")
done
"${SOL:-sol}" channel publish --key "$key" --app ares --version "$version" "${args[@]}" --out "$tmp" >/dev/null
ln -- "$tmp" "$record"
printf 'Signed record saved at %s; not published.\n' "$record"
