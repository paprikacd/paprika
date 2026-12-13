#!/usr/bin/env bash
# Self-test for hack/publish-helm-chart.sh (#313 A8).
# Verifies absent, identical, conflicting, concurrent-race (identical & conflicting),
# registry-failure, and immutable digest-capture paths using deterministic mock shims.
set -euo pipefail

TMP="$(mktemp -d)"
trap 'rm -rf -- "${TMP}"' EXIT

mkdir -p "${TMP}/bin" "${TMP}/chart" "${TMP}/registry"
cat > "${TMP}/chart/Chart.yaml" <<'EOF'
apiVersion: v2
name: paprika
version: 0.9.0
EOF

# Mock compare script compares file bytes directly (supports optional --oci flag).
cat > "${TMP}/compare.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [ "${1:-}" = "--oci" ]; then
  exit 0
fi
cmp -s "$1" "$2"
EOF
chmod +x "${TMP}/compare.sh"

# Mock helm binary controlled by MOCK_STATE_DIR and MOCK_SCENARIO.
cat > "${TMP}/bin/helm" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
cmd="${1:-}"
shift || true
case "${cmd}" in
  lint|template) exit 0 ;;
  package)
    dest=""
    ver=""
    shift || true
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --destination) dest="$2"; shift 2 ;;
        --version) ver="$2"; shift 2 ;;
        *) shift ;;
      esac
    done
    printf '%s' "${MOCK_LOCAL_PAYLOAD:-payload-v1}" > "${dest}/paprika-${ver}.tgz"
    ;;
  pull)
    dest=""
    ver=""
    shift || true
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --destination) dest="$2"; shift 2 ;;
        --version) ver="$2"; shift 2 ;;
        *) shift ;;
      esac
    done
    if [ "${MOCK_SCENARIO:-}" = "registry-error" ]; then
      printf 'Error: 503 service unavailable\n' >&2
      exit 1
    fi
    if [ -f "${MOCK_REG_DIR}/paprika-${ver}.tgz" ]; then
      cp "${MOCK_REG_DIR}/paprika-${ver}.tgz" "${dest}/paprika-${ver}.tgz"
      exit 0
    fi
    printf 'Error: manifest unknown\n' >&2
    exit 1
    ;;
  push)
    archive="${1:-}"
    base="$(basename "${archive}")"
    if [ "${MOCK_SCENARIO:-}" = "race-identical" ]; then
      printf '%s' "${MOCK_LOCAL_PAYLOAD:-payload-v1}" > "${MOCK_REG_DIR}/${base}"
      printf 'Error: concurrent tag conflict\n' >&2
      exit 1
    fi
    if [ "${MOCK_SCENARIO:-}" = "race-conflict" ]; then
      printf 'different-concurrent-payload' > "${MOCK_REG_DIR}/${base}"
      printf 'Error: concurrent tag conflict\n' >&2
      exit 1
    fi
    cp "${archive}" "${MOCK_REG_DIR}/${base}"
    printf 'pushed\n' >> "${MOCK_REG_DIR}/push.log"
    ;;
  *) exit 1 ;;
esac
EOF
chmod +x "${TMP}/bin/helm"

cat > "${TMP}/bin/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf 'Name:   ghcr.io/paprikacd/charts/paprika:0.9.0\n'
printf 'Digest: sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n'
EOF
chmod +x "${TMP}/bin/docker"

export HELM_BIN="${TMP}/bin/helm"
export DOCKER_BIN="${TMP}/bin/docker"
export PAPRIKA_COMPARE_HELM_SCRIPT="${TMP}/compare.sh"
export MOCK_REG_DIR="${TMP}/registry"

# 1. Absent version -> publishes and captures immutable digest.
out1="${TMP}/out1.txt"
MOCK_LOCAL_PAYLOAD="v1-bytes" bash hack/publish-helm-chart.sh \
  --chart-dir "${TMP}/chart" --version 0.9.0 --capture-digest --output-file "${out1}"
grep -q '^chart_action_taken=published$' "${out1}"
grep -q '^chart_digest_ref=ghcr.io/paprikacd/charts/paprika@sha256:0123456789abcdef' "${out1}"

# 2. Identical existing version -> reuses without pushing again.
out2="${TMP}/out2.txt"
MOCK_LOCAL_PAYLOAD="v1-bytes" bash hack/publish-helm-chart.sh \
  --chart-dir "${TMP}/chart" --version 0.9.0 --output-file "${out2}"
grep -q '^chart_action_taken=reused$' "${out2}"
test "$(wc -l < "${MOCK_REG_DIR}/push.log" | tr -d ' ')" = "1"

# 3. Conflicting existing version -> refuses overwrite with non-zero exit.
if MOCK_LOCAL_PAYLOAD="tampered-bytes" bash hack/publish-helm-chart.sh \
  --chart-dir "${TMP}/chart" --version 0.9.0 2>/dev/null; then
  echo "expected conflict failure for modified chart payload" >&2
  exit 1
fi

# 4a. Concurrent race with identical payload -> reuses cleanly.
rm -f -- "${MOCK_REG_DIR}/paprika-0.9.1.tgz"
out4a="${TMP}/out4a.txt"
MOCK_SCENARIO="race-identical" MOCK_LOCAL_PAYLOAD="race-bytes" bash hack/publish-helm-chart.sh \
  --chart-dir "${TMP}/chart" --version 0.9.1 --output-file "${out4a}"
grep -q '^chart_action_taken=reused-after-race$' "${out4a}"

# 4b. Concurrent race with conflicting payload -> fails cleanly.
rm -f -- "${MOCK_REG_DIR}/paprika-0.9.2.tgz"
if MOCK_SCENARIO="race-conflict" MOCK_LOCAL_PAYLOAD="race-bytes" bash hack/publish-helm-chart.sh \
  --chart-dir "${TMP}/chart" --version 0.9.2 2>/dev/null; then
  echo "expected concurrent race conflict failure" >&2
  exit 1
fi

# 5. Registry 503 failure -> fails cleanly without attempting blind overwrite.
if MOCK_SCENARIO="registry-error" bash hack/publish-helm-chart.sh \
  --chart-dir "${TMP}/chart" --version 0.9.3 2>/dev/null; then
  echo "expected registry failure to abort publish" >&2
  exit 1
fi

printf 'publish-helm-chart self-test passed (absent, identical, conflict, race-identical, race-conflict, registry-error)\n'
