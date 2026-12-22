#!/usr/bin/env bash
# Disposable KVM fixture only. Build the pinned Sol module, never a release.
set -euo pipefail
: "${RUNNER_TEMP:?}" "${ANDROID_HOME:?}" "${JAVA_HOME:?}"
work=$(mktemp -d "$RUNNER_TEMP/paired.XXXXXX")
echo "$work" > "$RUNNER_TEMP/paired-path"
export GOFLAGS=-buildvcs=false
s=$(go list -m -f '{{.Dir}}' github.com/apv022/sol)
mkdir "$work/host-app" "$work/tc"
cp app.json icon.svg "$work/host-app/"
go build -trimpath -o "$work/host-app/ares" ./cmd/ares
(cd "$s" && go build -trimpath -o "$work/sol" ./cmd/sol)
ln -s "$JAVA_HOME" "$work/tc/jdk"
ln -s "$ANDROID_HOME" "$work/tc/sdk"
cp -r "$s/android" "$work/mobile"
chmod -R u+w "$work/mobile"
# Loopback via adb reverse only. Omit the optional Tor download and archive entry.
sed '/^  tor_for "/d;s@ lib/\$abi/libtor.so;@;@' "$s/android/build.sh" > "$work/mobile/loopback.sh"
! grep -q '^  tor_for "' "$work/mobile/loopback.sh" || exit 1
ABIS=x86_64 TC="$work/tc" SOL_SRC="$s" bash "$work/mobile/loopback.sh"
