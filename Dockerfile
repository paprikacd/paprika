# Build the UI static export
FROM --platform=$BUILDPLATFORM node:26-alpine AS ui-builder
WORKDIR /ui

# Install deps first (layer cached unless package.json changes)
COPY ui/package*.json ui/tsconfig*.json ./
COPY ui/next.config.* ./
# The Insights workspace package's manifest, and its react-grid-layout patch, which postinstall applies.
COPY ui/packages/insights/package.json ./packages/insights/
COPY ui/packages/insights/patches/ ./packages/insights/patches/
# The package's own postinstall script (it patches only a standalone copy, so it exits at once here).
COPY ui/packages/insights/scripts/apply-patch.mjs ./packages/insights/scripts/
RUN npm ci

# Build the UI
COPY ui/ .
RUN --mount=type=cache,target=/ui/.next/cache npm run build

# Bundle the MCP App with its pinned host bridge SDKs.
FROM --platform=$BUILDPLATFORM node:26-alpine AS mcp-ui-builder
WORKDIR /mcp-ui
COPY internal/api/mcp/ui/package*.json ./
RUN npm ci
COPY internal/api/mcp/ui/ .
RUN npm run build

# Build the manager binary
FROM --platform=$BUILDPLATFORM golang:1.27.5 AS builder
WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN --mount=type=cache,target=/go/pkg/mod go mod download

# Copy the Go source (relies on .dockerignore to filter)
COPY . .

# Copy the UI static export into the embed directory (clearing any stale tracked bundle first)
RUN rm -rf internal/api/uistatic
COPY --from=ui-builder /ui/out/ internal/api/uistatic/
COPY --from=mcp-ui-builder /mcp-ui/dist/console.html internal/api/mcp/ui/dist/console.html

ARG TARGETOS
ARG TARGETARCH
# Build identity — stamped into every served endpoint (GetSystemStatus,
# paprika_build_info, MCP initialize). Release builds pass the tag.
ARG VERSION=dev
ARG GIT_COMMIT=none
ARG BUILD_DATE=unknown

# Build
# Docker buildx supplies TARGETARCH in CI. The amd64 fallback keeps local builds
# compatible with the current VKE node architecture. Keep Go's compiler cache
# across source-layer changes on the same builder.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w -X github.com/benebsworth/paprika/internal/version.Version=${VERSION} -X github.com/benebsworth/paprika/internal/version.Commit=${GIT_COMMIT} -X github.com/benebsworth/paprika/internal/version.Date=${BUILD_DATE}" -o manager ./cmd
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o insights ./cmd/paprika-insights

# Distroless static target (`docker build --target distroless`):
# Zero shell, zero apk, zero busybox — runs the fully static CGO_ENABLED=0
# /manager (with embedded Next.js static UI and MCP console) and /insights
# binaries as nonroot (65532:65532) with built-in ca-certificates and tzdata.
# Git (go-git), Helm (SDK), S3 tar.gz (archive/tar+gzip), and native chart
# rendering are all in-process. Mount an emptyDir at /tmp when running with
# readOnlyRootFilesystem: true.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS distroless
WORKDIR /
COPY --from=builder /workspace/manager /manager
COPY --from=builder /workspace/insights /insights
COPY --from=builder /workspace/charts /charts
ENV HELM_CACHE_HOME=/tmp/helm/cache \
    HELM_CONFIG_HOME=/tmp/helm/config \
    HELM_DATA_HOME=/tmp/helm/data
USER 65532:65532
ENTRYPOINT ["/manager"]

# Default cluster image (Alpine + git~2.54): keeps git CLI available so
# repo-server and manager can perform blobless partial clones
# (internal/source/gitcli.go). Without git (as in the distroless target and
# Dockerfile.goreleaser), Paprika falls back cleanly to in-process go-git.
# The digest is the newest alpine:3.24 index. The base image ships busybox
# 1.37.0-r31. "apk upgrade" installs the fixed packages from the 3.24
# repository. Busybox 1.37.0-r35 fixes CVE-2026-38753, CVE-2026-38754,
# CVE-2026-38755 and CVE-2026-124747. The floor also changes this layer, so a
# cached layer with an older busybox cannot ship. If the repository does not
# have the fixed package, the build fails.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS runtime
WORKDIR /
RUN apk upgrade --no-cache && \
    apk add --no-cache ca-certificates "git~2.54" \
      "busybox>=1.37.0-r35" "busybox-binsh>=1.37.0-r35" "ssl_client>=1.37.0-r35" && \
    addgroup -S -g 65532 nonroot && \
    adduser -S -D -H -u 65532 -G nonroot nonroot
COPY --from=builder /workspace/manager .
COPY --from=builder /workspace/insights .
COPY --from=builder /workspace/charts /charts
ENV HELM_CACHE_HOME=/tmp/helm/cache \
    HELM_CONFIG_HOME=/tmp/helm/config \
    HELM_DATA_HOME=/tmp/helm/data
USER 65532:65532

ENTRYPOINT ["/manager"]
