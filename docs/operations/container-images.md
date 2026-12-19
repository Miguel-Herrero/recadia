# Container images

Every service is shipped as one image, built by the reusable workflow
`.github/workflows/image.yml` (called by `images.yml` for every directory with a `Dockerfile`).

| Step | Pull request | `main` or a `v*` tag |
|---|---|---|
| Build for `linux/amd64` and `linux/arm64` (Go cross-compiles; no emulation) | yes | yes |
| Trivy scan: **fails on a critical vulnerability that has a fix** (`scripts/trivy-gate.sh`); the same job proves the gate fails on a 2019 Alpine image | yes | yes |
| SBOM (Syft, SPDX), kept as a workflow artifact | yes | yes |
| Push to `ghcr.io/miguel-herrero/recadia/<service>` | **no** (no registry login either) | yes |
| Sign with Cosign, keyless (the workflow's GitHub OIDC identity) | no | yes |
| Attach the SBOM as a signed attestation | no | yes |

Tags: `sha-<commit>`, `main`, and the version for `v*` tags. Deploy by **digest**, never by tag.

## The image

- Base: `gcr.io/distroless/static` (`nonroot`), pinned by digest: no shell, no package manager,
  not root. A static Go binary needs nothing else.
- Every base image and the Trivy image are pinned by digest. Renovate proposes updates for the
  Dockerfile base images after they have been public for seven days; the Trivy image in the
  workflow is still updated by hand.

## Verify an image yourself

```bash
cosign verify ghcr.io/miguel-herrero/recadia/<service>@sha256:<digest> \
  --certificate-identity-regexp '^https://github.com/Miguel-Herrero/recadia/\.github/workflows/image\.yml@refs/(heads/main|tags/v.*)$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The identity is the workflow file and the ref it ran from. A signature made from a pull request,
a fork or another workflow does not match. Checking this at admission time, so that the cluster
runs nothing else, is part of M3 (Kyverno).
