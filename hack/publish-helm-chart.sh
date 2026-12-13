#!/usr/bin/env bash
# Shared immutable OCI Helm chart validation, packaging, collision-checked
# publication, and digest-capture helper (#313 A8).
#
# Usage:
#   bash hack/publish-helm-chart.sh \
#     --chart-dir charts/chart \
#     --version 0.5.1 \
#     --registry-repo oci://ghcr.io/paprikacd/charts \
#     [--chart-name paprika] \
#     [--mode publish|reuse] \
#     [--skip-validate] \
#     [--capture-digest] \
#     [--output-file "$GITHUB_OUTPUT"]
set -euo pipefail

CHART_DIR="charts/chart"
CHART_NAME="paprika"
CHART_VERSION=""
REGISTRY_REPO="oci://ghcr.io/paprikacd/charts"
MODE="publish"
SKIP_VALIDATE=0
CAPTURE_DIGEST=0
OUTPUT_FILE=""
COMPARE_SCRIPT="${PAPRIKA_COMPARE_HELM_SCRIPT:-hack/compare-helm-chart.sh}"
HELM_BIN="${HELM_BIN:-helm}"
DOCKER_BIN="${DOCKER_BIN:-docker}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --chart-dir) CHART_DIR="$2"; shift 2 ;;
    --chart-name) CHART_NAME="$2"; shift 2 ;;
    --version) CHART_VERSION="$2"; shift 2 ;;
    --registry-repo) REGISTRY_REPO="$2"; shift 2 ;;
    --mode) MODE="$2"; shift 2 ;;
    --skip-validate) SKIP_VALIDATE=1; shift ;;
    --capture-digest) CAPTURE_DIGEST=1; shift ;;
    --output-file) OUTPUT_FILE="$2"; shift 2 ;;
    *)
      printf 'unknown argument: %s\n' "$1" >&2
      exit 2
      ;;
  esac
done

version_pattern='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?(\+[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$'
if [[ ! "${CHART_VERSION}" =~ ${version_pattern} ]]; then
  printf 'invalid semantic chart version: %s\n' "${CHART_VERSION}" >&2
  exit 1
fi

if [ "${MODE}" != "publish" ] && [ "${MODE}" != "reuse" ]; then
  printf 'invalid mode %s (expected publish or reuse)\n' "${MODE}" >&2
  exit 2
fi

if [ "${SKIP_VALIDATE}" -eq 0 ]; then
  "${HELM_BIN}" lint "${CHART_DIR}"
  "${HELM_BIN}" template "${CHART_NAME}" "${CHART_DIR}" >/dev/null
fi

work_dir="$(mktemp -d)"
trap 'rm -rf -- "${work_dir}"' EXIT
mkdir -p "${work_dir}/local" "${work_dir}/remote"

"${HELM_BIN}" package "${CHART_DIR}" \
  --destination "${work_dir}/local" \
  --version "${CHART_VERSION}" \
  --app-version "${CHART_VERSION}"

local_archive="${work_dir}/local/${CHART_NAME}-${CHART_VERSION}.tgz"
remote_archive="${work_dir}/remote/${CHART_NAME}-${CHART_VERSION}.tgz"
chart_oci_ref="${REGISTRY_REPO%/}/${CHART_NAME}"
chart_host_ref="${chart_oci_ref#oci://}"

is_not_found_error() {
  grep -Eiq '(not found|manifest unknown|404)' "$1"
}

compare_remote_or_fail() {
  if bash "${COMPARE_SCRIPT}" "${local_archive}" "${remote_archive}"; then
    return 0
  fi
  printf 'Chart version %s already exists in %s with different contents; refusing to overwrite immutable version.\n' \
    "${CHART_VERSION}" "${chart_oci_ref}" >&2
  return 1
}

action_taken="reused"
if [ "${MODE}" = "reuse" ]; then
  "${HELM_BIN}" pull "${chart_oci_ref}" --version "${CHART_VERSION}" --destination "${work_dir}/remote"
  compare_remote_or_fail
else
  pull_err="${work_dir}/pull.err"
  if "${HELM_BIN}" pull "${chart_oci_ref}" --version "${CHART_VERSION}" --destination "${work_dir}/remote" 2>"${pull_err}"; then
    compare_remote_or_fail
    printf 'Chart %s is already published with identical contents; skipping push.\n' "${CHART_VERSION}"
  elif ! is_not_found_error "${pull_err}"; then
    cat "${pull_err}" >&2
    exit 1
  else
    push_err="${work_dir}/push.err"
    if "${HELM_BIN}" push "${local_archive}" "${REGISTRY_REPO%/}" 2>"${push_err}"; then
      action_taken="published"
    else
      # Late collision recheck: another concurrent workflow may have published this version.
      rm -f -- "${remote_archive}"
      recheck_err="${work_dir}/recheck.err"
      if "${HELM_BIN}" pull "${chart_oci_ref}" --version "${CHART_VERSION}" --destination "${work_dir}/remote" 2>"${recheck_err}"; then
        compare_remote_or_fail
        action_taken="reused-after-race"
        printf 'Chart %s published concurrently with identical contents; reusing.\n' "${CHART_VERSION}"
      else
        cat "${push_err}" >&2
        exit 1
      fi
    fi
  fi
fi

chart_digest_ref=""
if [ "${CAPTURE_DIGEST}" -eq 1 ]; then
  chart_tag="${chart_host_ref}:${CHART_VERSION}"
  chart_inspect="$("${DOCKER_BIN}" buildx imagetools inspect "${chart_tag}")"
  chart_digest="$(awk '$1 == "Digest:" {print $2; exit}' <<<"${chart_inspect}")"
  chart_digest_ref="${chart_host_ref}@${chart_digest}"
  if [[ ! "${chart_digest_ref}" =~ ^[^[:space:]]+@sha256:[0-9a-f]{64}$ ]]; then
    printf 'chart tag %s did not resolve to an immutable sha256 digest (got %s)\n' "${chart_tag}" "${chart_digest_ref}" >&2
    exit 1
  fi
  bash "${COMPARE_SCRIPT}" --oci "${local_archive}" "oci://${chart_digest_ref}"
fi

if [ -n "${OUTPUT_FILE}" ]; then
  printf 'chart_action_taken=%s\n' "${action_taken}" >> "${OUTPUT_FILE}"
  if [ -n "${chart_digest_ref}" ]; then
    printf 'chart_digest_ref=%s\n' "${chart_digest_ref}" >> "${OUTPUT_FILE}"
  fi
fi
