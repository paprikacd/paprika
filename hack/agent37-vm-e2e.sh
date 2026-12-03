#!/usr/bin/env bash
# Runs inside a disposable agent37-ubuntu VM. Keep tools, build caches and
# Kind state on its persistent disk. No provider credential is needed here.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
test "$(uname -sm)" = "Linux x86_64"
docker info --format 'Docker {{.ServerVersion}} ({{.Architecture}})'

run_dir=$(mktemp -d "$HOME/paprika-acceptance.XXXXXXXX")
export TMPDIR="$run_dir/tmp" GOTMPDIR="$run_dir/tmp" PAPRIKA_SCREENSHOTS="${PAPRIKA_SCREENSHOTS:-$run_dir/evidence}"
mkdir -p "$TMPDIR" "$PAPRIKA_SCREENSHOTS" "$run_dir/bin"
export PATH="$run_dir/bin:$run_dir/go/bin:$run_dir/node/bin:$PATH"
export NEXT_TELEMETRY_DISABLED=1
download() { curl --fail --location --silent --show-error --retry 3 --output "$2" "$1"; }
check() { printf '%s  %s\n' "$1" "$2" | sha256sum --check --status; }
go_version=$(awk '$1 == "toolchain" {print $2}' go.mod)
node_version=$(cat .nvmrc)
go_arch="$go_version.linux-amd64.tar.gz"
node_arch="node-v$node_version-linux-x64"

echo "Installing the checkout's Go and Node versions, kubectl and Kind."
download "https://go.dev/dl/?mode=json&include=all" "$TMPDIR/go-releases.json"
go_sha=$(python3 - "$TMPDIR/go-releases.json" "$go_arch" <<'PY'
import json, sys
with open(sys.argv[1]) as releases:
    print(next(f["sha256"] for release in json.load(releases) for f in release["files"] if f["filename"] == sys.argv[2]))
PY
)
download "https://go.dev/dl/$go_arch" "$TMPDIR/go.tar.gz"
check "$go_sha" "$TMPDIR/go.tar.gz"
tar -xzf "$TMPDIR/go.tar.gz" -C "$run_dir"
download "https://nodejs.org/dist/v$node_version/SHASUMS256.txt" "$TMPDIR/node-sha256"
download "https://nodejs.org/dist/v$node_version/$node_arch.tar.gz" "$TMPDIR/node.tar.gz"
check "$(awk -v file="$node_arch.tar.gz" '$2 == file {print $1}' "$TMPDIR/node-sha256")" "$TMPDIR/node.tar.gz"
mkdir "$run_dir/node"
tar -xzf "$TMPDIR/node.tar.gz" --strip-components=1 -C "$run_dir/node"
download "https://kind.sigs.k8s.io/dl/v0.32.0/kind-linux-amd64" "$run_dir/bin/kind"
check 50030de23cf40a18505f20426f6a8506bedf13c6e509244bd1fa9463721b0f54 "$run_dir/bin/kind"
kube_url="https://dl.k8s.io/release/v1.36.1/bin/linux/amd64/kubectl"
download "$kube_url.sha256" "$TMPDIR/kube-sha256"
download "$kube_url" "$run_dir/bin/kubectl"
check "$(cat "$TMPDIR/kube-sha256")" "$run_dir/bin/kubectl"
chmod 0755 "$run_dir/bin/"{kind,kubectl}

echo "Building the Workloads console and preparing Chromium."
(
  cd ui
  npm ci --no-audit --no-fund
  npm exec -- playwright install chromium --only-shell
  if ! node --input-type=module -e 'import { chromium } from "playwright"; await (await chromium.launch()).close()'; then
    npm exec -- playwright install-deps chromium
  fi
  npm run build -- --webpack
)
echo "Starting the agent, browser, Connect API and fleet MCP acceptance run."
bash hack/sandbox-agent-e2e.sh
python3 - "$PAPRIKA_SCREENSHOTS/agent-receipt.json" <<'PY'
import json, pathlib, platform, subprocess, sys
receipt = pathlib.Path(sys.argv[1])
evidence = json.loads(receipt.read_text())
evidence["host"] = {
    "hostname": platform.node(),
    "kernel": platform.release(),
    "bootID": pathlib.Path("/proc/sys/kernel/random/boot_id").read_text().strip(),
    "commit": subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
}
receipt.write_text(json.dumps(evidence, indent=2) + "\n")
print("PAPRIKA_VM_RECEIPT", json.dumps(evidence, separators=(",", ":")))
PY
