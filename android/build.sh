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
CGO_ENABLED=1 GOOS=android GOARCH=arm64 CC="$clang/aarch64-linux-android23-clang" \
  go build -trimpath -buildmode=c-shared -o "$temp/lib/arm64-v8a/libares.so" ./android/runtime
CGO_ENABLED=1 GOOS=android GOARCH=amd64 CC="$clang/x86_64-linux-android23-clang" \
  go build -trimpath -buildmode=c-shared -o "$temp/lib/x86_64/libares.so" ./android/runtime
"$tools/aapt2" compile --dir "$src/res" -o "$temp/res.zip"
"$tools/aapt2" link -I "$jar" --manifest "$src/AndroidManifest.xml" --version-name "$version" --version-code "$code" \
  -o "$temp/packed.apk" "$temp/res.zip"
javac --release 8 -classpath "$jar" -d "$temp/class" "$src/java/io/solarae/ares/MainActivity.java"
"$tools/d8" --lib "$jar" --min-api 23 --output "$temp/dex" "$temp"/class/io/solarae/ares/*.class
rm -f "$temp"/lib/*/*.h
(cd "$temp/dex"; zip -q "$temp/packed.apk" classes.dex)
(cd "$temp"; zip -q -0 packed.apk lib/{arm64-v8a,x86_64}/libares.so)
mkdir -p "$(dirname "$out")"
"$tools/zipalign" -P 16 -f 4 "$temp/packed.apk" "$out"
