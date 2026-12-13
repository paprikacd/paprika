#!/usr/bin/env bash
# Self-test for hack/ci-phase-receipt.sh (#314 A9).
set -euo pipefail

TMP="$(mktemp -d)"
trap 'rm -rf -- "${TMP}"' EXIT

receipt="${TMP}/phase-receipt.json"
bash hack/ci-phase-receipt.sh \
  --phase "go-race-core" \
  --out "${receipt}" \
  --exit-code 1 \
  --duration-ms 4210 \
  --cache-provenance "gha-restore-hit" \
  --selected "pkg/a,pkg/b,pkg/c,pkg/d" \
  --passed "pkg/a" \
  --failed "pkg/b" \
  --skipped "pkg/c" \
  --not-run "pkg/d"

node - "${receipt}" <<'EOF'
const assert = require("node:assert/strict");
const fs = require("node:fs");
const r = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
assert.equal(r.phase, "go-race-core");
assert.equal(r.exitCode, 1);
assert.equal(r.cacheProvenance, "gha-restore-hit");
assert.deepEqual(r.counts, { selected: 4, passed: 1, failed: 1, skipped: 1, notRun: 1 });
assert.deepEqual(r.notRun, ["pkg/d"]);
assert.ok(r.sha && r.sha.length > 0);
EOF

printf 'ci-phase-receipt self-test passed\n'
