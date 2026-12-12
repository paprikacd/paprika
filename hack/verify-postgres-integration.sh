#!/usr/bin/env bash
# Run only TestPostgreSQLIntegration against PAPRIKA_POSTGRES_TEST_DSN and
# verify via `go test -json` that the integration test executed and passed
# rather than skipping or matching zero tests.
set -euo pipefail

readonly TEST_NAME="TestPostgreSQLIntegration"
readonly PKG="./internal/observabilitygateway/connector/postgresql"

check_json_events() {
  local json_file="$1"

  if ! command -v jq >/dev/null 2>&1; then
    echo "jq is required to verify go test -json output" >&2
    return 1
  fi

  local passed skipped failed
  passed="$(jq -s --arg name "$TEST_NAME" '[.[] | select(.Test == $name and .Action == "pass")] | length' "$json_file")"
  skipped="$(jq -s --arg name "$TEST_NAME" '[.[] | select(.Test == $name and .Action == "skip")] | length' "$json_file")"
  failed="$(jq -s --arg name "$TEST_NAME" '[.[] | select(.Test == $name and .Action == "fail")] | length' "$json_file")"

  if [ "$failed" -gt 0 ]; then
    echo "FAIL: $TEST_NAME failed ($failed failure event(s))" >&2
    return 1
  fi
  if [ "$skipped" -gt 0 ]; then
    echo "FAIL: $TEST_NAME skipped instead of executing against PostgreSQL" >&2
    return 1
  fi
  if [ "$passed" -lt 1 ]; then
    echo "FAIL: $TEST_NAME did not run or did not emit a pass event (empty selection)" >&2
    return 1
  fi

  echo "PASS: $TEST_NAME executed and passed against PostgreSQL"
}

if [ "${1:-}" = "--check-json" ]; then
  if [ -z "${2:-}" ] || [ ! -f "$2" ]; then
    echo "usage: $0 --check-json <events.json>" >&2
    exit 2
  fi
  check_json_events "$2"
  exit $?
fi

if [ -z "${PAPRIKA_POSTGRES_TEST_DSN:-}" ]; then
  echo "FAIL: PAPRIKA_POSTGRES_TEST_DSN must be set" >&2
  exit 1
fi

events_file="$(mktemp)"
trap 'rm -f "$events_file"' EXIT

set +e
go test -race "$PKG" -run "^${TEST_NAME}$" -count=1 -timeout=90s -json >"$events_file"
go_status=$?
set -e

jq -r 'select(.Output != null) | .Output' "$events_file" 2>/dev/null || cat "$events_file"

if [ "$go_status" -ne 0 ]; then
  exit "$go_status"
fi

check_json_events "$events_file"
