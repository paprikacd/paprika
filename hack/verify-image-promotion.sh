#!/usr/bin/env bash
# Verifies canonical master image promotion evidence (#309 A4):
# Ensures the tested digest equals the promoted digest, matches the expected
# master SHA, came from a push to refs/heads/master (not a pull_request), and
# has every required validation gate passing.
set -euo pipefail

EVIDENCE_FILE=""
EXPECTED_SHA=""
EXPECTED_DIGEST=""
REQUIRED_GATES=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --evidence) EVIDENCE_FILE="$2"; shift 2 ;;
    --expected-sha) EXPECTED_SHA="$2"; shift 2 ;;
    --expected-digest) EXPECTED_DIGEST="$2"; shift 2 ;;
    --required-gates) REQUIRED_GATES="$2"; shift 2 ;;
    *)
      printf 'unknown argument: %s\n' "$1" >&2
      exit 2
      ;;
  esac
done

if [ -z "${EVIDENCE_FILE}" ] || [ ! -f "${EVIDENCE_FILE}" ]; then
  printf 'evidence file required and must exist\n' >&2
  exit 1
fi

node - "${EVIDENCE_FILE}" "${EXPECTED_SHA}" "${EXPECTED_DIGEST}" "${REQUIRED_GATES}" <<'EOF'
const fs = require("node:fs");
const [file, expectedSha, expectedDigest, requiredCsv] = process.argv.slice(2);
const ev = JSON.parse(fs.readFileSync(file, "utf8"));
const errors = [];

if (ev.event !== "push" || ev.ref !== "refs/heads/master") {
  errors.push(`promotion requires push on refs/heads/master, got event=${ev.event} ref=${ev.ref}`);
}
if (!/^[0-9a-f]{40}$/.test(String(ev.sha || ""))) {
  errors.push(`invalid commit sha: ${ev.sha}`);
}
if (expectedSha && ev.sha !== expectedSha) {
  errors.push(`commit sha mismatch: evidence=${ev.sha} expected=${expectedSha}`);
}
const digestRe = /^sha256:[0-9a-f]{64}$/;
if (!digestRe.test(String(ev.testedDigest || "")) || !digestRe.test(String(ev.promotedDigest || ""))) {
  errors.push(`testedDigest and promotedDigest must be immutable sha256 digests`);
}
if (ev.testedDigest !== ev.promotedDigest) {
  errors.push(`digest mismatch: tested=${ev.testedDigest} promoted=${ev.promotedDigest}`);
}
if (expectedDigest && ev.promotedDigest !== expectedDigest) {
  errors.push(`promoted digest ${ev.promotedDigest} != expected ${expectedDigest}`);
}
const gates = ev.gates || {};
const required = requiredCsv ? requiredCsv.split(",").filter(Boolean) : [];
if (required.length === 0) {
  errors.push("required-gates list cannot be empty");
}
for (const gate of required) {
  if (gates[gate] !== "success") {
    errors.push(`required gate ${gate} is ${gates[gate] ?? "missing"}, want success`);
  }
}
if (errors.length > 0) {
  for (const e of errors) console.error("ERROR:", e);
  process.exit(1);
}
console.log(`Promotion evidence verified: sha=${ev.sha} digest=${ev.promotedDigest} gates=${required.length}`);
EOF
