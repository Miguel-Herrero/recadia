#!/usr/bin/env bash
# evidence-runs-in: images
# AC: the pushed image has both platforms, a keyless signature from this
# repository's image workflow, and an SBOM attestation; an image signed by
# anyone else does not verify.
# Needs IMAGE (ghcr.io/<owner>/recadia/<name>) and DIGEST (sha256:...).
set -euo pipefail
: "${IMAGE:?}" "${DIGEST:?}"
ref="$IMAGE@$DIGEST"
repo="${GITHUB_REPOSITORY:-Miguel-Herrero/recadia}"
identity="^https://github.com/${repo}/\.github/workflows/image\.yml@refs/(heads/main|tags/v.*)$"
issuer="https://token.actions.githubusercontent.com"

echo "1) platforms in $ref:"
docker buildx imagetools inspect "$ref" | grep -E '^Name:|^Digest:|Platform:' | grep -v 'unknown/unknown'
for p in linux/amd64 linux/arm64; do
  docker buildx imagetools inspect "$ref" | grep -q "Platform:.*$p" || { echo "missing $p"; exit 1; }
done

echo
echo "2) signature from this repository's image workflow:"
cosign verify "$ref" --certificate-identity-regexp "$identity" --certificate-oidc-issuer "$issuer" \
  | python3 -c 'import json,sys
for s in json.load(sys.stdin):
    print("  signed digest:", s["critical"]["image"]["docker-manifest-digest"])'
echo "  required identity: $identity"
echo "  required issuer:   $issuer"

echo
echo "3) SBOM attestation:"
cosign verify-attestation "$ref" --type spdxjson --certificate-identity-regexp "$identity" \
  --certificate-oidc-issuer "$issuer" 2>/dev/null \
  | python3 -c 'import base64,json,sys
for line in sys.stdin:
    p = json.loads(base64.b64decode(json.loads(line)["payload"]))
    pkgs = p["predicate"].get("packages", [])
    print("  predicate:", p["predicateType"], "-", len(pkgs), "packages")'

echo
echo "4) a signature from another identity must not verify:"
if cosign verify "$ref" --certificate-identity "https://github.com/someone-else/repo/.github/workflows/x.yml@refs/heads/main" \
  --certificate-oidc-issuer "$issuer" >/dev/null 2>&1; then
  echo "unexpected: verified with a foreign identity"
  exit 1
fi
echo "  rejected, as expected"
