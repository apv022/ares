#!/usr/bin/env bash
set -euo pipefail
: "${RUNNER_TEMP:?Run from GitHub Actions}" "${GITHUB_PATH:?Run from GitHub Actions}" "${GITHUB_ENV:?Run from GitHub Actions}"
sdk="$RUNNER_TEMP/ares-android-sdk"
mkdir -p "$sdk/cmdline-tools"
archive="$RUNNER_TEMP/ares-android-tools.zip"
curl --fail --silent --show-error -L --retry 3 --proto '=https' --proto-redir '=https' \
  https://dl.google.com/android/repository/commandlinetools-linux-11076708_latest.zip -o "$archive"
printf '%s  %s\n' '2d2d50857e4eb553af5a6dc3ad507a17adf43d115264b1afc116f95c92e5e258' "$archive" | sha256sum -c -
unzip -q "$archive" -d "$sdk/cmdline-tools"
mv "$sdk/cmdline-tools/cmdline-tools" "$sdk/cmdline-tools/latest"
manager="$sdk/cmdline-tools/latest/bin/sdkmanager"
# yes receives SIGPIPE when sdkmanager has read every response; keep sdkmanager's result.
( set +o pipefail; yes | "$manager" --sdk_root="$sdk" --licenses >/dev/null )
"$manager" --sdk_root="$sdk" "$@"
printf 'ANDROID_HOME=%s\nANDROID_SDK_ROOT=%s\n' "$sdk" "$sdk" >> "$GITHUB_ENV"
printf '%s\n' "$sdk/cmdline-tools/latest/bin" "$sdk/platform-tools" >> "$GITHUB_PATH"
