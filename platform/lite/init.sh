#!/usr/bin/env bash
# Idempotent set-up after the lite profile is healthy: creates the S3 bucket.
set -euo pipefail
compose=(docker compose -f "$(dirname "$0")/compose.yaml" --env-file "${ENV_FILE:?}")
bucket="${S3_BUCKET:-recadia}"

existing=$("${compose[@]}" exec -T s3 sh -c 'echo "s3.bucket.list" | weed shell -master=127.0.0.1:9333 2>/dev/null' || true)
if grep -qw "$bucket" <<<"$existing"; then
  echo "init: bucket $bucket already exists"
else
  "${compose[@]}" exec -T s3 sh -c "echo 's3.bucket.create -name $bucket' | weed shell -master=127.0.0.1:9333" >/dev/null
  echo "init: bucket $bucket created"
fi
