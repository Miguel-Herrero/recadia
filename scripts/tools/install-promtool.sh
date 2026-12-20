#!/usr/bin/env bash
# Installs promtool from the Prometheus release at a pinned version, checked
# against checksums recorded here. Usage: install-promtool.sh <version> <dest>
set -euo pipefail
version="$1"
dest="$2"

case "$version" in
  v3.17.0) ;;
  *) echo "install-promtool: no checksums recorded for $version; add them to $0" >&2; exit 1 ;;
esac
case "$(uname -s)-$(uname -m)" in
  Darwin-arm64)  platform=darwin-arm64 sum=9b104a44c145964e774e03a846a81a7021afc2647410a8d486119ca72e8523df ;;
  Linux-x86_64)  platform=linux-amd64  sum=9a73a05033c76ccec9dba2285eabdd897d347186908fa79417356f915fdb9427 ;;
  Linux-aarch64) platform=linux-arm64  sum=149efa3659ecb9b656f49ed1c3f6527e5d069730a0f7f54e072afa8f2377ae04 ;;
  *) echo "install-promtool: unsupported platform $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac

v="${version#v}"
work="$(mktemp -d)"
trap 'rm -r "$work"' EXIT
echo "installing promtool $version ($platform)"
curl -fsSL -o "$work/p.tar.gz" "https://github.com/prometheus/prometheus/releases/download/$version/prometheus-$v.$platform.tar.gz"
got=$(shasum -a 256 "$work/p.tar.gz" | cut -d' ' -f1)
if [[ "$got" != "$sum" ]]; then
  echo "install-promtool: checksum mismatch for $platform: got $got, want $sum" >&2
  exit 1
fi
tar -xzf "$work/p.tar.gz" -C "$work" "prometheus-$v.$platform/promtool"
mkdir -p "$(dirname "$dest")"
mv "$work/prometheus-$v.$platform/promtool" "$dest"
