#!/usr/bin/env bash
# Local mirror of the ci.yml job "fleet-scale" (Controlled fleet scale gate).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init fleet-scale

# Upload fleet scale evidence (ci.yml) -> copied on exit.
ci_collect artifacts/fleet-scale

# ci.yml runs this gate on ubuntu-latest, a linux/amd64 Docker server. The gate runs both of its halves natively on
# the server it is given, linux/amd64 or linux/arm64, from that platform's image of the pinned tags, and it refuses
# any other platform. It is the whole gate here as it is there: nothing is skipped, emulated or waived.
# PAPRIKA_CI_FLEET_SCALE_DOCKER_CONTEXT selects another Docker context for this job alone; the other jobs keep the
# developer's context. See docs/guides/local-ci.md.
if [ -n "${PAPRIKA_CI_FLEET_SCALE_DOCKER_CONTEXT:-}" ]; then
  export DOCKER_CONTEXT="$PAPRIKA_CI_FLEET_SCALE_DOCKER_CONTEXT"
fi
docker info >/dev/null 2>&1 || ci_die "Docker is not running (context: ${DOCKER_CONTEXT:-default})"

# ci.yml: Run controlled scale gate
bash hack/test-fleet-scale.sh
