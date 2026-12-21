#!/usr/bin/env bash
# AC: the builder instructions name an allowed substitute for each kind of refusal seen so far
# (chained command, kubectl, Glob, shell redirection, download), and every command named as a
# substitute is in the allow list of agents/builder/agent.yaml and none is in its deny list.
set -euo pipefail
fail() { echo "  FAILED: $*"; exit 1; }
instr=agents/builder/instructions.md
contract=agents/builder/agent.yaml
section="$(sed -n '/^## When a call is refused/,/^## /p' "$instr")"
[[ -n "$section" ]] || fail "$instr has no '## When a call is refused' section"

for kind in 'chained command' 'kubectl' 'Glob' 'redirection' 'download'; do
  grep -qi -- "$kind" <<<"$section" || fail "no substitute for: $kind"
done
grep -q 'make' <<<"$section" || fail "kubectl has no make substitute"
echo "  ok: a substitute is named for a chained command, kubectl, Glob, redirection and a download"

# Commands named as substitutes are the code spans of the section's "use" column: `find`, `ls`, `make` ...
for cmd in $(grep 'use: ' <<<"$section" | sed 's/.*use: //' | grep -oE '`[a-z]+`' | tr -d '`' | sort -u); do
  grep -qE "^      - $cmd( |$)" "$contract" || fail "$cmd is named as a substitute but is not in the allow list"
  sed -n '/^    deny:/,/^$/p' "$contract" | grep -qE "^      - $cmd( |$)" && fail "$cmd is named as a substitute but is in the deny list"
done
echo "  ok: every command named as a substitute is allowed and none is denied"
