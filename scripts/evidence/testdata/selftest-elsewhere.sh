#!/usr/bin/env bash
# evidence-runs-in: images
# Fixture for m0-evidence-selftest: only its own workflow can run it.
echo "must not run from a PR description"
exit 1
