#!/usr/bin/env bash
# Partitions non-e2e Go packages into disjoint, exhaustive test shards:
#   all      - every non-e2e, non-node_modules package
#   fast     - all non-envtest packages (core + insights)
#   envtest  - packages whose *_test.go files require KUBEBUILDER_ASSETS / envtest
#   insights - non-envtest Insights and observability-gateway packages
#   core     - all remaining non-envtest packages
# Bash 3.2 compatible (macOS / Cuttlefish portable).
set -euo pipefail

mode="${1:-}"
case "$mode" in
  all|fast|core|insights|envtest) ;;
  *)
    echo "usage: $0 <all|fast|core|insights|envtest>" >&2
    exit 2
    ;;
esac

shopt -s nullglob

while IFS='|' read -r import_path imports; do
  [ -n "$import_path" ] || continue
  case "$import_path" in
    */e2e|*/e2e/*|*/node_modules|*/node_modules/*) continue ;;
  esac
  if [ "$mode" = "all" ]; then
    printf '%s\n' "$import_path"
    continue
  fi
  is_envtest=0
  case ",$imports," in
    *,sigs.k8s.io/controller-runtime/pkg/envtest,*)
      is_envtest=1
      ;;
  esac
  if [ "$mode" = "fast" ] && [ "$is_envtest" -eq 0 ]; then
    printf '%s\n' "$import_path"
    continue
  fi
  is_insights=0
  case "$import_path" in
    */internal/insights|*/internal/insights/*|*/internal/observabilitygateway|*/internal/observabilitygateway/*|*/cmd/paprika-insights|*/cmd/paprika-insights/*|*/docs/design/insights|*/docs/design/insights/*)
      is_insights=1
      ;;
  esac
  if [ "$mode" = "envtest" ] && [ "$is_envtest" -eq 1 ]; then
    printf '%s\n' "$import_path"
  elif [ "$mode" = "insights" ] && [ "$is_envtest" -eq 0 ] && [ "$is_insights" -eq 1 ]; then
    printf '%s\n' "$import_path"
  elif [ "$mode" = "core" ] && [ "$is_envtest" -eq 0 ] && [ "$is_insights" -eq 0 ]; then
    printf '%s\n' "$import_path"
  fi
done < <(go list -f '{{.ImportPath}}|{{join .Imports ","}},{{join .TestImports ","}},{{join .XTestImports ","}}' ./...)
