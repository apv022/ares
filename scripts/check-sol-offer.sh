#!/usr/bin/env bash
# Checks a release folder the way Sol's release check does (sol/cmd/releasecheck): the offer
# is signed by the publisher Sol pins for Ares, names this version, lists exactly the APK,
# the four desktop bundles and SHA256SUMS at their GitHub addresses with matching digests,
# and SHA256SUMS covers every other file.
#   scripts/check-sol-offer.sh SOLDIR VERSION DIR [THROWAWAY_FINGERPRINT]
# With a fingerprint (CI only), a copy of Sol's check trusts that throwaway publisher for
# Ares instead, so the shape is tested without the real key.
set -euo pipefail
soldir=$1 version=$2 dir=$3 pin=${4:-}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp -r "$soldir/." "$work/sol"
if [[ -n $pin ]]; then
  [[ $pin =~ ^[a-z2-7]{52}$ ]]
  f="$work/sol/internal/daemon/latest.go"
  # A Sol that already trusts the real Ares key: put the throwaway key in its place.
  awk -v pin="$pin" '/^var publisher = map/{inmap=1} inmap && /^\t"ares":/{next} {print} inmap && /^var publisher = map/{printf "\t\"ares\": \"%s\",\n", pin} inmap && /^}/{inmap=0}' "$f" > "$f.new" && mv "$f.new" "$f"
fi
# Only the publisher map counts: Sol also names Ares in other maps (its Android package).
awk '/^var publisher = map/,/^}/' "$work/sol/internal/daemon/latest.go" | grep -q '"ares":' || { echo "This Sol doesn't trust an Ares publisher yet."; exit 1; }
(cd "$work/sol" && GOWORK=off go build -o "$work/releasecheck" ./cmd/releasecheck)
"$work/releasecheck" ares "$version" "$dir"
