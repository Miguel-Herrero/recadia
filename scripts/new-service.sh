#!/usr/bin/env bash
# Creates a service from platform/template/service.
# Usage: new-service.sh <name> [<destination directory>]
# Without a destination it creates services/<name> and adds it to go.work.
set -euo pipefail
name="${1:-}"
root="$(cd "$(dirname "$0")/.." && pwd)"
dest="${2:-$root/services/$name}"
template="$root/platform/template/service"
old_module="github.com/Miguel-Herrero/recadia/platform/template/service"
new_module="github.com/Miguel-Herrero/recadia/services/$name"

if [[ ! "$name" =~ ^[a-z][a-z0-9-]{1,29}$ ]]; then
  echo "new-service: name must be lowercase letters, digits and dashes, 2-30 characters, starting with a letter" >&2
  exit 2
fi
if [[ -e "$dest" ]]; then
  echo "new-service: $dest already exists" >&2
  exit 1
fi

mkdir -p "$dest"
# -L copies the shared arch-lint config, not the symlink to it.
cp -RL "$template/." "$dest/"
mv "$dest/cmd/template" "$dest/cmd/$name"

grep -rlF "$old_module" "$dest" | while IFS= read -r f; do
  OLD="$old_module" NEW="$new_module" perl -pi -e 's/\Q$ENV{OLD}\E/$ENV{NEW}/g' "$f"
done
NAME="$name" perl -pi -e 's/^const serviceName = "template"$/const serviceName = "$ENV{NAME}"/' "$dest/cmd/$name/config.go"
NAME="$name" perl -pi -e 's/^\/\/ Command template /\/\/ Command $ENV{NAME} /' "$dest/cmd/$name/main.go"
NAME="$name" perl -pi -e 's{\./cmd/template\b}{./cmd/$ENV{NAME}}g' "$dest/Dockerfile"
NAME="$name" perl -pi -e '
  s/^# Service template$/# $ENV{NAME}/;
  s{platform/template/service}{services/$ENV{NAME}}g;
  s{cmd/template}{cmd/$ENV{NAME}}g;
  s{\.\./\.\./\.\./docs/}{../../docs/}g;
' "$dest/README.md"

if grep -rqF "$old_module" "$dest"; then
  echo "new-service: template module path left in $dest" >&2
  exit 1
fi
if [[ -z "${2:-}" ]]; then
  (cd "$root" && GOWORK= go work use "./services/$name")
fi
echo "created $dest (module $new_module)"
echo "next: write the ADR for the service, replace the Item example, run make check"
echo "      and add the service to platform/alerts/rules/service-down.rules.yml so its silence pages"
