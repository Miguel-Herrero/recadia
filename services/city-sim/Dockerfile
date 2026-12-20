# syntax=docker/dockerfile:1
# Built for linux/amd64 and linux/arm64 by .github/workflows/image.yml.
# The Go stage runs on the build machine and cross-compiles: no emulation.

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/service ./cmd/city-sim

# No shell, no package manager, runs as an unprivileged user.
# `docker run <image> run -scenario dinner-peak` plays a scenario; the scenarios are in the image.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
ARG VERSION=dev
ENV VERSION=$VERSION SCENARIOS_DIR=/scenarios
COPY --from=build /out/service /service
COPY scenarios /scenarios
USER nonroot:nonroot
ENTRYPOINT ["/service"]
CMD ["serve"]
