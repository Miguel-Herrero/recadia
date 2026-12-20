#!/usr/bin/env bash
# Reads open issues as JSON (gh issue list --json number,title,labels,author)
# on stdin and prints "<number>\t<title>" for each one without a built-by:*
# label. Every issue needs one so flow metrics can leave hand-built work out
# (docs/playbook/ai-sdlc.md). Issues opened by bots (Renovate's dashboard) are
# not work and are left alone.
set -euo pipefail
jq -r '.[] | select(.author.is_bot | not) | select([.labels[].name | select(startswith("built-by:"))] | length == 0) | "\(.number)\t\(.title)"'
