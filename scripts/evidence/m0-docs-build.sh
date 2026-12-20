#!/usr/bin/env bash
# AC: the docs build strictly, and a broken internal link makes the build fail.
set -euo pipefail
export NO_MKDOCS_2_WARNING=1
# Use mkdocs from PATH if there is one (the docs workflow installs it),
# otherwise the repository's pinned virtualenv.
if command -v mkdocs >/dev/null; then
  mkdocs="$(command -v mkdocs)"
else
  make --no-print-directory "$PWD/.venv-docs/bin/mkdocs" >/dev/null
  mkdocs="$PWD/.venv-docs/bin/mkdocs"
fi
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "1) the real docs build with --strict:"
# Never --quiet: it hides the warnings, and --strict only fails on warnings it saw.
if ! out=$("$mkdocs" build --strict -d "$tmp/site" 2>&1); then
  grep -v '^INFO' <<<"$out"
  exit 1
fi
echo "ok"

echo "2) the same docs plus one broken link must fail:"
cp -R docs mkdocs.yml "$tmp/"
printf '\nSee [a page that does not exist](does-not-exist.md).\n' >> "$tmp/docs/index.md"
if out=$(cd "$tmp" && "$mkdocs" build --strict -d "$tmp/site2" 2>&1); then
  echo "unexpected: broken link passed"
  exit 1
fi
grep -i "does-not-exist.md" <<<"$out"
echo "broken link failed the build as expected"
