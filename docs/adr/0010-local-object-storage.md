# 0010. SeaweedFS for local S3-compatible storage

**Context.** The docs assumed MinIO for local object storage. MinIO's community edition stopped
publishing container images and binaries. An unmaintained image would be exactly the kind of
supply-chain risk epic E17 warns about.

**Decision.** Use SeaweedFS (Apache-2.0) with its S3 gateway. Services talk only through the S3 API,
so any S3-compatible store (RustFS, Garage, a cloud bucket) can replace it without code changes.

**Consequences.**
- No S3-specific features beyond the common API: presigned URLs, versioning and lifecycle rules
  must be checked against SeaweedFS when they are first used (E5).
- The bucket is created by `make up` (`platform/lite/init.sh`), not by the image.
