#!/usr/bin/env bash
# Installs the Atlas community edition (Apache-2.0) at a pinned version, checked
# against checksums recorded here. Usage: install-atlas.sh <version> <dest>
set -euo pipefail
version="$1"
dest="$2"

case "$version" in
  v1.4.0) ;;
  *) echo "install-atlas: no checksums recorded for $version; add them to $0" >&2; exit 1 ;;
esac
case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)  platform=darwin-arm64 sum=5c738f2d128d6f76eca75cfadf8bfbcf6974e696fb11155974db5aff5cb15d7a ;;
  Linux-x86_64)  platform=linux-amd64  sum=5f964b94afdb069661fb180fb07c2a536b8bccc6262296e3268411dfea3b95cc ;;
  Linux-aarch64) platform=linux-arm64  sum=f2c6eb9f010376960765a805478666fe256939fa1dd0cd542733f35392b58849 ;;
  *) echo "install-atlas: unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac

mkdir -p "$(dirname "$dest")"
tmp="$dest.download"
echo "installing atlas community $version ($platform)"
curl -fsSL -o "$tmp" "https://atlasbinaries.com/atlas/atlas-community-$platform-$version"
got=$(shasum -a 256 "$tmp" | cut -d' ' -f1)
if [[ "$got" != "$sum" ]]; then
  echo "install-atlas: checksum mismatch for $platform: got $got, want $sum" >&2
  exit 1
fi
chmod +x "$tmp"
mv "$tmp" "$dest"
