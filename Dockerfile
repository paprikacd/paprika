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

# Copy the UI static export into the embed directory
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

# Alpine: runtime needs ca-certificates for outbound TLS and tar (busybox) for
# S3 archives. Helm rendering is in-process (Helm SDK).
# git (the 2.54 series; the CLI backend needs >= 2.44): the cluster image's repo
# server and manager fetch git sources with the git CLI as a blobless partial
# clone, so only the files under a source's path are downloaded
# (internal/source/gitcli.go). Without it they fall back to go-git, which
# downloads every blob of the tip tree. The release image (Dockerfile.goreleaser)
# deliberately ships no git and uses go-git.
FROM alpine:3.24
WORKDIR /
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates "git~2.54" && \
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
