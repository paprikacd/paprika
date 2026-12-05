#!/usr/bin/env bash
# Build the server from this checkout and run a native Deployment lifecycle on a private Kind cluster.
set -eu -o pipefail
umask 077
mode=${1:-verify}
case "$mode" in verify|serve) ;; *) echo "Usage: $0 [verify|serve]" >&2; exit 2 ;; esac
cd "$(dirname "$0")/../.."
out=${PAPRIKA_NODE_EVIDENCE:?set PAPRIKA_NODE_EVIDENCE to the evidence directory}
provider=${PAPRIKA_NODE_PROVIDER:-agent37}
case "$provider" in
  agent37) instance=${PAPRIKA_NODE_INSTANCE:-${PAPRIKA_AGENT37_INSTANCE:?set the Agent37 worker ID}}; : "${AGENT37_API_KEY:?set the workspace credential}" ;;
  sail) instance=${PAPRIKA_NODE_INSTANCE:?set the Sailbox ID}; : "${SAIL_API_KEY:?set the Sail credential}" ;;
  boat) instance=${PAPRIKA_NODE_INSTANCE:?set the Boat sandbox ID}; : "${BOAT_API_KEY:?set the Boat API key}" ;;
  micropod-local) instance=local-micropod; [[ "$mode" == serve ]] || { echo "Use serve with the local Micropod worker" >&2; exit 2; } ;;
  *) echo "Unknown node provider" >&2; exit 2 ;;
esac
node="paprika-$provider"
if [[ -n "${PAPRIKA_VERIFY_PROMETHEUS_URL:-}${PAPRIKA_VERIFY_TEMPO_URL:-}" ]]; then
  : "${PAPRIKA_NODE_OTLP_ENDPOINT:?enable OTLP for backend verification}" "${PAPRIKA_VERIFY_PROMETHEUS_URL:?set the metric backend}" "${PAPRIKA_VERIFY_TEMPO_URL:?set the trace backend}"
fi
mkdir -p "$out"
if [[ "$mode" == verify ]]; then test ! -e "$out/deployment-receipt.json"; fi
work=$(mktemp -d "${TMPDIR:-/tmp}/paprika-server.XXXXXXXX")
cluster="paprika-deploy-$(python3 -c 'import uuid; print(uuid.uuid4().hex[:12])')"
export KUBECONFIG="$work/kubeconfig"
server_pid=
bridge_pid=
owned=
drain_worker() {
  kill -TERM "$bridge_pid" 2>/dev/null || true
  if ! wait "$bridge_pid"; then
    bridge_pid=
    echo "Worker drain unconfirmed for $instance. See $out/worker.log." >&2
    return 1
  fi
  bridge_pid=
}
cleanup() {
  status=$?
  trap - EXIT
  if [[ -n "$bridge_pid" ]]; then
    if ! drain_worker && [[ "$status" == 0 ]]; then status=1; fi
  fi
  if [[ -n "$server_pid" ]]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" || true
  fi
  if [[ -n "$owned" ]]; then
    if ! kind delete cluster --name "$cluster" --kubeconfig "$KUBECONFIG"; then status=1; fi
  fi
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
go build -p 4 -o "$work/manager" ./cmd
existing=$(kind get clusters)
if grep -Fxq "$cluster" <<< "$existing"; then exit 1; fi
owned=yes
kind create cluster --name "$cluster" --kubeconfig "$KUBECONFIG" --wait 180s
test "$(kubectl config current-context)" = "kind-$cluster"
kubectl create namespace paprika-system
kubectl create namespace paprika-lifecycle
kubectl apply --server-side -f config/crd/bases >/dev/null
kubectl wait --for=condition=Established --timeout=90s crd --all >/dev/null
kubectl -n paprika-lifecycle apply -f - <<'YAML'
apiVersion: core.paprika.io/v1alpha1
kind: AppProject
metadata:
  name: default
  namespace: paprika-lifecycle
spec:
  kinds: [Deployment]
  destinations:
    - server: "*"
      namespace: paprika-lifecycle
YAML
read -r api_port probe_port default_metrics_port < <(python3 - <<'PY'
import socket
with socket.socket() as api, socket.socket() as probe, socket.socket() as metrics:
    api.bind(("127.0.0.1", 0))
    probe.bind(("127.0.0.1", 0))
    metrics.bind(("127.0.0.1", 0))
    print(api.getsockname()[1], probe.getsockname()[1], metrics.getsockname()[1])
PY
)
bridge_metrics_port=${PAPRIKA_NODE_METRICS_PORT:-$default_metrics_port}
if [[ "$bridge_metrics_port" == 0 ]]; then bridge_metrics_port=$default_metrics_port; fi
if ! [[ "$bridge_metrics_port" =~ ^[0-9]{1,5}$ ]] || (( 10#$bridge_metrics_port < 1 || 10#$bridge_metrics_port > 65535 )); then exit 2; fi
otel_env=()
manager_metrics=0
if [[ -n "${PAPRIKA_NODE_OTLP_ENDPOINT:-}" ]]; then
  metrics_port=${PAPRIKA_OPERATOR_METRICS_PORT:-18081}
  if ! [[ "$metrics_port" =~ ^[0-9]{1,5}$ ]] || (( 10#$metrics_port < 1 || 10#$metrics_port > 65535 )); then exit 2; fi
  manager_metrics="127.0.0.1:$metrics_port"
  read -r collector insecure < <(python3 - "$PAPRIKA_NODE_OTLP_ENDPOINT" <<'PYURL'
import sys
from urllib.parse import urlsplit
url = urlsplit(sys.argv[1])
if url.scheme not in ("http","https") or not url.hostname or url.username or url.password or url.path not in ("","/") or url.query or url.fragment:
    raise SystemExit("Invalid collector origin")
print(url.netloc, str(url.scheme == "http").lower())
PYURL
)
  otel_env=("OTEL_EXPORTER_OTLP_ENDPOINT=$collector" "OTEL_EXPORTER_OTLP_PROTOCOL=http"
            "OTEL_EXPORTER_OTLP_INSECURE=$insecure" "OTEL_SERVICE_NAME=paprika-operator")
fi
env ${otel_env[@]+"${otel_env[@]}"} ENABLE_WEBHOOKS=false PAPRIKA_CACHE_BACKEND=memory \
  PAPRIKA_COMPUTE_BRIDGE_PORTS="$node=$bridge_metrics_port" "$work/manager" operator \
  --operator-namespace=paprika-system --metrics-bind-address="$manager_metrics" --metrics-secure=false --inline-webhook-bind-address= \
  --ui-bind-address="127.0.0.1:$api_port" --health-probe-bind-address="127.0.0.1:$probe_port" \
  >"$out/manager.log" 2>&1 &
server_pid=$!
for ((i=0; i<90; i++)); do
  if curl -fsS "http://127.0.0.1:$probe_port/readyz" >/dev/null 2>&1; then break; fi
  if ! kill -0 "$server_pid"; then tail -40 "$out/manager.log" >&2; exit 1; fi
  sleep 1
done
curl -fsS "http://127.0.0.1:$probe_port/readyz" >/dev/null
python3 -u hack/agent37-node/controller.py --kubeconfig "$KUBECONFIG" --context "kind-$cluster" \
  --metrics-url-file "$work/metrics-url" --metrics-port "$bridge_metrics_port" \
  --provider "$provider" --node "$node" --namespace paprika-lifecycle --instance "$instance" \
  --local-state-dir "$work/guest" \
  --drain-on-exit >"$out/worker.log" 2>&1 &
bridge_pid=$!
for ((i=0; i<45; i++)); do
  if kubectl get node "$node" >/dev/null 2>&1; then break; fi
  if ! kill -0 "$bridge_pid"; then cat "$out/worker.log" >&2; exit 1; fi
  sleep 1
done
kubectl wait --for=condition=Ready "node/$node" --timeout=90s
metrics_url=$(cat "$work/metrics-url")
if [[ "$mode" == serve ]]; then
  printf 'Node metrics: %s/stats/summary\nMetrics stream: %s/stats/stream\n' "$metrics_url" "$metrics_url"
  printf 'Paprika API: http://127.0.0.1:%s\nKubeconfig: %s\n' "$api_port" "$KUBECONFIG"
  wait "$server_pid"
  exit
fi
if ! python3 hack/agent37-node/lifecycle.py --provider "$provider" --node "$node" --instance "$instance" --kubeconfig "$KUBECONFIG" --context "kind-$cluster" \
    --metrics-url "$metrics_url" --port "$api_port" --receipt "$work/run.json"; then
  kubectl -n paprika-lifecycle get applications.pipelines.paprika.io,stages.pipelines.paprika.io,releases.pipelines.paprika.io,deployments,replicasets,pods -o wide >&2 || true
  tail -45 "$out/manager.log" "$out/worker.log" >&2
  exit 1
fi
drain_worker
kill -TERM "$server_pid"
wait "$server_pid"
server_pid=
kind delete cluster --name "$cluster" --kubeconfig "$KUBECONFIG"
remaining=$(kind get clusters)
if grep -Fxq "$cluster" <<< "$remaining"; then exit 1; fi
owned=
python3 - "$work/run.json" "$out/deployment-receipt.json" <<'PY'
import json, pathlib, sys
receipt = json.loads(pathlib.Path(sys.argv[1]).read_text())
receipt["cleanup"]["kindClusterAbsent"] = True
pathlib.Path(sys.argv[2]).write_text(json.dumps(receipt, indent=2) + "\n")
PY

if [[ -n "${PAPRIKA_VERIFY_PROMETHEUS_URL:-}" ]]; then
  python3 hack/agent37-node/verify_observability.py "$out/deployment-receipt.json" >"$work/telemetry.json"
  mv "$work/telemetry.json" "$out/telemetry-receipt.json"
fi
