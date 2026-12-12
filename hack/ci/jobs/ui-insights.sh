#!/usr/bin/env bash
# Local mirror of the ci.yml job "ui-insights" (Insights UI package & widget lab).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init ui-insights

# ci.yml: Set up Node.js -> PATH carries the pinned Node.js install (hack/ci/lib.sh).
# ci.yml: Reclaim self-hosted runner disk -> not mirrored.

# ci.yml: Install dependencies
ci_npm_ci ui

# ci.yml: Insights package checks
(cd ui/packages/insights && npm run test && npm run typecheck && npm run lint && npm run boundary && npm run test:scripts)

# ci.yml: Build Insights embed bundle
(cd ui/packages/insights && npx vite build)

# ci.yml: Install widget lab dependencies
ci_npm_ci ui/packages/insights/lab

# ci.yml: Widget lab tests
(cd ui/packages/insights/lab && npm test -- --maxWorkers=2)

# ci.yml: Build widget lab gallery
(cd ui/packages/insights/lab && npm run build)

# ci.yml: Check gallery size budget
node hack/verify-landing-charts.mjs --gallery ui/packages/insights/lab/dist
