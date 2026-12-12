#!/usr/bin/env bash
# Local mirror of the ci.yml job "ui-insights" (Insights UI package (shard 1/2 & build)).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init ui-insights

# ci.yml: Set up Node.js -> PATH carries the pinned Node.js install (hack/ci/lib.sh).
# ci.yml: Reclaim self-hosted runner disk -> not mirrored.

# ci.yml: Install dependencies
ci_npm_ci ui

# ci.yml: Insights package checks (shard 1/2)
(cd ui/packages/insights && npm run test -- --shard=1/2 && npm run typecheck && npm run boundary && npm run test:scripts)

# ci.yml: Build Insights embed bundle
(cd ui/packages/insights && npx vite build)
