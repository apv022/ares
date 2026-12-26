#!/bin/sh
# Install the latest Ares release into Sol, with no GitHub account or GitHub CLI needed.
# Bootstrap: curl -fsSLO https://raw.githubusercontent.com/apv022/ares/master/install.sh && sh install.sh
# The archive is checked against the release's SHA256SUMS. That catches a damaged or
# swapped download on the way, but it is not a signature: it trusts the GitHub release.
set -eu
umask 077
fail() { printf 'ares install: %s\n' "$*" >&2; exit 1; }
for tool in curl tar install awk grep sort; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is required"
done
if command -v sha256sum >/dev/null 2>&1; then hash() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then hash() { shasum -a 256 "$1" | awk '{print $1}'; }
else fail 'sha256sum or shasum is required'; fi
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
get() { curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' "$@"; }
# GitHub redirects releases/latest to the newest stable release's tag page.
latest=$(get --head --output /dev/null --write-out '%{url_effective}' "https://github.com/$repo/releases/latest")
tag=${latest##*/}
printf '%s\n' "$tag" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || fail 'no stable release found'
name="ares-$os-$arch.tar.gz"
asset="$tmp/$name"
get --output "$asset" "https://github.com/$repo/releases/download/$tag/$name"
get --output "$tmp/SHA256SUMS" "https://github.com/$repo/releases/download/$tag/SHA256SUMS"
want=$(awk -v n="$name" '$2 == n || $2 == "*" n {print $1}' "$tmp/SHA256SUMS")
printf '%s\n' "$want" | grep -Eq '^[0-9a-f]{64}$' || fail "SHA256SUMS has no checksum for $name"
[ "$(hash "$asset")" = "$want" ] || fail 'the download does not match the release checksum; try again'
# Sol authenticates the publisher and the exact archive before extraction or execution.
"$sol" app bootstrap ares apv022/ares xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa "$want" || fail 'signed bootstrap failed. For an existing installation check sol update --app ares --check and the publisher instructions in README.md'
[ "$(tar -tzf "$asset" | sort)" = "$(printf 'app.json\nares\nicon.svg\n')" ] || fail 'unexpected files in the release archive'
mkdir "$tmp/bundle"
tar -xzf "$asset" -C "$tmp/bundle"
for item in ares app.json icon.svg; do
  [ -f "$tmp/bundle/$item" ] && [ ! -L "$tmp/bundle/$item" ] || fail 'invalid bundle'
done
[ -x "$tmp/bundle/ares" ] || fail 'missing executable'
test "$("$tmp/bundle/ares" version --json)" = "{\"version\":\"${tag#v}\"}" || fail 'binary version does not match its release tag'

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
