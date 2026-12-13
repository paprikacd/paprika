#!/usr/bin/env bash
# Local mirror of the ci.yml job "contracts" (Helm, Terraform, release & distribution contracts).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init contracts
export GOTOOLCHAIN=auto # ci.yml job env

# ci.yml uses RUNNER_TEMP for scratch files; the job's private temp directory plays that role.
export RUNNER_TEMP="$CI_JOB_TMP"

# ci.yml: Checkout / Reclaim self-hosted runner disk / Set up Go, Node, Helm, Task, Terraform, GoReleaser -> tools.sh.

# ci.yml: Verify Helm chart boundaries and templates
bash hack/test-oidc-secret-rendering.sh
bash hack/test-oidc-deployment-migration.sh
bash hack/compare-helm-chart.sh --self-test
bash hack/test-satellite-chart-rendering.sh
bash hack/test-observability-chart-rendering.sh
bash hack/test-observability-addon-rendering.sh
helm lint charts/chart/
helm template paprika charts/chart/
helm template paprika charts/chart/ --values deploy/test-values.yaml

# ci.yml: Reject OIDC without clientID
# Regression guard: an empty client ID used to render --auth-oidc-client-id= and crash-loop the api-server at startup.
if helm template paprika charts/chart/ \
  --set auth.oidc.enabled=true --set auth.oidc.clientID= \
  2> "${RUNNER_TEMP}/oidc-render-err.txt"; then
  echo "expected render failure for oidc.enabled without clientID" >&2
  exit 1
fi
grep -q "auth.oidc.clientID is required" "${RUNNER_TEMP}/oidc-render-err.txt"

# ci.yml: Validate rendered args across value matrices
task chart:validate

# ci.yml: Validate and test isolated Terraform configuration
bash hack/test-terraform.sh

# ci.yml: Test the Terraform provider
(cd terraform/provider && export TF_ACC=1 && go test ./...)

# ci.yml: Verify distribution entrypoints
bash hack/test-cli-install.sh
bash hack/test-taskfile-contract.sh
bash hack/test-landing-install.sh
node --test test/paprika-plugin-installer.test.mjs

# ci.yml: Verify release configuration
bash hack/test-cli-release-contract.sh
bash hack/test-find-github-release.sh
bash hack/test-verify-release-archives.sh
bash hack/test-publish-helm-chart.sh
bash hack/test-verify-image-promotion.sh
bash hack/test-ci-phase-receipt.sh
node --test hack/ci-select-lanes.test.mjs
bash hack/test-prepare-release.sh

# ci.yml: Build and exercise host-platform CLI
# Exercises the artifact for the host platform (darwin/arm64 here, linux/amd64 on ubuntu-latest).
goreleaser check
goreleaser build --snapshot --clean --id cli --single-target
goos="$(go env GOOS)"
goarch="$(go env GOARCH)"
cli_paths="$(
  jq -r --arg goos "$goos" --arg goarch "$goarch" '.[] | select(
    .type == "Binary" and
    .name == "paprika" and
    .goos == $goos and
    .goarch == $goarch
  ) | .path' .goreleaser-dist/artifacts.json
)"
cli_count="$(grep -c . <<<"$cli_paths" || true)"
if [[ "$cli_count" -ne 1 ]]; then
  printf 'expected exactly one %s/%s CLI artifact, found %s\n' "$goos" "$goarch" "$cli_count" >&2
  exit 1
fi
cli="$cli_paths"
test -x "$cli"
"$cli" version
"$cli" login --help
"$cli" status --help
"$cli" version --help
help_output="$($cli --help)"
grep -Eq '(^|[[:space:]])login([[:space:]]|$)' <<<"$help_output"
grep -Eq '(^|[[:space:]])status([[:space:]]|$)' <<<"$help_output"
grep -Eq '(^|[[:space:]])version([[:space:]]|$)' <<<"$help_output"
