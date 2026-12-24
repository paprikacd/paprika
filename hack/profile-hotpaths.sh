#!/usr/bin/env bash
# Captures CPU and heap allocation pprof profiles across Paprika's hot paths
# and prints top allocators and CPU consumers using `go tool pprof`.
#
# Usage:
#   bash hack/profile-hotpaths.sh              # profile all hot paths
#   bash hack/profile-hotpaths.sh fleet        # profile only one suite
#   PAPRIKA_PPROF_DIR=/tmp/out bash hack/profile-hotpaths.sh stream
#
# Suites: fleet | engine | health | analysis | stream | render | all
# Bash 3.2 compatible (macOS / Cuttlefish portable).
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

suite="${1:-all}"
out_dir="${PAPRIKA_PPROF_DIR:-/tmp/paprika-pprof}"
benchtime="${PAPRIKA_PPROF_BENCHTIME:-300ms}"
top_n="${PAPRIKA_PPROF_TOP:-12}"

mkdir -p "$out_dir"

profile_suite() {
  local name="$1"
  local pkg="$2"
  local bench_re="$3"
  local cpu_out="${out_dir}/${name}-cpu.pprof"
  local mem_out="${out_dir}/${name}-mem.pprof"

  printf '\n==> Profiling %s (%s)\n' "$name" "$pkg"
  go test -run='^$' -bench="$bench_re" -benchmem -benchtime="$benchtime" \
    -cpuprofile="$cpu_out" -memprofile="$mem_out" "$pkg"
  printf -- '--- %s top alloc_space ---\n' "$name"
  go tool pprof -top -alloc_space -nodecount="$top_n" "$mem_out"
  printf -- '--- %s top cpu ---\n' "$name"
  go tool pprof -top -nodecount="$top_n" "$cpu_out"
}

case "$suite" in
  fleet)
    profile_suite fleet ./internal/fleet '^BenchmarkMergeSatelliteSnapshots/distinct-apps/clusters=100$'
    ;;
  engine)
    profile_suite engine ./internal/engine '^BenchmarkResourceEqual_'
    ;;
  health)
    profile_suite health ./internal/health '^BenchmarkCELEvaluator_EvalExpression_'
    ;;
  analysis)
    profile_suite analysis ./internal/analysis '^BenchmarkEvalCondition_Prometheus$'
    ;;
  stream)
    profile_suite stream ./internal/stream '^BenchmarkStreamPipeline_ParseAndIngestJSONLog$'
    ;;
  render)
    profile_suite render ./internal/insights/render '^BenchmarkRenderDashboardPNG$'
    ;;
  all)
    profile_suite fleet ./internal/fleet '^BenchmarkMergeSatelliteSnapshots/distinct-apps/clusters=100$'
    profile_suite engine ./internal/engine '^BenchmarkResourceEqual_'
    profile_suite health ./internal/health '^BenchmarkCELEvaluator_EvalExpression_'
    profile_suite analysis ./internal/analysis '^BenchmarkEvalCondition_Prometheus$'
    profile_suite stream ./internal/stream '^BenchmarkStreamPipeline_ParseAndIngestJSONLog$'
    profile_suite render ./internal/insights/render '^BenchmarkRenderDashboardPNG$'
    ;;
  -h|--help)
    sed -n '2,12p' "$0"
    exit 0
    ;;
  *)
    printf 'unknown suite %q (expected: fleet|engine|health|analysis|stream|render|all)\n' "$suite" >&2
    exit 2
    ;;
esac

printf '\nProfiles saved under %s\n' "$out_dir"
