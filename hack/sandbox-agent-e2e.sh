#!/usr/bin/env bash
# Run from a Paprika checkout with the console built and Playwright Chromium installed.
set -euo pipefail

cd "$(dirname "$0")/.."
test -r ui/out/dashboard/workloads/index.html
scratch=$(mktemp -d "${TMPDIR:-/tmp}/paprika-agent-e2e.XXXXXXXX")
if [[ -z "${PAPRIKA_SCREENSHOTS:-}" ]]; then
  PAPRIKA_SCREENSHOTS=$(mktemp -d "${TMPDIR:-/tmp}/paprika-agent-evidence.XXXXXXXX")
fi
export PAPRIKA_SCREENSHOTS
export PAPRIKA_AGENT_MCP_TOKEN_FILE="$scratch/mcp-credentials.json"
lab_pid=
cleanup() {
  if [[ -n "$lab_pid" ]]; then
    kill -TERM "$lab_pid" 2>/dev/null || true
    wait "$lab_pid" || true
  fi
  rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir "$scratch/image"
arch=$(docker version --format '{{.Server.Arch}}')
case "$arch" in amd64|arm64) ;; *) echo "Unsupported Docker host architecture: $arch" >&2; exit 1 ;; esac
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -p 4 -ldflags="-s -w" -o "$scratch/image/manager" ./cmd
go build -p 4 -o "$scratch/lab" ./hack/sandbox-local
printf 'FROM scratch\nCOPY --chmod=0555 manager /manager\n' > "$scratch/image/Dockerfile"
docker buildx build --platform "linux/$arch" --tag paprika-sandbox-agent:local --provenance=false \
  --output "type=docker,dest=$scratch/agent.tar" "$scratch/image"
"$scratch/lab" -kind -serve -console-dir ui/out -agent-archive "$scratch/agent.tar" -agent-pools config/samples/sandbox-compute/pools.yaml > "$scratch/lab.log" 2>&1 &
lab_pid=$!
for ((attempt=0; attempt<180; attempt++)); do
  if grep -q '^Workloads console: ' "$scratch/lab.log"; then break; fi
  if ! kill -0 "$lab_pid" 2>/dev/null; then cat "$scratch/lab.log" >&2; exit 1; fi
  sleep 2
done
PAPRIKA_WORKLOADS_URL=$(sed -n 's/^Workloads console: //p' "$scratch/lab.log")
PAPRIKA_AGENT_KUBECONFIG=$(sed -n 's/^Agent lab kubeconfig: //p' "$scratch/lab.log")
export PAPRIKA_WORKLOADS_URL PAPRIKA_AGENT_KUBECONFIG
if [[ -z "$PAPRIKA_WORKLOADS_URL" || ! -r "$PAPRIKA_AGENT_KUBECONFIG" ]]; then cat "$scratch/lab.log" >&2; exit 1; fi
cluster=$(basename "$(dirname "$PAPRIKA_AGENT_KUBECONFIG")")
python3 hack/test-agent-pod-scheduling.py --kubeconfig "$PAPRIKA_AGENT_KUBECONFIG" --context "kind-$cluster"
if ! node ui/e2e/workloads-console.e2e.mjs; then
  cat "$scratch/lab.log" >&2
  kubectl --kubeconfig "$PAPRIKA_AGENT_KUBECONFIG" -n paprika-sandbox-local get sandboxes,sandboxruns,pods -o wide >&2 || true
  exit 1
fi
kill -TERM "$lab_pid"
wait "$lab_pid"
lab_pid=
clusters=$(kind get clusters)
if grep -Fxq "$cluster" <<< "$clusters"; then echo "Kind cluster still present: $cluster" >&2; exit 1; fi
node --input-type=module - "$PAPRIKA_SCREENSHOTS/agent-receipt.json" "$cluster" <<'JS'
import assert from "node:assert/strict"
import { readFileSync, writeFileSync } from "node:fs"
const [file, cluster] = process.argv.slice(2)
const receipt = JSON.parse(readFileSync(file, "utf8"))
assert.equal(receipt.placement.pool, "linux")
assert.equal(receipt.nodeSelector["kubernetes.io/os"], "linux")
receipt.cleanup.kindCluster = cluster
receipt.cleanup.kindClusterAbsent = true
writeFileSync(file, JSON.stringify(receipt, null, 2) + "\n")
console.log("Verified workload, Pod and Kind cluster cleanup", cluster)
console.log("Agent evidence:", file)
JS
