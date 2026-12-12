#!/usr/bin/env bash
# Local mirror of the ci.yml job "go-test-insights" (Go race tests (Insights & gateway)).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init go-test-insights
export GOTOOLCHAIN=auto # ci.yml job env

# ci.yml: Checkout / Reclaim self-hosted runner disk / Set up Go -> snapshot and tools.sh.

# ci.yml: Run Insights race tests
make test-race-insights
cached=0
if [ -n "${PAPRIKA_CI_ARTIFACT_DIR:-}" ] && [ -f "$PAPRIKA_CI_ARTIFACT_DIR/go-test-insights.log" ]; then
  cached=$(grep -cE '^ok[[:space:]].*\(cached\)$' "$PAPRIKA_CI_ARTIFACT_DIR/go-test-insights.log" || true)
fi
ci_log "go-test-insights: $cached package(s) reused cached results; run task ci FRESH=1 to rerun all"
