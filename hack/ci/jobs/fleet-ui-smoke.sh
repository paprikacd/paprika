#!/usr/bin/env bash
# Local mirror of the ci.yml job "fleet-ui-smoke" (Fleet console & session browser smoke).
# Runs inside the snapshot created by hack/ci/run.sh.
set -Eeuo pipefail
# shellcheck disable=SC1091
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
ci_job_init fleet-ui-smoke
export GOTOOLCHAIN=auto # ci.yml job env

# Upload browser diagnostics (ci.yml) -> copied into artifacts/ci/<tree>/fleet-ui-smoke/ on exit.
ci_collect ui/playwright-report ui/test-results

# ci.yml: Set up Go / Set up Node.js / Cache Next.js build / Cache Playwright Chromium / Cache Go build -> tools.sh and lib.sh.

# ci.yml: Install UI dependencies
ci_npm_ci ui

# ci.yml: Build compiled UI
(cd ui && npm run build)

# ci.yml: Build real fleet fixture
go build -o bin/fleet-console-fixture ./test/fleetconsole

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

# The fixture's port. ci.yml uses the default, 3100, on a runner of its own. A developer machine may have 3100 taken,
# so the local job asks the system for a free port and gives it to playwright.config.ts and the spec.
PAPRIKA_FLEET_UI_PORT=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()')
export PAPRIKA_FLEET_UI_PORT
ci_log "fleet console fixture port: ${PAPRIKA_FLEET_UI_PORT}"

# ci.yml: Run real fleet console smoke
(cd ui && npm run test:e2e -- fleet-console.spec.ts)

# ci.yml: Run real console session browser smoke (timeout-minutes: 5)
(cd ui && export SESSION_E2E_STATIC=1 && ci_with_timeout 300 npm run test:e2e:session)
