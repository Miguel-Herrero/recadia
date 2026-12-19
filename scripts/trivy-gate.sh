#!/usr/bin/env bash
# Fails when an image has a critical vulnerability that has a fix.
# Trivy runs from its image pinned by digest, never from a moving action tag.
# Usage: trivy-gate.sh <image reference in the local Docker or a registry>
set -euo pipefail
trivy="aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36"
docker run --rm -v /var/run/docker.sock:/var/run/docker.sock "$trivy" image \
  --exit-code 1 --severity CRITICAL --ignore-unfixed --scanners vuln --no-progress "$1"
