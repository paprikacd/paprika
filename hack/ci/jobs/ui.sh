#!/usr/bin/env bash
# Local mirror of the ci.yml job "ui" (UI, Insights and MCP console).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init ui

# ci.yml: Set up Node.js -> PATH carries the pinned Node.js install (hack/ci/lib.sh).
# ci.yml: Reclaim self-hosted runner disk / Cache Next.js build -> not mirrored.

# ci.yml: Install dependencies
ci_npm_ci ui

# ci.yml: Insights package checks
(cd ui/packages/insights && npm run test && npm run typecheck && npm run lint && npm run boundary && npm run test:scripts)

# ci.yml: Build Insights embed bundle (typecheck ran above, so vite build alone)
(cd ui/packages/insights && npx vite build)

# ci.yml: Install widget lab dependencies
ci_npm_ci ui/packages/insights/lab

# ci.yml: Test
(cd ui && npm test)

# ci.yml: Widget lab tests
(cd ui/packages/insights/lab && npm test -- --maxWorkers=2)

# ci.yml: Build widget lab gallery
(cd ui/packages/insights/lab && npm run build)

# ci.yml: Check gallery size budget
node hack/verify-landing-charts.mjs --gallery ui/packages/insights/lab/dist

# ci.yml: Browser-render worker, visual probe and E2E manifest tests
(cd ui && node --test render-worker.test.mjs dashboard-probe.test.mjs e2e/fixtures/visual-matrix-diff.test.mjs e2e/insights-suites.test.mjs)

# ci.yml: Test the TypeScript package
(cd sdk/typescript && node --test)

# ci.yml: Lint
(cd ui && npm run lint)

# ci.yml: Build
(cd ui && npm run build)

# ci.yml: Check Insights first-view size budget
(cd ui && node scripts/check-insights-budget.mjs)

# ci.yml: Install MCP console dependencies
ci_npm_ci internal/api/mcp/ui

# ci.yml: Check MCP console types
(cd internal/api/mcp/ui && npm run check)

# ci.yml: Test MCP console and plugin contracts
(cd internal/api/mcp/ui && npm test)

# ci.yml: Build embedded MCP console
(cd internal/api/mcp/ui && npm run build)

# ci.yml: Check committed MCP console bundle
git diff --exit-code -- internal/api/mcp/ui/dist/console.html
