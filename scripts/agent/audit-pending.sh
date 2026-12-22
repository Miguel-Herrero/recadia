#!/usr/bin/env bash
# Audits every open pull request that needs it: make audit-pending
#   scripts/agent/audit-pending.sh [--list]     --list only names them, runs nothing
#
# "Needs it" is the CI check's rule (platform/audit/verdict.sh): a risk:high pull request from an
# agent's builder branch with no verdict of the auditor for its current head commit (one on an
# older commit counts as missing; so does one by somebody who cannot write to the repository).
# Each is audited with scripts/agent/audit.sh, one after another, and one that stops does not stop
# the rest. Exit 0 if every audit that ran posted a verdict, 1 if any did not.
# Overridable for the evidence: AGENT_GH (as in audit.sh) and AUDIT_PENDING_AUDIT (the command
# run per pull request, default scripts/agent/audit.sh).
set -euo pipefail
list_only=0
[[ "${1:-}" == --list ]] && list_only=1
root="$(git rev-parse --show-toplevel)"
gh_cmd="${AGENT_GH:-gh}"
audit="${AUDIT_PENDING_AUDIT:-$root/scripts/agent/audit.sh}"
verdict="$root/platform/audit/verdict.sh"

prs="$("$gh_cmd" pr list --state open --limit 100 --json number,headRefName,headRefOid,labels,comments)"
pending=()
while IFS= read -r pr; do
  [[ -n "$pr" ]] || continue
  state="$("$verdict" <<<"$pr" | cut -f1)"
  [[ "$state" == missing ]] && pending+=("$(jq -r .number <<<"$pr")")
done < <(jq -c '.[]' <<<"$prs")

if [[ ${#pending[@]} -eq 0 ]]; then
  echo "audit-pending: no open pull request needs an audit"
  exit 0
fi
echo "audit-pending: ${#pending[@]} to audit: ${pending[*]}"
[[ "$list_only" -eq 0 ]] || exit 0

failed=()
for n in "${pending[@]}"; do
  echo "audit-pending: auditing #$n"
  "$audit" "$n" || failed+=("$n")
done
if [[ ${#failed[@]} -gt 0 ]]; then
  echo "audit-pending: no verdict for: ${failed[*]}"
  exit 1
fi
echo "audit-pending: done"
