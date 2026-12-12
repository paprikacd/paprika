#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$ROOT/hack/verify-postgres-integration.sh"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cat >"$work/pass.json" <<'EOF'
{"Action":"start","Package":"example/postgresql"}
{"Action":"run","Package":"example/postgresql","Test":"TestPostgreSQLIntegration"}
{"Action":"pass","Package":"example/postgresql","Test":"TestPostgreSQLIntegration"}
{"Action":"pass","Package":"example/postgresql"}
EOF
bash "$SCRIPT" --check-json "$work/pass.json" >/dev/null

cat >"$work/skip.json" <<'EOF'
{"Action":"run","Package":"example/postgresql","Test":"TestPostgreSQLIntegration"}
{"Action":"skip","Package":"example/postgresql","Test":"TestPostgreSQLIntegration"}
{"Action":"pass","Package":"example/postgresql"}
EOF
if bash "$SCRIPT" --check-json "$work/skip.json" >/dev/null 2>&1; then
  echo "expected skipped TestPostgreSQLIntegration to fail verification" >&2
  exit 1
fi

cat >"$work/empty.json" <<'EOF'
{"Action":"start","Package":"example/postgresql"}
{"Action":"output","Package":"example/postgresql","Output":"testing: warning: no tests to run\n"}
{"Action":"pass","Package":"example/postgresql"}
EOF
if bash "$SCRIPT" --check-json "$work/empty.json" >/dev/null 2>&1; then
  echo "expected empty test match to fail verification" >&2
  exit 1
fi

cat >"$work/fail.json" <<'EOF'
{"Action":"run","Package":"example/postgresql","Test":"TestPostgreSQLIntegration"}
{"Action":"fail","Package":"example/postgresql","Test":"TestPostgreSQLIntegration"}
{"Action":"fail","Package":"example/postgresql"}
EOF
if bash "$SCRIPT" --check-json "$work/fail.json" >/dev/null 2>&1; then
  echo "expected failed TestPostgreSQLIntegration to fail verification" >&2
  exit 1
fi

echo "PASS: verify-postgres-integration.sh contract tests"
