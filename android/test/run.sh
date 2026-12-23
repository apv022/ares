#!/usr/bin/env bash
# Checks the phone's Sol Drive sender without a phone: plain Java, no Android SDK needed.
set -euo pipefail
cd "$(dirname "$0")/../.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
javac --release 11 -d "$out" android/app/src/main/java/io/solarae/ares/SongSender.java android/test/SongSenderTest.java
java -cp "$out" io.solarae.ares.SongSenderTest
