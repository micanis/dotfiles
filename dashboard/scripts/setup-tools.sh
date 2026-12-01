#!/bin/sh
set -eu

dashboard_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$dashboard_dir"
mkdir -p .tools/icons assets/generated

case "$(uname -s)" in
  Darwin) platform=macos ;;
  Linux) platform=linux ;;
  *) echo 'Supported build platforms: macOS and Linux.' >&2; exit 1 ;;
esac
case "$(uname -m)" in
  arm64|aarch64) platform="$platform-arm64" ;;
  x86_64|amd64) platform="$platform-x64" ;;
  *) echo 'Supported architectures: arm64 and x86_64.' >&2; exit 1 ;;
esac
if [ "$(uname -s)" = Linux ] && ldd --version 2>&1 | grep -qi musl; then
  platform="$platform-musl"
fi

checksum() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  else
    shasum -a 256 "$1" | cut -d ' ' -f 1
  fi
}

# Cache downloads only after matching the release digest recorded in the lock.
download=''
trap 'if [ -n "$download" ]; then rm -f "$download"; fi' 0
trap 'exit 130' INT
trap 'exit 143' TERM
fetch() {
  url=$1 destination=$2 expected=$3
  if [ -f "$destination" ] && [ "$(checksum "$destination")" = "$expected" ]; then
    return
  fi
  download=$(mktemp .tools/download.XXXXXX)
  curl --fail --location --silent --show-error --retry 3 "$url" -o "$download"
  if [ "$(checksum "$download")" != "$expected" ]; then
    echo "Checksum mismatch: $url" >&2
    exit 1
  fi
  mv "$download" "$destination"
  download=''
}

tailwind_version=$(jq -er '.tailwindcss.version' tools.lock.json)
tailwind_sha=$(jq -er --arg platform "$platform" '.tailwindcss.sha256[$platform]' tools.lock.json)
tailwind_file="tailwindcss-$tailwind_version-$platform"
fetch "https://github.com/tailwindlabs/tailwindcss/releases/download/v$tailwind_version/tailwindcss-$platform" \
  ".tools/$tailwind_file" "$tailwind_sha"
chmod +x ".tools/$tailwind_file"
ln -sf "$tailwind_file" .tools/tailwindcss

daisyui_version=$(jq -er '.daisyui.version' tools.lock.json)
daisyui_sha=$(jq -er '.daisyui.sha256' tools.lock.json)
fetch "https://github.com/saadeghi/daisyui/releases/download/v$daisyui_version/daisyui.mjs" \
  .tools/daisyui.mjs "$daisyui_sha"
lucide_version=$(jq -er '.lucide.version' tools.lock.json)
for icon in $(jq -r '.lucide.icons | keys[]' tools.lock.json); do
  icon_sha=$(jq -er --arg icon "$icon" '.lucide.icons[$icon]' tools.lock.json)
  fetch "https://cdn.jsdelivr.net/npm/lucide-static@$lucide_version/icons/$icon.svg" \
    ".tools/icons/$icon.svg" "$icon_sha"
done
license_sha=$(jq -er '.lucide.licenseSha256' tools.lock.json)
fetch "https://cdn.jsdelivr.net/npm/lucide-static@$lucide_version/LICENSE" \
  .tools/icons/LICENSE "$license_sha"
printf 'Tools ready: Tailwind CSS %s standalone + daisyUI %s\n' "$tailwind_version" "$daisyui_version"
