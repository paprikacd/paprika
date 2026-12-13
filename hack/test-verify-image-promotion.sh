#!/usr/bin/env bash
# Self-test for hack/verify-image-promotion.sh (#309 A4).
set -euo pipefail

TMP="$(mktemp -d)"
trap 'rm -rf -- "${TMP}"' EXIT

SHA="455f4702780d1234567890abcdef1234567890ab"
DIGEST="sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
OTHER_DIGEST="sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
GATES="go-test,go-test-insights,go-test-envtest,cluster-integration"

cat > "${TMP}/good.json" <<EOF
{
  "event": "push",
  "ref": "refs/heads/master",
  "sha": "${SHA}",
  "testedDigest": "${DIGEST}",
  "promotedDigest": "${DIGEST}",
  "gates": {
    "go-test": "success",
    "go-test-insights": "success",
    "go-test-envtest": "success",
    "cluster-integration": "success"
  }
}
EOF

bash hack/verify-image-promotion.sh \
  --evidence "${TMP}/good.json" \
  --expected-sha "${SHA}" \
  --expected-digest "${DIGEST}" \
  --required-gates "${GATES}"

# Reject PR event.
sed 's/"push"/"pull_request"/' "${TMP}/good.json" > "${TMP}/pr.json"
if bash hack/verify-image-promotion.sh --evidence "${TMP}/pr.json" --expected-sha "${SHA}" --required-gates "${GATES}" 2>/dev/null; then
  echo "expected PR event rejection" >&2
  exit 1
fi

# Reject wrong SHA.
if bash hack/verify-image-promotion.sh --evidence "${TMP}/good.json" --expected-sha "0000000000000000000000000000000000000000" --required-gates "${GATES}" 2>/dev/null; then
  echo "expected wrong SHA rejection" >&2
  exit 1
fi

# Reject mismatched tested vs promoted digest.
sed "s/\"promotedDigest\": \"${DIGEST}\"/\"promotedDigest\": \"${OTHER_DIGEST}\"/" "${TMP}/good.json" > "${TMP}/mismatch.json"
if bash hack/verify-image-promotion.sh --evidence "${TMP}/mismatch.json" --expected-sha "${SHA}" --required-gates "${GATES}" 2>/dev/null; then
  echo "expected digest mismatch rejection" >&2
  exit 1
fi

# Reject failed/missing gate.
sed 's/"cluster-integration": "success"/"cluster-integration": "failure"/' "${TMP}/good.json" > "${TMP}/failed-gate.json"
if bash hack/verify-image-promotion.sh --evidence "${TMP}/failed-gate.json" --expected-sha "${SHA}" --required-gates "${GATES}" 2>/dev/null; then
  echo "expected failed gate rejection" >&2
  exit 1
fi

printf 'verify-image-promotion self-test passed (good, pr-reject, wrong-sha, digest-mismatch, failed-gate)\n'
