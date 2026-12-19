#!/bin/sh
# Test the installer boundary without network, user files, or account credentials.
set -eu
repo=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
export HOME="$t/home" MOCK="$t"
mkdir -p "$HOME" "$t/bin" "$t/bundle"
export PATH="$t/bin:$PATH"
cat > "$t/bin/gh" <<'MOCK'
#!/bin/sh
case "$1 $2" in
  'auth status') exit 0;;
  'release view') printf 'v0.1.0\n';;
  'api repos/apv022/ares/commits/v0.1.0')
    printf '%s\n' 0123456789012345678901234567890123456789;;
  'api repos/apv022/ares/attestations/sha256:'*)
    [ "$2" = "repos/apv022/ares/attestations/sha256:$MOCK_DIGEST" ] || exit 1
    [ "${MOCK_ATTEST:-}" != missing ] || exit 0
    printf '%s\n' '{"fixture":true}';;
  'attestation verify')
    [ "${3:-}" = --help ] && exit 0
    [ "$4" = --bundle ] && [ "$(cat "$5")" = '{"fixture":true}' ] || exit 1
    [ "$6" = --source-digest ] && [ "$7" = 0123456789012345678901234567890123456789 ] || exit 1
    [ "$8" = --repo ] && [ "$9" = apv022/ares ] && [ "${10}" = --deny-self-hosted-runners ] || exit 1
    case "$*" in *'--cert-identity https://github.com/apv022/ares/.github/workflows/android-release.yml@refs/heads/master'*) ;; *) exit 1;; esac
    [ "${MOCK_ATTEST:-}" = pass ];;
  *) exit 1;;
esac
MOCK
cat > "$t/bin/curl" <<'MOCK'
#!/bin/sh
while [ "$#" -gt 0 ]; do
  if [ "$1" = --output ]; then cp "$MOCK/asset.tar.gz" "$2"; exit 0; fi
  shift
done
exit 1
MOCK
cat > "$t/bin/sol" <<'MOCK'
#!/bin/sh
case "$*" in
  'apps --json') printf '[]\n';;
  'apps') printf 'ID VERSION RUNNING UI\nares 0.1.0 true http://ares.localhost/\n';;
  'app install '*)
    [ -x "$3/ares" ] && [ -f "$3/app.json" ] && [ -f "$3/icon.svg" ] || exit 1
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
  MOCK_DIGEST=$(sha256sum "$t/asset.tar.gz" | awk '{print $1}')
else
  MOCK_DIGEST=$(shasum -a 256 "$t/asset.tar.gz" | awk '{print $1}')
fi
export MOCK_DIGEST
if MOCK_ATTEST=missing sh "$repo/install.sh" >/dev/null 2>&1; then
  echo "installer accepted missing evidence" >&2; exit 1
fi
if MOCK_ATTEST=fail sh "$repo/install.sh" >/dev/null 2>&1; then
  echo "installer accepted an unattested archive" >&2; exit 1
fi
test ! -e "$t/registrations"
test ! -e "$HOME/.local/bin/ares"
MOCK_ATTEST=pass sh "$repo/install.sh"
MOCK_ATTEST=pass sh "$repo/install.sh"
test -x "$HOME/.local/bin/ares"
test "$(wc -l < "$t/registrations" | tr -d ' ')" = 2
