#!/usr/bin/env bash
# Local mirror of the ci.yml job "insights-ui-smoke" (Insights MCP & dashboard browser smoke).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init insights-ui-smoke
export GOTOOLCHAIN=auto # ci.yml job env

# Upload Insights smoke diagnostics (ci.yml) -> copied into artifacts/ci/<tree>/insights-ui-smoke/ on exit.
ci_collect artifacts/insights/dashboard-query artifacts/insights/query-inspector \
  artifacts/insights/observe-authoring artifacts/insights/render-worker \
  artifacts/insights/variable-filter artifacts/insights/smoke-receipt.json

# ci.yml: Decide whether the Insights browser checks are affected. The rule is in ui/e2e/insights-suites.json
# (smokeSkipPaths): the checks are skipped only when every file changed since the merge base with master is in
# that list. A missing master, an unknown base, a git error or a failed check runs them: only an exact
# relevant=false skips. On master itself the merge base is HEAD, so the empty diff runs them.
insights_base=$(git -C "$CI_REPO_ROOT" merge-base HEAD master 2>/dev/null || true)
insights_verdict=relevant=true
if [ -n "$insights_base" ]; then
  insights_verdict=$(cd ui && node e2e/run-insights.mjs --relevance "$insights_base") || insights_verdict=relevant=true
fi
insights_relevant=true
if [ "$insights_verdict" = relevant=false ]; then insights_relevant=false; fi

if [ "$insights_relevant" != true ]; then
  ci_log "Insights browser smoke: skipped (see the relevance check above)"
  exit 0
fi

# ci.yml: Set up Go / Set up Node.js / Cache Next.js build / Cache Playwright Chromium / Cache Go build -> tools.sh and lib.sh.

# ci.yml: Install UI dependencies
ci_npm_ci ui

# ci.yml: Build compiled UI
(cd ui && npm run build)

# ci.yml: Install Chromium
# ci.yml runs `--with-deps` (system packages through apt) on Linux only. On macOS the browser alone is installed.
(
  cd ui
  chromium_bin="$(node -e 'process.stdout.write(require("playwright").chromium.executablePath())')"
  if [[ ! -x "$chromium_bin" ]] || (command -v ldd >/dev/null 2>&1 && ldd "$chromium_bin" 2>/dev/null | grep -q 'not found'); then
    if [ "$(uname -s)" = Linux ]; then
      npx playwright install --with-deps chromium
    else
      npx playwright install chromium
    fi
  fi
)

# ci.yml: Run Insights MCP and dashboard browser smoke (timeout-minutes: 10)
(
  cd ui
  export INSIGHTS_QUERY_INSPECTOR_OUTPUT="$CI_REPO_ROOT/artifacts/insights/query-inspector"
  export INSIGHTS_E2E_RECEIPT_PATH="$CI_REPO_ROOT/artifacts/insights/smoke-receipt.json"
  ci_with_timeout 600 node e2e/run-insights.mjs --tag smoke --retries 1 --concurrency 4
)
