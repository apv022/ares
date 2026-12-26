#!/bin/sh
# Test the installer boundary without network, user files, or account credentials.
set -eu
repo=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
export HOME="$t/home" MOCK="$t"
mkdir -p "$HOME" "$t/bin" "$t/bundle"
export PATH="$t/bin:$PATH"
cat > "$t/bin/curl" <<'MOCK'
#!/bin/sh
# Answers like GitHub: releases/latest redirects to the tag; downloads come from $MOCK.
out='' url=''
while [ "$#" -gt 0 ]; do
  case "$1" in
    --output) out=$2; shift;;
    --write-out) ;;
    https://*) url=$1;;
  esac
  shift
done
case "$url" in
  https://github.com/apv022/ares/releases/latest) printf 'https://github.com/apv022/ares/releases/tag/v0.1.0';;
  */releases/download/v0.1.0/SHA256SUMS) cp "$MOCK/SHA256SUMS" "$out";;
  */releases/download/v0.1.0/ares-*.tar.gz) cp "$MOCK/asset.tar.gz" "$out";;
  *) exit 22;;
esac
MOCK
cat > "$t/bin/sol" <<'MOCK'
#!/bin/sh
case "$*" in
  'apps --json') printf '[]\n';;
  'apps') printf 'ID VERSION RUNNING UI\nares 0.1.0 true http://ares.localhost/\n';;
  'app bootstrap ares apv022/ares xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa '*)
    [ ! -e "$MOCK/refuse" ] && [ "$6" = "$(cat "$MOCK/digest")" ] || exit 1
    printf '%s\n' registered >> "$MOCK/registrations";;
  *) exit 1;;
esac
MOCK
cat > "$t/bundle/ares" <<'MOCK'
#!/bin/sh
printf '{"version":"0.1.0"}\n'
MOCK
printf '%s\n' '{}' > "$t/bundle/app.json"
printf '%s\n' '<svg/>' > "$t/bundle/icon.svg"
chmod +x "$t/bin/"* "$t/bundle/ares"
tar -czf "$t/asset.tar.gz" -C "$t/bundle" ares app.json icon.svg
if command -v sha256sum >/dev/null 2>&1; then
  digest=$(sha256sum "$t/asset.tar.gz" | awk '{print $1}')
else
  digest=$(shasum -a 256 "$t/asset.tar.gz" | awk '{print $1}')
fi
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64|Linux-amd64) name=ares-linux-amd64.tar.gz;; Linux-*) name=ares-linux-arm64.tar.gz;;
  Darwin-x86_64) name=ares-darwin-amd64.tar.gz;; *) name=ares-darwin-arm64.tar.gz;;
esac
# A wrong checksum and a missing line must both stop the install before Sol hears of it.
printf '%s  %s\n' 0000000000000000000000000000000000000000000000000000000000000000 "$name" > "$t/SHA256SUMS"
if sh "$repo/install.sh" >/dev/null 2>&1; then
  echo "installer accepted a checksum mismatch" >&2; exit 1
fi
printf '%s  %s\n' "$digest" ares.apk > "$t/SHA256SUMS"
if sh "$repo/install.sh" >/dev/null 2>&1; then
  echo "installer accepted a release with no checksum for its archive" >&2; exit 1
fi
test ! -e "$t/registrations"
test ! -e "$HOME/.local/bin/ares"
printf '%s  %s\n' "$digest" ares.apk "$digest" "$name" > "$t/SHA256SUMS"
echo "$digest" > "$MOCK/digest"
touch "$MOCK/refuse"
if sh "$repo/install.sh" 2>/dev/null; then exit 1; fi
test ! -e "$HOME/.local/bin/ares"
rm "$MOCK/refuse"
sh "$repo/install.sh"
sh "$repo/install.sh"
test -x "$HOME/.local/bin/ares"
test "$(wc -l < "$t/registrations" | tr -d ' ')" = 2
