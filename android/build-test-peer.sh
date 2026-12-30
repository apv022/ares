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
# Replace only the embedded helper data in a scratch checkout. The real
# interpreter is built and tested separately by the host job.
mkdir "$work/src"
git archive HEAD | tar -x -C "$work/src"
runtime="$work/src/cmd/ares/audio/runtime"
mkdir "$runtime"
{
  echo '#!/bin/sh'
  printf "work='%s'\n" "$work"
  cat android/songs-fixture.sh
} > "$runtime/python"
(
  cd "$runtime"
  touch python._pth modules.zip NOTICES qjs
  sha256sum python python._pth modules.zip NOTICES qjs > SHA256SUMS
)
# Only the local calibration album answers here. Other searches use the fixture above.
(cd "$work/src" && go build -trimpath -ldflags "-X github.com/apv022/ares/internal/node.fixtureYTMURL=http://127.0.0.1:8971/paired/" -o "$work/host-app/ares" ./cmd/ares)
(cd "$s" && go build -trimpath -o "$work/sol" ./cmd/sol)
ln -s "$JAVA_HOME" "$work/tc/jdk"
ln -s "$ANDROID_HOME" "$work/tc/sdk"
cp -r "$s/android" "$work/mobile"
chmod -R u+w "$work/mobile"
# Loopback via adb reverse only. Omit the optional Tor download and archive entry.
sed '/^  tor_for "/d;s@ lib/\$abi/libtor.so;@;@' "$s/android/build.sh" > "$work/mobile/loopback.sh"
! grep -q '^  tor_for "' "$work/mobile/loopback.sh" || exit 1
ABIS=x86_64 TC="$work/tc" SOL_SRC="$s" bash "$work/mobile/loopback.sh"

# Offline browser role holder verifies the outgoing intent, without fetching it.
bt="$ANDROID_HOME/build-tools/35.0.0"
jar="$ANDROID_HOME/platforms/android-35/android.jar"
mkdir "$work/receiver"
javac --release 11 -classpath "$jar" -d "$work/receiver" android/testbrowser/Receiver.java
(
  cd "$work/receiver"
  "$bt/d8" --lib "$jar" --min-api 26 --output . io/ares/testbrowser/Receiver.class
)
"$bt/aapt2" link -I "$jar" --manifest android/testbrowser/AndroidManifest.xml -o "$work/test.apk"
zip -qj "$work/test.apk" "$work/receiver/classes.dex"
"$bt/zipalign" 4 "$work/test.apk" "$work/aligned.apk"
"$bt/apksigner" sign --ks "$work/tc/debug.keystore" --ks-pass pass:android \
  --out "$work/receiver.apk" "$work/aligned.apk"
