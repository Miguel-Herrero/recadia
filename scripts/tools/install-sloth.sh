#!/usr/bin/env bash
# Installs Sloth (SLO rule generator) at a pinned version, checked against
# checksums recorded here. Usage: install-sloth.sh <version> <dest>
set -euo pipefail
version="$1"
dest="$2"

case "$version" in
  v0.16.0) ;;
  *) echo "install-sloth: no checksums recorded for $version; add them to $0" >&2; exit 1 ;;
esac
case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)  platform=darwin-arm64 sum=d9ee5967fd412f6592a0c5aec35f7f9f1fc4a2726eb25414a11815ca78185aa9 ;;
  Linux-x86_64)  platform=linux-amd64  sum=1cecaa50853abbb3669a928612b523df8174d258ea6f2a3c8f048e5fc5af90b2 ;;
  Linux-aarch64) platform=linux-arm64  sum=7b570c465df3cc997e744dfcfcea83c3559bba6b12f4d6165994925419cbb41c ;;
  *) echo "install-sloth: unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac

mkdir -p "$(dirname "$dest")"
tmp="$dest.download"
echo "installing sloth $version ($platform)"
curl -fsSL -o "$tmp" "https://github.com/slok/sloth/releases/download/$version/sloth-$platform"
got=$(shasum -a 256 "$tmp" | cut -d' ' -f1)
if [[ "$got" != "$sum" ]]; then
  echo "install-sloth: checksum mismatch for $platform: got $got, want $sum" >&2
  exit 1
fi
chmod +x "$tmp"
mv "$tmp" "$dest"
