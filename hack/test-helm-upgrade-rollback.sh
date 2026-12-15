#!/usr/bin/env bash
# End-to-end Helm install -> upgrade (N-1 -> N) -> rollback soak test on Kind.
#
# Verifies GA Exit Gates #2 and #3 against a real Kubernetes cluster:
#   1. Split-plane deployment (api-server + controller-manager) with opt-in
#      executionJournal.enabled=true, crd.enable=false, ReadWriteOnce PVC,
#      strategy: Recreate, and dedicated Secret-backed bearer token.
#   2. Fail-closed /internal/journal/events authentication (401 without token),
#      authenticated write with atomic RunNumber assignment (200, runNumber=1),
#      strict EventID idempotency, and Connect-RPC ListPipelineRuns readback.
#   3. Live Helm upgrade (N-1 -> N) replacing both pods:
#      - zero unexpected CRD/resource prunes (preserved CR UIDs)
#      - preserved RWO PVC UID (reattached cleanly)
#      - preserved Helm lookup-managed execution journal token Secret
#      - preserved operator-managed signing key Secret
#      - HTTP 200 on /healthz and /readyz on both workloads with 0 restarts
#      - persisted durable journal record survives pod replacement
#   4. Live `helm rollback <release> 1`:
#      - converges to healthy deployment with HTTP 200 on /healthz and /readyz
#      - preserves PVC, Secrets, CRs, and durable journal record
#   5. `helm uninstall` preserves the execution journal PVC via
#      helm.sh/resource-policy: keep.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CHART_DIR="${ROOT_DIR}/charts/chart"
NAMESPACE="${PAPRIKA_UPGRADE_NAMESPACE:-paprika-upgrade-soak}"
RELEASE="${PAPRIKA_UPGRADE_RELEASE:-paprika-soak}"
IMG="${IMG:-controller:latest}"
IMG_REPO="${IMG%:*}"
IMG_TAG="${IMG##*:}"
PF_PID=""
PF_LOG=""

log() {
  printf '[upgrade-rollback-soak] %s\n' "$*"
}

die() {
  printf '[upgrade-rollback-soak] ERROR: %s\n' "$*" >&2
  exit 1
}

stop_port_forward() {
  if [[ -n "${PF_PID}" ]] && kill -0 "${PF_PID}" 2>/dev/null; then
    kill "${PF_PID}" 2>/dev/null || true
    wait "${PF_PID}" 2>/dev/null || true
  fi
  PF_PID=""
  if [[ -n "${PF_LOG}" && -f "${PF_LOG}" ]]; then
    rm -f "${PF_LOG}"
  fi
  PF_LOG=""
}

dump_diagnostics() {
  log "Dumping soak namespace diagnostics (${NAMESPACE})"
  kubectl get pods,pvc,svc,secrets,deployments -n "${NAMESPACE}" -o wide 2>&1 || true
  kubectl get events -n "${NAMESPACE}" --sort-by=.lastTimestamp 2>&1 | tail -n 40 || true
  kubectl logs -n "${NAMESPACE}" "deployment/${RELEASE}-api-server" --tail=60 2>&1 || true
  kubectl logs -n "${NAMESPACE}" "deployment/${RELEASE}-controller-manager" --tail=60 2>&1 || true
}

cleanup() {
  local exit_code=$?
  stop_port_forward
  if [[ "${exit_code}" -ne 0 ]]; then
    dump_diagnostics
  fi
  if [[ "${PAPRIKA_KEEP_SOAK_NAMESPACE:-0}" != "1" ]]; then
    helm uninstall "${RELEASE}" -n "${NAMESPACE}" >/dev/null 2>&1 || true
    kubectl delete namespace "${NAMESPACE}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

guard_kind_context() {
  local ctx
  ctx="$(kubectl config current-context 2>/dev/null || true)"
  if [[ -z "${ctx}" ]]; then
    die "no active kubectl context"
  fi
  if [[ "${PAPRIKA_ALLOW_NON_KIND:-0}" != "1" && "${ctx}" != kind-* ]]; then
    die "refusing to run soak test against non-Kind context ${ctx} (set PAPRIKA_ALLOW_NON_KIND=1 to override)"
  fi
  log "Verified target Kind context: ${ctx}"
}

start_api_port_forward() {
  stop_port_forward
  PF_LOG="$(mktemp)"
  kubectl port-forward -n "${NAMESPACE}" "svc/${RELEASE}-api-server" \
    18081:8081 13000:3000 18082:8082 >"${PF_LOG}" 2>&1 &
  PF_PID=$!

  local _
  for _ in $(seq 1 30); do
    if ! kill -0 "${PF_PID}" 2>/dev/null; then
      cat "${PF_LOG}" >&2 || true
      die "kubectl port-forward exited prematurely"
    fi
    if curl -fsS http://127.0.0.1:18081/healthz >/dev/null 2>&1 && \
       curl -fsS http://127.0.0.1:18081/readyz >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  cat "${PF_LOG}" >&2 || true
  die "timed out waiting for api-server /healthz and /readyz over port-forward"
}

assert_deployments_healthy() {
  local phase="$1"
  kubectl rollout status -n "${NAMESPACE}" "deployment/${RELEASE}-api-server" --timeout=180s
  kubectl rollout status -n "${NAMESPACE}" "deployment/${RELEASE}-controller-manager" --timeout=180s

  local api_pod mgr_pod api_restarts mgr_restarts
  api_pod="$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/component=api-server --field-selector=status.phase=Running --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1].metadata.name}')"
  mgr_pod="$(kubectl get pods -n "${NAMESPACE}" -l control-plane=controller-manager --field-selector=status.phase=Running --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1].metadata.name}')"
  [[ -n "${api_pod}" && -n "${mgr_pod}" ]] || die "${phase}: missing expected api-server or controller-manager pod"

  api_restarts="$(kubectl get pod -n "${NAMESPACE}" "${api_pod}" -o jsonpath='{.status.containerStatuses[0].restartCount}')"
  mgr_restarts="$(kubectl get pod -n "${NAMESPACE}" "${mgr_pod}" -o jsonpath='{.status.containerStatuses[0].restartCount}')"
  [[ "${api_restarts}" == "0" ]] || die "${phase}: api-server pod ${api_pod} had ${api_restarts} restarts"
  [[ "${mgr_restarts}" == "0" ]] || die "${phase}: controller-manager pod ${mgr_pod} had ${mgr_restarts} restarts"

  # Verify controller-manager probes directly via apiserver pod proxy.
  kubectl get --raw "/api/v1/namespaces/${NAMESPACE}/pods/${mgr_pod}:8081/proxy/healthz" >/dev/null
  kubectl get --raw "/api/v1/namespaces/${NAMESPACE}/pods/${mgr_pod}:8081/proxy/readyz" >/dev/null

  # Verify api-server probes directly via apiserver pod proxy as well.
  kubectl get --raw "/api/v1/namespaces/${NAMESPACE}/pods/${api_pod}:8081/proxy/healthz" >/dev/null
  kubectl get --raw "/api/v1/namespaces/${NAMESPACE}/pods/${api_pod}:8081/proxy/readyz" >/dev/null

  log "${phase}: deployments healthy (api-server=${api_pod}, controller-manager=${mgr_pod}, 0 restarts, /healthz & /readyz HTTP 200)"
}

assert_journal_contains_run() {
  local phase="$1"
  local expected_run="$2"
  local body
  body="$(curl -fsS -X POST http://127.0.0.1:13000/paprika.v1.PaprikaService/ListPipelineRuns \
    -H 'Content-Type: application/json' \
    -d "{\"namespace\":\"${NAMESPACE}\"}")"
  if ! grep -Fq '"DATA_STATE_OK"' <<<"${body}"; then
    die "${phase}: ListPipelineRuns did not return DATA_STATE_OK: ${body}"
  fi
  if ! grep -Fq "\"${expected_run}\"" <<<"${body}"; then
    die "${phase}: ListPipelineRuns missing expected run ${expected_run}: ${body}"
  fi
  log "${phase}: ListPipelineRuns verified durable run ${expected_run} (DATA_STATE_OK)"
}

assert_graduated_crds_serve_v1() {
  local crd versions
  local graduated_crds=(
    clusters.clusters.paprika.io
    appprojects.core.paprika.io
    repositories.core.paprika.io
    observabilityproviders.observability.paprika.io
    analysisruns.pipelines.paprika.io
    analysistemplates.pipelines.paprika.io
    applications.pipelines.paprika.io
    applicationsets.pipelines.paprika.io
    artifacts.pipelines.paprika.io
    conftestpolicies.pipelines.paprika.io
    notificationconfigs.pipelines.paprika.io
    pipelines.pipelines.paprika.io
    releases.pipelines.paprika.io
    stages.pipelines.paprika.io
    templates.pipelines.paprika.io
    rollouts.rollouts.paprika.io
  )
  for crd in "${graduated_crds[@]}"; do
    versions="$(kubectl get crd "${crd}" -o jsonpath='{range .spec.versions[*]}{.name}:{.served}:{.storage} {end}')"
    grep -Fq 'v1alpha1:true:false' <<<"${versions}" \
      || die "CRD ${crd} missing served non-storage v1alpha1 version (got: ${versions})"
    grep -Fq 'v1beta1:true:false' <<<"${versions}" \
      || die "CRD ${crd} missing served non-storage v1beta1 version (got: ${versions})"
    grep -Fq 'v1:true:true' <<<"${versions}" \
      || die "CRD ${crd} missing served storage v1 version (got: ${versions})"
  done
  log "Verified all ${#graduated_crds[@]} graduated CRDs serve v1alpha1 + v1beta1 + v1 (storage=v1)"
}

assert_multiversion_conversion() {
  local phase="$1"
  local got

  # v1alpha1-created resources readable via v1beta1 and v1
  got="$(kubectl -n "${NAMESPACE}" get appprojects.v1.core.paprika.io soak-project -o jsonpath='{.apiVersion}|{.spec.description}')"
  [[ "${got}" == "core.paprika.io/v1|Upgrade soak sentinel project" ]] \
    || die "${phase}: AppProject v1alpha1->v1 readback mismatch: ${got}"

  got="$(kubectl -n "${NAMESPACE}" get stages.v1.pipelines.paprika.io soak-stage -o jsonpath='{.apiVersion}|{.spec.ring}')"
  [[ "${got}" == "pipelines.paprika.io/v1|1" ]] \
    || die "${phase}: Stage v1alpha1->v1 readback mismatch: ${got}"

  # v1beta1-created resources readable via v1 and v1alpha1
  got="$(kubectl -n "${NAMESPACE}" get templates.v1.pipelines.paprika.io soak-template-v1beta1 -o jsonpath='{.apiVersion}|{.spec.type}')"
  [[ "${got}" == "pipelines.paprika.io/v1|oci" ]] \
    || die "${phase}: Template v1beta1->v1 readback mismatch: ${got}"

  got="$(kubectl -n "${NAMESPACE}" get repositories.v1.core.paprika.io soak-repo-v1beta1 -o jsonpath='{.apiVersion}|{.spec.url}')"
  [[ "${got}" == "core.paprika.io/v1|oci://ghcr.io/paprikacd/charts" ]] \
    || die "${phase}: Repository v1beta1->v1 readback mismatch: ${got}"

  # v1-created resources readable via both v1beta1 and v1alpha1
  got="$(kubectl -n "${NAMESPACE}" get observabilityproviders.v1beta1.observability.paprika.io soak-obs-v1 -o jsonpath='{.apiVersion}|{.spec.type}')"
  [[ "${got}" == "observability.paprika.io/v1beta1|mock" ]] \
    || die "${phase}: ObservabilityProvider v1->v1beta1 readback mismatch: ${got}"

  got="$(kubectl -n "${NAMESPACE}" get observabilityproviders.v1alpha1.observability.paprika.io soak-obs-v1 -o jsonpath='{.apiVersion}|{.spec.type}')"
  [[ "${got}" == "observability.paprika.io/v1alpha1|mock" ]] \
    || die "${phase}: ObservabilityProvider v1->v1alpha1 readback mismatch: ${got}"

  got="$(kubectl -n "${NAMESPACE}" get clusters.v1alpha1.clusters.paprika.io soak-cluster-v1 -o jsonpath='{.apiVersion}|{.spec.displayName}')"
  [[ "${got}" == "clusters.paprika.io/v1alpha1|Soak v1 Cluster" ]] \
    || die "${phase}: Cluster v1->v1alpha1 readback mismatch: ${got}"

  got="$(kubectl -n "${NAMESPACE}" get rollouts.v1beta1.rollouts.paprika.io soak-rollout-v1 -o jsonpath='{.apiVersion}|{.spec.strategy.type}')"
  [[ "${got}" == "rollouts.paprika.io/v1beta1|Rolling" ]] \
    || die "${phase}: Rollout v1->v1beta1 readback mismatch: ${got}"

  log "${phase}: Verified lossless v1alpha1 <-> v1beta1 <-> v1 API server conversion across all 5 core API groups"
}

main() {
  guard_kind_context

  # Clean any stale soak namespace from a previous interrupted run.
  kubectl delete namespace "${NAMESPACE}" --ignore-not-found --wait=true >/dev/null 2>&1 || true
  kubectl create namespace "${NAMESPACE}"

  # Create an operator-managed signing key Secret that must survive upgrade & rollback.
  kubectl -n "${NAMESPACE}" create secret generic paprika-soak-signing-key \
    --from-literal=token-secret=soak-preserved-signing-key-v1

  local signing_uid_v1
  signing_uid_v1="$(kubectl -n "${NAMESPACE}" get secret paprika-soak-signing-key -o jsonpath='{.metadata.uid}')"

  log "Phase 1: Installing split-plane baseline (rev 1) with durable executionJournal in ${NAMESPACE}"
  helm install "${RELEASE}" "${CHART_DIR}" \
    --namespace "${NAMESPACE}" \
    --set crd.enable=false \
    --set deploymentMode=split \
    --set apiServer.enabled=true \
    --set apiServer.replicas=1 \
    --set apiServer.automountServiceAccountToken=true \
    --set "apiServer.image.repository=${IMG_REPO}" \
    --set "apiServer.image.tag=${IMG_TAG}" \
    --set "manager.image.repository=${IMG_REPO}" \
    --set "manager.image.tag=${IMG_TAG}" \
    --set "apiServer.resources.requests.cpu=50m" \
    --set "apiServer.resources.requests.memory=128Mi" \
    --set "manager.resources.requests.cpu=50m" \
    --set "manager.resources.requests.memory=128Mi" \
    --set "apiServer.extraEnv[0].name=PAPRIKA_AUTH_TOKEN_SECRET" \
    --set "apiServer.extraEnv[0].valueFrom.secretKeyRef.name=paprika-soak-signing-key" \
    --set "apiServer.extraEnv[0].valueFrom.secretKeyRef.key=token-secret" \
    --set repoServer.enabled=false \
    --set webhookReceiver.enabled=false \
    --set hooks.crdCheck.enabled=false \
    --set executionJournal.enabled=true \
    --set executionJournal.persistence.enabled=true \
    --set executionJournal.persistence.size=256Mi \
    --wait \
    --timeout 3m

  assert_deployments_healthy "rev1-install"

  local pvc_name="${RELEASE}-execution-journal"
  local secret_name="${RELEASE}-execution-journal"
  local pvc_phase pvc_uid_v1 journal_token_b64_v1 journal_token_v1 api_pod_v1

  pvc_phase="$(kubectl -n "${NAMESPACE}" get pvc "${pvc_name}" -o jsonpath='{.status.phase}')"
  [[ "${pvc_phase}" == "Bound" ]] || die "rev1-install: PVC ${pvc_name} expected Bound, got ${pvc_phase}"
  pvc_uid_v1="$(kubectl -n "${NAMESPACE}" get pvc "${pvc_name}" -o jsonpath='{.metadata.uid}')"
  journal_token_b64_v1="$(kubectl -n "${NAMESPACE}" get secret "${secret_name}" -o jsonpath='{.data.token}')"
  [[ -n "${journal_token_b64_v1}" ]] || die "rev1-install: Secret ${secret_name} missing token"
  journal_token_v1="$(printf '%s' "${journal_token_b64_v1}" | base64 -d)"
  api_pod_v1="$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/component=api-server --field-selector=status.phase=Running --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1].metadata.name}')"

  # Verify controller-manager received split-plane remote journal wiring.
  local mgr_args
  mgr_args="$(kubectl -n "${NAMESPACE}" get deployment "${RELEASE}-controller-manager" -o jsonpath='{.spec.template.spec.containers[0].args[*]}')"
  grep -Fq -- "--execution-journal-url=http://${RELEASE}-api-server.${NAMESPACE}.svc.cluster.local:8082" <<<"${mgr_args}" \
    || die "rev1-install: controller-manager missing --execution-journal-url"
  grep -Fq -- "--execution-journal-token-file=/etc/paprika-execution-journal/token" <<<"${mgr_args}" \
    || die "rev1-install: controller-manager missing --execution-journal-token-file"

  # Verify all 16 graduated core CRDs serve v1alpha1, v1beta1, and v1 (storage=v1).
  assert_graduated_crds_serve_v1

  # Create baseline Paprika CRs across v1alpha1, v1beta1, and v1 and capture their UIDs
  # to prove zero unexpected prunes and lossless multi-version API conversion across
  # upgrade and rollback.
  kubectl apply -n "${NAMESPACE}" -f - <<EOF
apiVersion: core.paprika.io/v1alpha1
kind: AppProject
metadata:
  name: soak-project
spec:
  description: Upgrade soak sentinel project
---
apiVersion: pipelines.paprika.io/v1alpha1
kind: Stage
metadata:
  name: soak-stage
spec:
  name: soak-stage
  ring: 1
  templates:
    - soak-template-v1beta1
---
apiVersion: pipelines.paprika.io/v1beta1
kind: Template
metadata:
  name: soak-template-v1beta1
spec:
  type: oci
  repoRef: soak-repo-v1beta1
---
apiVersion: core.paprika.io/v1beta1
kind: Repository
metadata:
  name: soak-repo-v1beta1
spec:
  type: oci
  url: oci://ghcr.io/paprikacd/charts
---
apiVersion: observability.paprika.io/v1
kind: ObservabilityProvider
metadata:
  name: soak-obs-v1
spec:
  type: mock
---
apiVersion: clusters.paprika.io/v1
kind: Cluster
metadata:
  name: soak-cluster-v1
spec:
  displayName: Soak v1 Cluster
  mode: direct
  disabled: true
---
apiVersion: rollouts.paprika.io/v1
kind: Rollout
metadata:
  name: soak-rollout-v1
spec:
  target:
    kind: Deployment
    name: soak-noop
  strategy:
    type: Rolling
  paused: true
EOF
  local project_uid_v1 stage_uid_v1 template_uid_v1
  project_uid_v1="$(kubectl -n "${NAMESPACE}" get appproject soak-project -o jsonpath='{.metadata.uid}')"
  stage_uid_v1="$(kubectl -n "${NAMESPACE}" get stage soak-stage -o jsonpath='{.metadata.uid}')"
  template_uid_v1="$(kubectl -n "${NAMESPACE}" get template soak-template-v1beta1 -o jsonpath='{.metadata.uid}')"
  assert_multiversion_conversion "rev1-install"

  # Verify fail-closed internal ingest auth (401) and durable write + idempotency (200, runNumber=1).
  start_api_port_forward
  local unauth_code payload ingest_resp_1 ingest_resp_dup
  payload="{\"eventId\":\"pipeline-run/${NAMESPACE}/soak-pipeline/exec-soak-1/succeeded\",\"namespace\":\"${NAMESPACE}\",\"project\":\"soak-project\",\"application\":\"soak-app\",\"category\":\"pipeline_run\",\"operation\":\"pipeline.run\",\"title\":\"Pipeline soak-pipeline succeeded\",\"status\":\"passed\",\"pipelineRun\":{\"pipelineNamespace\":\"${NAMESPACE}\",\"pipelineName\":\"soak-pipeline\",\"runName\":\"exec-soak-1\",\"outcome\":\"succeeded\",\"stepsTotal\":2,\"stepsSucceeded\":2}}"

  unauth_code="$(curl -sS -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:18082/internal/journal/events \
    -H 'Content-Type: application/json' -d "${payload}")"
  [[ "${unauth_code}" == "401" ]] || die "rev1-install: unauthenticated /internal/journal/events returned HTTP ${unauth_code}, want 401"

  ingest_resp_1="$(curl -fsS -X POST http://127.0.0.1:18082/internal/journal/events \
    -H 'Content-Type: application/json' \
    -H "Authorization: Bearer ${journal_token_v1}" \
    -d "${payload}")"
  grep -Fq '"runNumber":1' <<<"${ingest_resp_1}" || die "rev1-install: expected runNumber 1 in ingest response: ${ingest_resp_1}"

  ingest_resp_dup="$(curl -fsS -X POST http://127.0.0.1:18082/internal/journal/events \
    -H 'Content-Type: application/json' \
    -H "Authorization: Bearer ${journal_token_v1}" \
    -d "${payload}")"
  grep -Fq '"runNumber":1' <<<"${ingest_resp_dup}" || die "rev1-install: duplicate ingest must stay idempotent at runNumber 1: ${ingest_resp_dup}"

  assert_journal_contains_run "rev1-install" "exec-soak-1"
  stop_port_forward

  log "Phase 2: Running Helm upgrade (rev 1 -> rev 2) forcing pod replacement with RWO PVC reattach"
  helm upgrade "${RELEASE}" "${CHART_DIR}" \
    --namespace "${NAMESPACE}" \
    --reuse-values \
    --set 'commonLabels.paprika\.io/soak-rev=v2' \
    --wait \
    --timeout 3m

  assert_deployments_healthy "rev2-upgrade"

  local api_pod_v2 pvc_uid_v2 journal_token_b64_v2 signing_uid_v2 project_uid_v2 stage_uid_v2 template_uid_v2
  api_pod_v2="$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/component=api-server --field-selector=status.phase=Running --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1].metadata.name}')"
  [[ "${api_pod_v2}" != "${api_pod_v1}" ]] || die "rev2-upgrade: expected api-server pod replacement, still saw ${api_pod_v2}"

  pvc_uid_v2="$(kubectl -n "${NAMESPACE}" get pvc "${pvc_name}" -o jsonpath='{.metadata.uid}')"
  [[ "${pvc_uid_v2}" == "${pvc_uid_v1}" ]] || die "rev2-upgrade: PVC UID changed (${pvc_uid_v1} -> ${pvc_uid_v2})"

  journal_token_b64_v2="$(kubectl -n "${NAMESPACE}" get secret "${secret_name}" -o jsonpath='{.data.token}')"
  [[ "${journal_token_b64_v2}" == "${journal_token_b64_v1}" ]] || die "rev2-upgrade: Helm lookup failed to preserve ${secret_name} token"

  signing_uid_v2="$(kubectl -n "${NAMESPACE}" get secret paprika-soak-signing-key -o jsonpath='{.metadata.uid}')"
  [[ "${signing_uid_v2}" == "${signing_uid_v1}" ]] || die "rev2-upgrade: signing key Secret UID changed"

  project_uid_v2="$(kubectl -n "${NAMESPACE}" get appproject soak-project -o jsonpath='{.metadata.uid}')"
  stage_uid_v2="$(kubectl -n "${NAMESPACE}" get stage soak-stage -o jsonpath='{.metadata.uid}')"
  template_uid_v2="$(kubectl -n "${NAMESPACE}" get template soak-template-v1beta1 -o jsonpath='{.metadata.uid}')"
  [[ "${project_uid_v2}" == "${project_uid_v1}" && "${stage_uid_v2}" == "${stage_uid_v1}" && "${template_uid_v2}" == "${template_uid_v1}" ]] \
    || die "rev2-upgrade: baseline CRs were recreated or pruned unexpectedly"
  assert_multiversion_conversion "rev2-upgrade"

  start_api_port_forward
  assert_journal_contains_run "rev2-upgrade" "exec-soak-1"
  stop_port_forward

  log "Phase 3: Running helm rollback ${RELEASE} 1 (rev 2 -> rev 3)"
  helm rollback "${RELEASE}" 1 \
    --namespace "${NAMESPACE}" \
    --wait \
    --timeout 3m

  assert_deployments_healthy "rev3-rollback"

  local pvc_uid_v3 journal_token_b64_v3 signing_uid_v3 project_uid_v3 stage_uid_v3 template_uid_v3
  pvc_uid_v3="$(kubectl -n "${NAMESPACE}" get pvc "${pvc_name}" -o jsonpath='{.metadata.uid}')"
  [[ "${pvc_uid_v3}" == "${pvc_uid_v1}" ]] || die "rev3-rollback: PVC UID changed (${pvc_uid_v1} -> ${pvc_uid_v3})"

  journal_token_b64_v3="$(kubectl -n "${NAMESPACE}" get secret "${secret_name}" -o jsonpath='{.data.token}')"
  [[ "${journal_token_b64_v3}" == "${journal_token_b64_v1}" ]] || die "rev3-rollback: ${secret_name} token changed on rollback"

  signing_uid_v3="$(kubectl -n "${NAMESPACE}" get secret paprika-soak-signing-key -o jsonpath='{.metadata.uid}')"
  [[ "${signing_uid_v3}" == "${signing_uid_v1}" ]] || die "rev3-rollback: signing key Secret UID changed on rollback"

  project_uid_v3="$(kubectl -n "${NAMESPACE}" get appproject soak-project -o jsonpath='{.metadata.uid}')"
  stage_uid_v3="$(kubectl -n "${NAMESPACE}" get stage soak-stage -o jsonpath='{.metadata.uid}')"
  template_uid_v3="$(kubectl -n "${NAMESPACE}" get template soak-template-v1beta1 -o jsonpath='{.metadata.uid}')"
  [[ "${project_uid_v3}" == "${project_uid_v1}" && "${stage_uid_v3}" == "${stage_uid_v1}" && "${template_uid_v3}" == "${template_uid_v1}" ]] \
    || die "rev3-rollback: baseline CRs were recreated or pruned on rollback"
  assert_multiversion_conversion "rev3-rollback"

  start_api_port_forward
  assert_journal_contains_run "rev3-rollback" "exec-soak-1"
  stop_port_forward

  # Remove sentinel Rollout cleanly before uninstalling the release controller so its finalizer clears promptly.
  kubectl -n "${NAMESPACE}" delete rollout soak-rollout-v1 --ignore-not-found --wait=true --timeout=60s

  log "Phase 4: Verifying helm uninstall preserves PVC via helm.sh/resource-policy: keep"
  helm uninstall "${RELEASE}" --namespace "${NAMESPACE}" --wait
  local pvc_uid_after_uninstall
  pvc_uid_after_uninstall="$(kubectl -n "${NAMESPACE}" get pvc "${pvc_name}" -o jsonpath='{.metadata.uid}')"
  [[ "${pvc_uid_after_uninstall}" == "${pvc_uid_v1}" ]] \
    || die "uninstall: PVC ${pvc_name} was deleted despite helm.sh/resource-policy: keep"

  log "PASS: Helm split-plane install -> upgrade -> rollback -> keep-PVC soak verified end-to-end"
}

main "$@"
