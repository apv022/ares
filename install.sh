#!/bin/sh
# Download (but do not run) the release artifact before authenticating it.
# Bootstrap: curl -fsSLO https://raw.githubusercontent.com/apv022/ares/master/install.sh && sh install.sh
set -eu
umask 077
fail() { printf 'ares install: %s\n' "$*" >&2; exit 1; }
for tool in curl gh tar install awk grep sort; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is required"
done
gh attestation verify --help >/dev/null 2>&1 || fail 'a recent GitHub CLI with gh attestation verify is required'
gh auth status --hostname github.com >/dev/null 2>&1 || fail 'sign in to GitHub CLI first (gh auth login)'
sol=$(command -v sol || true)
if [ -z "$sol" ] && [ -x "$HOME/.local/bin/sol" ]; then sol=$HOME/.local/bin/sol; fi
[ -n "$sol" ] || fail 'install and start Sol first'
"$sol" apps --json >/dev/null || fail 'start Sol first, then rerun this installer'

case "$(uname -s)" in
  Linux) os=linux;;
  Darwin) os=darwin;;
  *) fail 'Linux or macOS required';;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64;;
  arm64|aarch64) arch=arm64;;
  *) fail 'unsupported processor';;
esac

repo=apv022/ares
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
tag=$(gh release view --repo "$repo" --json isDraft,isPrerelease,tagName --jq 'select(.isDraft == false and .isPrerelease == false).tagName')
printf '%s\n' "$tag" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || fail 'no stable release found'
asset="$tmp/ares-$os-$arch.tar.gz"
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
  --output "$asset" "https://github.com/$repo/releases/download/$tag/${asset##*/}"
# Fetch the inline bundle by digest. Do not depend on transient blob URLs.
commit=$(gh api "repos/$repo/commits/$tag" --jq .sha)
printf '%s\n' "$commit" | grep -Eq '^[0-9a-f]{40}$' || fail 'cannot resolve release commit'
if command -v sha256sum >/dev/null 2>&1; then
  digest=$(sha256sum "$asset" | awk '{print $1}')
else
  digest=$(shasum -a 256 "$asset" | awk '{print $1}')
fi
printf '%s\n' "$digest" | grep -Eq '^[0-9a-f]{64}$' || fail 'cannot hash release archive'
bundle="$tmp/ares.sigstore.json"
gh api "repos/$repo/attestations/sha256:$digest" --jq '.attestations[].bundle | select(. != null)' > "$bundle"
[ -s "$bundle" ] || fail 'missing build attestation'
gh attestation verify "$asset" --bundle "$bundle" --source-digest "$commit" --repo "$repo" --deny-self-hosted-runners \
  --cert-identity "https://github.com/$repo/.github/workflows/android-release.yml@refs/heads/master" \
  >/dev/null || fail 'release attestation did not match the official Ares build'
[ "$(tar -tzf "$asset" | sort)" = "$(printf 'app.json\nares\nicon.svg\n')" ] || fail 'unexpected files in signed archive'
mkdir "$tmp/bundle"
tar -xzf "$asset" -C "$tmp/bundle"
for item in ares app.json icon.svg; do
  [ -f "$tmp/bundle/$item" ] && [ ! -L "$tmp/bundle/$item" ] || fail 'invalid bundle'
done
[ -x "$tmp/bundle/ares" ] || fail 'missing executable'
test "$("$tmp/bundle/ares" version --json)" = "{\"version\":\"${tag#v}\"}" || fail 'binary version does not match its release tag'
"$sol" app install "$tmp/bundle"
# Sol's tabular listing is compatible with older releases; require active UI and version.
attempt=0
while ! "$sol" apps | awk -v v="${tag#v}" '$1=="ares" && $2==v && $3=="true" && $4 ~ /^https?:\/\// {ok=1} END{exit !ok}'; do
  attempt=$((attempt+1))
  [ "$attempt" -lt 15 ] || fail 'Sol installed Ares but did not report it running with a sidebar UI'
  sleep 1
done
mkdir -p "$HOME/.local/bin"
stage=$(mktemp "$HOME/.local/bin/.ares.XXXXXX")
trap 'rm -rf "$tmp"; rm -f "$stage"' EXIT
install -m 0755 "$tmp/bundle/ares" "$stage"
mv -f "$stage" "$HOME/.local/bin/ares"
printf 'Ares %s is installed and registered in Sol.\n' "$tag"
case ":${PATH:-}:" in
  *":$HOME/.local/bin:"*) printf 'Run ares or open Ares in the Sol sidebar.\n';;
  *) printf 'Open Ares in the Sol sidebar. For ares in your current terminal, run: export PATH="$HOME/.local/bin:$PATH"\n';;
esac
