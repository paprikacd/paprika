#!/usr/bin/env bash
# Writes a compact JSON phase/test receipt (#314 A9) recording selected,
# passed, failed, skipped, and not-run cases, plus git SHA, environment,
# cache provenance, wall duration, and optional Go coverage summary.
set -euo pipefail

PHASE=""
OUT_FILE=""
EXIT_CODE=0
DURATION_MS=0
SELECTED=""
PASSED=""
FAILED=""
SKIPPED=""
NOT_RUN=""
CACHE_STATUS="${CI_CACHE_PROVENANCE:-unknown}"
COVER_FILE=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --phase) PHASE="$2"; shift 2 ;;
    --out) OUT_FILE="$2"; shift 2 ;;
    --exit-code) EXIT_CODE="$2"; shift 2 ;;
    --duration-ms) DURATION_MS="$2"; shift 2 ;;
    --selected) SELECTED="$2"; shift 2 ;;
    --passed) PASSED="$2"; shift 2 ;;
    --failed) FAILED="$2"; shift 2 ;;
    --skipped) SKIPPED="$2"; shift 2 ;;
    --not-run) NOT_RUN="$2"; shift 2 ;;
    --cache-provenance) CACHE_STATUS="$2"; shift 2 ;;
    --cover-profile) COVER_FILE="$2"; shift 2 ;;
    *)
      printf 'unknown argument: %s\n' "$1" >&2
      exit 2
      ;;
  esac
done

if [ -z "${PHASE}" ] || [ -z "${OUT_FILE}" ]; then
  printf 'usage: %s --phase <name> --out <receipt.json> [options]\n' "$0" >&2
  exit 2
fi

mkdir -p "$(dirname "${OUT_FILE}")"
git_sha="${GITHUB_SHA:-$(git rev-parse HEAD 2>/dev/null || printf 'unknown')}"
go_ver="$(go version 2>/dev/null | awk '{print $3}' || printf 'unavailable')"
cover_total=""
if [ -n "${COVER_FILE}" ] && [ -f "${COVER_FILE}" ]; then
  cover_total="$(go tool cover -func="${COVER_FILE}" 2>/dev/null | awk '/^total:/ {print $3}' || true)"
fi

node - "${OUT_FILE}" "${PHASE}" "${EXIT_CODE}" "${DURATION_MS}" "${git_sha}" "${go_ver}" "${CACHE_STATUS}" "${cover_total}" "${SELECTED}" "${PASSED}" "${FAILED}" "${SKIPPED}" "${NOT_RUN}" <<'EOF'
const fs = require("node:fs");
const [
  outFile, phase, exitCode, durationMs, sha, goVersion, cacheProvenance, coverTotal,
  selectedCsv, passedCsv, failedCsv, skippedCsv, notRunCsv,
] = process.argv.slice(2);
const split = (s) => (s ? s.split(",").map((x) => x.trim()).filter(Boolean) : []);
const receipt = {
  schemaVersion: 1,
  phase,
  timestamp: new Date().toISOString(),
  sha,
  environment: {
    os: process.platform,
    arch: process.arch,
    goVersion,
    nodeVersion: process.version,
    runner: process.env.RUNNER_ENVIRONMENT || "local",
  },
  cacheProvenance,
  exitCode: Number(exitCode),
  durationMs: Number(durationMs),
  coverageTotal: coverTotal || null,
  counts: {
    selected: split(selectedCsv).length,
    passed: split(passedCsv).length,
    failed: split(failedCsv).length,
    skipped: split(skippedCsv).length,
    notRun: split(notRunCsv).length,
  },
  selected: split(selectedCsv),
  passed: split(passedCsv),
  failed: split(failedCsv),
  skipped: split(skippedCsv),
  notRun: split(notRunCsv),
};
fs.writeFileSync(outFile, JSON.stringify(receipt, null, 2) + "\n", "utf8");
EOF
