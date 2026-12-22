#!/usr/bin/env bash
# One digest over the exact unsigned signing inputs from this build.
set -euo pipefail
cd "$(dirname "$0")/../../build"
inputs=(ares-unsigned.apk ares-{darwin,linux}-{amd64,arm64}.tar.gz ares-helper-sources.tar.gz)
for f in "${inputs[@]}"; do
  [[ -s $f && -f $f && ! -L $f ]] || { echo "Missing or invalid build input: $f" >&2; exit 1; }
done
diff -u <(printf '%s\n' "${inputs[@]}" | LC_ALL=C sort) <(printf '%s\n' ares-*.tar.gz ares-unsigned.apk | LC_ALL=C sort)
sha256sum "${inputs[@]}" | sha256sum | cut -d' ' -f1
