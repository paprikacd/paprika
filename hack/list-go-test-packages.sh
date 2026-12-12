#!/usr/bin/env bash
# Partitions non-e2e Go packages into two disjoint, exhaustive test shards:
#   envtest  - packages whose *_test.go files require KUBEBUILDER_ASSETS / envtest
#   core     - all remaining packages (no envtest binaries needed)
# Bash 3.2 compatible (macOS / Cuttlefish portable).
set -euo pipefail

mode="${1:-}"
if [ "$mode" != "core" ] && [ "$mode" != "envtest" ]; then
  echo "usage: $0 <core|envtest>" >&2
  exit 2
fi

shopt -s nullglob

while IFS=' ' read -r import_path dir; do
  [ -n "$import_path" ] || continue
  case "$import_path" in
    */e2e|*/e2e/*) continue ;;
  esac
  is_envtest=0
  test_files=("$dir"/*_test.go)
  if [ "${#test_files[@]}" -gt 0 ] && grep -qE 'envtest|KUBEBUILDER_ASSETS' -- "${test_files[@]}"; then
    is_envtest=1
  fi
  if [ "$mode" = "envtest" ] && [ "$is_envtest" -eq 1 ]; then
    printf '%s\n' "$import_path"
  elif [ "$mode" = "core" ] && [ "$is_envtest" -eq 0 ]; then
    printf '%s\n' "$import_path"
  fi
done < <(go list -f '{{.ImportPath}} {{.Dir}}' ./...)
