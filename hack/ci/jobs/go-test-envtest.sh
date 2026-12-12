#!/usr/bin/env bash
# Local mirror of the ci.yml job "go-test-envtest" (Go race tests (envtest)).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init go-test-envtest
export GOTOOLCHAIN=auto # ci.yml job env

# ci.yml: Checkout / Reclaim self-hosted runner disk / Set up Go / Cache envtest binaries -> snapshot and tools.sh.

# ci.yml: Run envtest race tests
make test-race-envtest
cached=0
if [ -n "${PAPRIKA_CI_ARTIFACT_DIR:-}" ] && [ -f "$PAPRIKA_CI_ARTIFACT_DIR/go-test-envtest.log" ]; then
  cached=$(grep -cE '^ok[[:space:]].*\(cached\)$' "$PAPRIKA_CI_ARTIFACT_DIR/go-test-envtest.log" || true)
fi
ci_log "go-test-envtest: $cached package(s) reused cached results; run task ci FRESH=1 to rerun all"
