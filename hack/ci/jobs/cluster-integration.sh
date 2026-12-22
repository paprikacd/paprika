#!/usr/bin/env bash
# Local mirror of the ci.yml job "cluster-integration" (Kind and Helm integration).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init cluster-integration
export GOTOOLCHAIN=auto # ci.yml job env
export IMG=controller:latest # ci.yml job env
export KIND_SHA256_ARM64=b92cd615e97585de8ddade28ed5cd7feb4248d717c233eea5b03c37298900f5d # ci.yml job env
export KIND_SHA256_DARWIN_ARM64=dca67911095a110c2b5c36e26df6cac860c602033e456c0db47be498cdef1ebb # ci.yml job env

# A uniquely named kind cluster per run. Its kubeconfig entry lands in this job's private KUBECONFIG
# file, so the developer's clusters are never read or changed.
CI_CLUSTER="paprika-ci-${PAPRIKA_CI_TREE12:-local}-$$"

# Dump cluster diagnostics on failure (ci.yml: if: failure()).
ci_on_failure() {
  kubectl get pods -A -o wide || true
  kubectl get events -n paprika-system --sort-by=.lastTimestamp || true
  kubectl describe deploy,pods -n paprika-system || true
  kubectl logs -n paprika-system deploy/paprika-controller-manager --tail=80 || true
  kubectl logs -n paprika-system deploy/paprika-controller-manager --tail=80 --previous || true
  kubectl get crd | grep paprika || true
}

# Cleanup kind cluster (ci.yml: if: always()).
ci_cleanup() {
  if [ -n "${CI_CLUSTER:-}" ]; then
    if command -v kind >/dev/null 2>&1; then
      kind delete cluster --name "$CI_CLUSTER" >/dev/null 2>&1 || true
    fi
  fi
}

# ci.yml: Checkout / Set up Go / Set up Helm (v3.21.2) -> snapshot and tools.sh.

# ci.yml: Set up Docker Buildx -> the current context's builder (micropod on the owner's Macs).
docker info >/dev/null 2>&1 || ci_die "the Docker engine of context $(docker context show 2>/dev/null) does not answer; on the owner's Macs it is Micropod: check micropod machine status (never switch to another engine)"
docker buildx version >/dev/null

# ci.yml: Build manager image (file: Dockerfile.e2e-core, push: false, load: true). CI builds linux/amd64; here the host platform.
docker buildx build --load -f Dockerfile.e2e-core --tag "$IMG" .

# ci.yml: Install kind (v0.32.0, checksum-verified) -> pinned by hack/ci/tools.sh.

# ci.yml: Create kind cluster (named per run; see CI_CLUSTER above)
kind create cluster --name "$CI_CLUSTER"

# ci.yml: Load manager image
kind load docker-image "$IMG" --name "$CI_CLUSTER"

# ci.yml: Exercise Pod scheduling and agent restart. ci.yml runs it as one step, so the umask stays inside
# the subshell here, and the kubeconfig lands in the job's private temp directory.
export RUNNER_TEMP="$CI_JOB_TMP"
(
umask 077
kind get kubeconfig --name "$CI_CLUSTER" > "$RUNNER_TEMP/agent-kubeconfig"
python3 hack/test-agent-pod-scheduling.py --kubeconfig "$RUNNER_TEMP/agent-kubeconfig" \
  --context "kind-$CI_CLUSTER" --agent-image "$IMG"
)

# ci.yml: Verify split-plane metrics wiring
bash hack/test-split-metrics.sh

# ci.yml: Deploy manager via Helm
make helm-deploy

# ci.yml: Check Helm release status
make helm-status

# ci.yml: Wait for controller-manager
kubectl wait --for=condition=available deployment/paprika-controller-manager -n paprika-system --timeout=120s

# ci.yml: Verify split-plane Helm install, upgrade, and rollback soak
bash hack/test-helm-upgrade-rollback.sh
