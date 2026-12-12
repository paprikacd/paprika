#!/usr/bin/env bash
# Local mirror of the ci.yml job "ui-insights-2" (Insights UI package (shard 2/2 & lint)).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init ui-insights-2

# ci.yml: Set up Node.js -> PATH carries the pinned Node.js install (hack/ci/lib.sh).
# ci.yml: Reclaim self-hosted runner disk -> not mirrored.

# ci.yml: Install dependencies
ci_npm_ci ui

# ci.yml: Insights package checks (shard 2/2)
(cd ui/packages/insights && npm run test -- --shard=2/2 && npm run lint)
