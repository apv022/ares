#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?usage: android/build.sh VERSION OUTPUT_APK}
out=${2:?usage: android/build.sh VERSION OUTPUT_APK}
[[ $version =~ ^(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$ ]] || { echo "Invalid APK version" >&2; exit 1; }
code=$((BASH_REMATCH[1]*1000000+BASH_REMATCH[2]*1000+BASH_REMATCH[3]+1))
(( code <= 2100000000 ))
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:?Set ANDROID_HOME to the Android SDK}}
sdk=$(realpath "$sdk")
tools=$sdk/build-tools/35.0.0
jar=$sdk/platforms/android-35/android.jar
clang=$sdk/ndk/28.2.13676358/toolchains/llvm/prebuilt/linux-x86_64/bin
src=android/app/src/main
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
mkdir -p "$temp"/{class,dex,lib/arm64-v8a,lib/x86_64}
# ARES_GO_X adds -X settings to the Go build; CI uses it only for its test APK (see
# android-ci.yml), never for a release.
CGO_ENABLED=1 GOOS=android GOARCH=arm64 CC="$clang/aarch64-linux-android23-clang" \
  go build -trimpath -ldflags="-s -w -X github.com/apv022/ares.Version=$version ${ARES_GO_X:-}" -buildmode=c-shared -o "$temp/lib/arm64-v8a/libares.so" ./android/runtime
CGO_ENABLED=1 GOOS=android GOARCH=amd64 CC="$clang/x86_64-linux-android23-clang" \
  go build -trimpath -ldflags="-s -w -X github.com/apv022/ares.Version=$version ${ARES_GO_X:-}" -buildmode=c-shared -o "$temp/lib/x86_64/libares.so" ./android/runtime
# Phone-only mode: yt-dlp with its interpreter (see android/python.sh). ARES_ANDROID_PYTHON=0
# builds the listener-only app.
assets=()
if [[ ${ARES_ANDROID_PYTHON:-1} != 0 ]]; then
  android/python.sh "$clang" "$temp/py"
  cp "$temp"/py/lib/arm64-v8a/*.so "$temp/lib/arm64-v8a/"
  cp "$temp"/py/lib/x86_64/*.so "$temp/lib/x86_64/"
  assets=(-A "$temp/py/assets")
fi
"$tools/aapt2" compile --dir "$src/res" -o "$temp/res.zip"
# ARES_DEBUGGABLE=1 only for the CI test APK, so the emulator test can place songs in the
# app's own folder (run-as). Release builds never set it.
manifest=$src/AndroidManifest.xml
test_sources=()
if [[ ${ARES_DEBUGGABLE:-0} == 1 ]]; then
  manifest="$temp/AndroidManifest.xml"
  sed '/<\/application>/i\    <receiver android:name=".SessionProbe" android:exported="true" android:permission="android.permission.DUMP"/>' "$src/AndroidManifest.xml" > "$manifest"
  test_sources=(android/test/SessionProbe.java)
fi
debug=()
[[ ${ARES_DEBUGGABLE:-0} == 1 ]] && debug=(--debug-mode)
"$tools/aapt2" link -I "$jar" --manifest "$manifest" --java "$temp" --version-name "$version" --version-code "$code" "${debug[@]}" \
  "${assets[@]}" -o "$temp/packed.apk" "$temp/res.zip"
javac --release 8 -classpath "$jar" -d "$temp/class" "$src"/java/io/solarae/ares/*.java "$temp/io/solarae/ares/R.java" "${test_sources[@]}"
"$tools/d8" --lib "$jar" --min-api 23 --output "$temp/dex" "$temp"/class/io/solarae/ares/*.class
rm -f "$temp"/lib/*/*.h
(cd "$temp/dex"; zip -q "$temp/packed.apk" classes.dex)
# Native libraries compress well, and Android unpacks them at install (extractNativeLibs).
(cd "$temp"; zip -q -9 packed.apk lib/{arm64-v8a,x86_64}/libares.so)
(cd "$temp"; shopt -s nullglob; py=(lib/*/libpython3.13.so lib/*/lib*_python.so lib/*/libpylaunch.so lib/*/libqjs.so); (( ${#py[@]} )) && zip -q -9 packed.apk "${py[@]}" || true)
mkdir -p "$(dirname "$out")"
"$tools/zipalign" -P 16 -f 4 "$temp/packed.apk" "$out"
