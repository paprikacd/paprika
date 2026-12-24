#!/usr/bin/env bash
# Local mirror of the ci.yml job "go-lint" (Go and shell lint).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init go-lint
export GOTOOLCHAIN=auto # ci.yml job env

# ci.yml: Checkout / Reclaim self-hosted runner disk / Set up Go / Cache golangci-lint -> see go-test.sh.

# ci.yml: Verify linter configuration
make lint-config

# ci.yml: Run linter
make lint

# ci.yml: Lint shell scripts
shellcheck .githooks/pre-commit .githooks/pre-push \
  hack/list-go-test-packages.sh hack/ci/*.sh hack/ci/jobs/*.sh \
  hack/deploy/*.sh hack/prepare-release.sh hack/compose-release-body.sh \
  hack/verify-postgres-integration.sh hack/test-verify-postgres-integration.sh \
  hack/test-local-ci.sh hack/test-cli-release-contract.sh \
  hack/test-prepare-release.sh hack/test-taskfile-contract.sh \
  hack/publish-helm-chart.sh hack/test-publish-helm-chart.sh \
  hack/verify-image-promotion.sh hack/test-verify-image-promotion.sh \
  hack/ci-phase-receipt.sh hack/test-ci-phase-receipt.sh \
  hack/test-helm-upgrade-rollback.sh hack/test-perf-regressions.sh \
  hack/profile-hotpaths.sh
