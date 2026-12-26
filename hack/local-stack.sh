#!/usr/bin/env bash
# Start all of Paprika with mock data on this machine. It needs only Go, Node and npm, and it does
# only what is still missing: install the console's locked packages, build the console, and get a
# Kubernetes API server and etcd. Arguments go to hack/local-dev, for example --listen 127.0.0.1:3200.
#
#   hack/local-stack.sh             start the stack in the foreground
#   hack/local-stack.sh --prepare   get everything ready and stop there
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
root=$PWD

say() { printf '\n==> %s\n' "$*"; }
for tool in go node npm; do
  command -v "$tool" >/dev/null || { echo "local-stack: $tool is not installed" >&2; exit 1; }
done

prepare_console() {
  if [[ ! -f ui/node_modules/.package-lock.json || ui/package-lock.json -nt ui/node_modules/.package-lock.json ]]; then
    say "Installing the console's locked packages"
    (cd ui && PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm ci --no-audit --no-fund)
  fi
  if [[ ! -f ui/out/index.html ]] || [[ -n $(find ui/src ui/public ui/packages ui/package-lock.json ui/next.config.ts \
    -name node_modules -prune -o -type f -newer ui/out/index.html -print -quit) ]]; then
    say "Building the console"
    (cd ui && NEXT_TELEMETRY_DISABLED=1 npm run build)
  fi
}

# hack/local-dev finds these by itself: KUBEBUILDER_ASSETS first, then bin/k8s/<version>.
prepare_api_server() {
  [[ -z ${KUBEBUILDER_ASSETS:-} ]] || return 0
  ! compgen -G 'bin/k8s/*/kube-apiserver' >/dev/null || return 0
  local module=$root/hack/local-dev/apiserver version out
  version=$(cd "$module" && go list -m -f '{{.Version}}' k8s.io/kubernetes)
  out=$root/bin/k8s/${version#v}-source
  say "Building the Kubernetes API server $version and etcd, once"
  mkdir -p "$out.part"
  (cd "$module" && CGO_ENABLED=0 go build -o "$out.part/etcd" go.etcd.io/etcd/server/v3 &&
    CGO_ENABLED=0 go build -o "$out.part/kube-apiserver" k8s.io/kubernetes/cmd/kube-apiserver)
  mv "$out.part" "$out"
}

prepare_console
prepare_api_server

if [[ ${1:-} == --prepare ]]; then
  say "Ready. Start it with hack/local-stack.sh"
  exit 0
fi
say "Starting Paprika with mock data"
exec go run ./hack/local-dev "$@"
