#!/usr/bin/env bash
# Runs scripts/evidence/<id>.sh, keeps its output in .evidence/<id>.txt and
# exits with the script's status. See docs/playbook/evidence.md.
# EVIDENCE_SCRIPTS points to another scripts directory (used by the self-test).
set -uo pipefail
id="${1:?usage: run.sh <id>}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
if [[ ! "$id" =~ ^[a-z0-9][a-z0-9-]*$ ]]; then
  echo "invalid evidence id: $id (lowercase letters, digits and dashes)" >&2
  exit 2
fi
script="${EVIDENCE_SCRIPTS:-$root/scripts/evidence}/$id.sh"
[[ -x "$script" ]] || { echo "no evidence script: scripts/evidence/$id.sh" >&2; exit 2; }
mkdir -p "$root/.evidence"
out="$root/.evidence/$id.txt"
{
  echo "# evidence: $id"
  echo "# commit: $(git -C "$root" rev-parse --short HEAD 2>/dev/null || echo unknown)"
  echo "# date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  (cd "$root" && "$script")
} 2>&1 | tee "$out"
status=${PIPESTATUS[0]}
if [[ $status -eq 0 ]]; then
  echo "PASS: $id" | tee -a "$out"
else
  echo "FAIL: $id (exit $status)" | tee -a "$out"
fi
exit "$status"
