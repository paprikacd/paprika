#!/usr/bin/env bash
# Runs deterministic allocation regression guards and compact microbenchmarks
# across Paprika's hot paths (diff engine, CEL health evaluator, stream ingest
# & CRD cache, and native Insights PNG dashboard renderer).
#
# Usage:
#   bash hack/test-perf-regressions.sh              # alloc guards + compact benchmarks
#   bash hack/test-perf-regressions.sh --quick      # alloc guards only (< 5s)
#   bash hack/test-perf-regressions.sh --fleet-scale # also run 10k-app fleet scale gate
#
# Bash 3.2 compatible (macOS / Cuttlefish portable).
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

run_bench=1
run_fleet_scale=0
benchtime="${PAPRIKA_BENCHTIME:-150ms}"

for arg in "$@"; do
  case "$arg" in
    --quick)
      run_bench=0
      ;;
    --fleet-scale)
      run_fleet_scale=1
      ;;
    -h|--help)
      sed -n '2,12p' "$0"
      exit 0
      ;;
    *)
      printf 'unknown option: %s\n' "$arg" >&2
      exit 2
      ;;
  esac
done

echo "==> Running deterministic allocation & cache-slot regression guards"
go test -v -count=1 \
  -run 'TestDiffEngine_ZeroAllocRegression|TestCELEvaluator_FastPath_AllocRegression|TestEvalCondition_CachedCEL_AllocRegression|TestProjectAuthorizer_InformerStore_AllocRegression|TestCompileCachedActionPattern_BoundsAndZeroAllocHit|TestStreamPipeline_JSONLogIngest_AllocRegression|TestK8sStreamer_CRDCacheIdentityKeying_NoStaleSlotGrowth|TestDetector_BitmaskSkipZeroOverhead_AllocRegression|TestSchemaCatalog_CachedSnapshot_AllocRegression|TestDashboardSeriesSummary_AllocRegression|TestDecodePrometheus_AllocRegression|TestRenderDashboardPNG_AllocRegression' \
  ./internal/engine ./internal/health ./internal/analysis ./internal/api/auth ./internal/workflows ./internal/stream ./internal/insights ./internal/insights/render

if [ "$run_bench" -eq 1 ]; then
  echo ""
  echo "==> Running compact microbenchmark snapshot (-benchtime=${benchtime})"
  go test -run='^$' -bench='^Benchmark(ResourceEqual_|LiveResourceCache_CoversSelector|ShouldIgnoreLiveResource)' \
    -benchmem -benchtime="$benchtime" ./internal/engine
  go test -run='^$' -bench='^BenchmarkCELEvaluator_EvalExpression_' \
    -benchmem -benchtime="$benchtime" ./internal/health
  go test -run='^$' -bench='^BenchmarkEvalCondition_Prometheus$' \
    -benchmem -benchtime="$benchtime" ./internal/analysis
  go test -run='^$' -bench='^BenchmarkProjectAuthorizerAuthorizedProjects/informer_store$' \
    -benchmem -benchtime="$benchtime" ./internal/api/auth
  go test -run='^$' -bench='^Benchmark(ParseLogLine_|StreamPipeline_ParseAndIngestJSONLog|Horizon_Append)' \
    -benchmem -benchtime="$benchtime" ./internal/stream
  go test -run='^$' -bench='^Benchmark(DashboardSeriesSummary|DecodePrometheus_20Series_240Points)$' \
    -benchmem -benchtime="$benchtime" ./internal/insights
  go test -run='^$' -bench='^BenchmarkRenderDashboardPNG$' \
    -benchmem -benchtime="$benchtime" ./internal/insights/render
fi

if [ "$run_fleet_scale" -eq 1 ]; then
  echo ""
  echo "==> Running 10,000-application Fleet API scale gate"
  go test -v -count=1 -run '^TestFleetAPIScaleGate$' ./internal/fleet
fi

echo ""
echo "Performance regression checks passed."
