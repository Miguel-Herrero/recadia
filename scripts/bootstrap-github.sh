#!/usr/bin/env bash
# Creates labels, milestones and the M0 issues in the current GitHub repository.
# Idempotent: labels are upserted, milestones and issues are skipped if their title exists.
set -euo pipefail

command -v gh >/dev/null || { echo "gh is required" >&2; exit 1; }
repo=$(gh repo view --json nameWithOwner -q .nameWithOwner)
echo "Repository: $repo"

labels=(
  "built-by:hand|bfd4f2|Built interactively, outside the flow (excluded from flow metrics)"
  "built-by:flow|0e8a16|Built through the AI-SDLC flow"
  "needs:built-by|d93f0b|Missing built-by:hand or built-by:flow (set by a daily check)"
  "risk:low|c2e0c6|Applied by CI: agent-only review, may auto-merge"
  "risk:medium|fbca04|Applied by CI: human reads summary and evidence"
  "risk:high|d93f0b|Applied by CI: human reads full diff + adversarial review"
  "revertible:no|b60205|Applied by CI: cannot be undone by a revert"
  "breaks-compatibility|b60205|Applied by CI: breaks an API, event or schema contract"
  "type:incident|e11d21|Production incident"
  "agent:build|5319e7|To be picked up by the builder agent"
  "agent:triage|5319e7|To be picked up by the triage agent"
  "agent:fix|5319e7|To be picked up by the fix agent"
  "hypothesis:confirmed|0e8a16|A person checked the incident's hypothesis and agrees: the fix agent may start"
  "epic:E0|ededed|Base platform"
  "epic:E1|ededed|Observability"
  "epic:E2|ededed|Safe deploys"
  "epic:E3|ededed|Golden path"
  "epic:E4|ededed|Edge, gateway and rate limiting"
  "epic:E5|ededed|Data: MySQL, Redis, S3"
  "epic:E6|ededed|Messaging and jobs"
  "epic:E7|ededed|Contracts and APIs"
  "epic:E8|ededed|Security, identity, compliance"
  "epic:E9|ededed|Operations"
  "epic:E10|ededed|Reliability"
  "epic:E11|ededed|Cost"
  "epic:E12|ededed|The AI-SDLC itself"
  "epic:E13|ededed|Product"
  "epic:E14|ededed|Agent access layer (MCP)"
  "epic:E15|ededed|Mobile clients"
  "epic:E16|ededed|Live city view"
  "epic:E17|ededed|Maintenance and supply chain"
)
for l in "${labels[@]}"; do
  IFS='|' read -r name color desc <<<"$l"
  gh label create "$name" --color "$color" --description "$desc" --force >/dev/null
  echo "label: $name"
done

milestones=(
  "M0 Bootstrap|Repo, CI, docs site, lite profile, service template, observability baseline, conventions. Built by hand."
  "M1 Core delivery|orders, courier-location, dispatch, city-sim, live city view v0."
  "M2 The flow|Agent contracts, risk classifier, ephemeral environment per PR, blind auditor, read-only MCP tools."
  "M3 Safe deploys|Full profile (k3d, Argo CD), canary with rollback, post-deploy prediction."
  "M4 Operate|Seeded incidents, ops gateway (MCP), triage agent, fix agent."
  "M5 Learn|Learn agent, human intake, remaining epics."
  "M6 Mobile (optional)|SwiftUI courier app as a real API client."
)
existing_ms=$(gh api "repos/$repo/milestones?state=all&per_page=100" -q '.[].title')
for m in "${milestones[@]}"; do
  IFS='|' read -r title desc <<<"$m"
  if grep -Fxq "$title" <<<"$existing_ms"; then
    echo "milestone exists: $title"
  else
    gh api "repos/$repo/milestones" -f title="$title" -f description="$desc" >/dev/null
    echo "milestone: $title"
  fi
done

dir="$(cd "$(dirname "$0")/.." && pwd)/backlog/M0"
existing_issues=$(gh issue list --state all --limit 500 --json title -q '.[].title')
for f in "$dir"/*.md; do
  title=$(sed -n '1s/^# //p' "$f")
  labels_csv=$(sed -n '2s/^labels: //p' "$f")
  labels_csv=${labels_csv// /}
  body=$(awk 'found{print} /^---$/{found=1}' "$f")
  if grep -Fxq "$title" <<<"$existing_issues"; then
    echo "issue exists: $title"
    continue
  fi
  gh issue create --title "$title" --body "$body" --label "$labels_csv" --milestone "M0 Bootstrap" >/dev/null
  echo "issue: $title"
done
