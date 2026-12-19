# Trustworthy container images for every service
labels: built-by:hand, epic:E8
---
### In plain words
Whatever runs in Recadia's environment should be exactly what was built and tested, for both
Apple Silicon and ordinary servers, and we should know what is inside it when a vulnerability is
announced.

### Problem
Nothing builds or publishes images yet.

### Objective
Every service image is built for arm64 and amd64, published to GHCR, signed, scanned and shipped with
an SBOM, and only from `main` or a tag.

### Acceptance criteria
- [ ] A reusable workflow builds multi-arch images with buildx and pushes them to GHCR with tag and digest.
      Evidence: `docker buildx imagetools inspect` output showing both platforms
- [ ] Images are signed with Cosign (keyless, GitHub OIDC); the signature verifies.
      Evidence: `make evidence AC=m0-image-signed`
- [ ] A Syft SBOM is attached; a Trivy scan fails the build on critical vulnerabilities with an available fix.
- [ ] PRs build but do not push.

### Out of scope
Admission-time verification with Kyverno (M3).
