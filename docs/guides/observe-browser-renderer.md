# Paprika Observe dashboard rendering (native Go engine + optional browser worker)

The `render_dashboard` and `render_chart` MCP tools are **always available** whenever
Insights is enabled on the observability gateway. They run in a **hybrid two-tier
architecture**:

1. **Built-in native Go engine (`engine: "native"`, or automatic fallback when `engine: "auto"`):**
   Compiled directly into `observability-gateway` (`internal/insights/render`, pure Go,
   zero CGo, zero Node, zero Playwright/Chromium). Queries live signals through the
   caller's exact human RBAC (`POST /api/insights/query-dashboard`), enforces ETag revision
   consistency, and renders Gamma light/dark **1x or 2x retina PNGs** (`image/png`,
   ~100–200 ms) or standalone **vector SVGs** (`format: "svg"`, `image/svg+xml`, <5 ms).
   Native renders return the same `StructuredContent` (`dashboard`, `capture`, `widgets[]`
   bounds/states, `timings`) with `"source": "native"` and `"visualStatus": "not_run"`
   (it never pretends to run browser DOM heuristics).
2. **Optional Chromium/Playwright browser sidecar (`engine: "browser"`, or preferred under `engine: "auto"` when deployed):**
   Captures the actual Insights UI in a **loopback-only sidecar of the observability
   gateway Pod**, adding pixel-exact CSS/React fidelity, live hover/pinned tooltip
   inspection (`inspect: true` / `focus_widget`), and automated DOM visual QA (`checks` and
   `checks_only: true`). Chart installations leave the sidecar disabled by default; the
   trusted master publication and VKE deployment workflow enables the tested worker using
   the exact published image digest.

Build the opt-in image with:

```sh
docker build -f ui/Dockerfile.render-worker -t ghcr.io/paprikacd/paprika-render-worker:<revision> .
node --test ui/render-worker.test.mjs
```

Gateway config:

- `PAPRIKA_OBSERVE_RENDER_URL=http://127.0.0.1:9081/render`
- `PAPRIKA_OBSERVE_RENDER_SECRET` from a Kubernetes secret (32+ bytes)

Renderer config:

- `PAPRIKA_RENDER_SECRET`: same secret (never log or store in Git)
- `PAPRIKA_RENDER_UI_ORIGIN`: the trusted internal Paprika UI origin,
  e.g. `http://paprika-e2e-api-server:3000`

No external Service or Ingress should expose port 9081. The MCP gateway
validates the dashboard through the human-authorized Insights API first,
then mints a short-lived delegated token. The worker accepts only a fixed
dashboard ID and viewport, blocks arbitrary browser destinations, denies
mutating API requests and wipes its ephemeral browser context after capture.
All HTTP redirects are rejected before following them, including redirects
from an otherwise permitted API path. The gateway sends the authorized
dashboard ETag, and the worker checks the revision actually read by the UI
before returning the PNG. A changed or unobserved revision is rejected.
Browser screenshots are capped at 4 MiB, 20 seconds and two simultaneous jobs.
Timeouts and client disconnects release capacity, including requests with a
stalled body or browser startup. Deferred widgets must finish loading before
capture; a loading skeleton is not accepted as a completed screenshot.
Every capture also runs the visual checks: DOM heuristics for clipped text,
internal scroll, empty plots, widget errors and page overflow. A widget error or
a failed query is a finding on its own widget, and the capture still returns
with a `failed` visualStatus. A failed document or listing read, a deadline or a
revision change still fails the capture. `checks_only` returns the findings and
timings without an image.
With `focus_widget`, the worker selects a recorded observation in an interactive
chart and pins its inspector before capture. A widget without available chart
inspection returns an error instead of an ordinary unfocused screenshot.

## Clean presentation & single-chart captures

Both `render_dashboard` and `render_chart` share the same read-only loopback worker,
human RBAC authorization, exact ETag verification, and 4 MiB PNG cap:

- **Engine & format selection (`engine`, `format`):**
  - `engine: "auto"` (default) uses the browser sidecar when configured and automatically
    falls back to the built-in native Go engine when no sidecar is deployed.
  - `engine: "native"` forces the in-process pure-Go engine even when a browser sidecar is
    present (fast ~150 ms 2x PNGs or <5 ms SVGs for Slack/incident/report snapshots).
  - `engine: "browser"` requires the configured Playwright sidecar (needed for
    `checks_only: true`, `focus_widget`, and `inspect: true` DOM tooltips).
  - `format: "svg"` emits a self-contained vector SVG (`image/svg+xml` MCP embedded
    resource) via the native Go engine.
- **Clean dashboard screenshots (`render_dashboard` with `chrome: "canvas"`):**
  Strips outer console navigation, sidebar, and editor toolbar chrome on the ephemeral
  capture page and frames the dashboard header and widget canvas with balanced padding
  (`padding`, default `24` px). Combine with `scale: 2` for retina HiDPI output.
- **Single-chart screenshots (`render_chart` or `render_dashboard` with `widget_id`):**
  Renders one chart/widget in isolation (running only that widget's queries, with zero app
  chrome and clean outer `padding`, default `20` px). `render_chart` defaults to `width: 960`,
  `scale: 2` (retina), and auto-sizes `height` (`240`–`1600` px) from the widget's
  `layout.h`. With the browser sidecar, pass `inspect: true` to open an observation tooltip
  (and any embedded `tooltipView` sub-chart) before capture.
- **Structured results (`StructuredContent` + Markdown summary):**
  Every capture returns the verdict-first Markdown summary, a compact widget inventory,
  the `image/png` content (or `image/svg+xml` embedded resource for `format: "svg"`), and
  structured JSON containing `source` (`"native"` or `"browser"`), `dashboard`, `capture`
  (`engine`, `format`, `mode`, `chrome`, `scale`, `padding`, `cssWidth`, `cssHeight`,
  `pixelWidth`, `pixelHeight`, `byteLength`, `sha256`, `widgetId`, `inspected`), `widgets[]`
  (document metadata merged with sanitized rendered `bounds` and `state` plus
  `findingCount`), `visualStatus`, optional `checks` (browser engine), and `timings`.

The required browser CI job runs `ui/e2e/insights-render-worker.e2e.mjs`
against the authenticated Insights UI with deterministic telemetry. It captures
desktop (1512) and mobile (390) in both themes, a wide 2560 capture with no
findings, focused plot inspection,
redirect isolation, revision conflicts and provider denial, and verifies that
rendering leaves the saved document unchanged. PNGs and revision evidence are
uploaded under `artifacts/insights/render-worker`. Those fixtures verify the
renderer; production appearance still requires a live `render_dashboard` call.
`render_dashboard` and `render_chart` are always registered when Insights is
configured (using the native Go engine by default when no sidecar is deployed).
Use `query_dashboard` alongside the image to verify exact values, missing
telemetry and freshness separately.

## Trusted publication and VKE deployment

After the required checks pass on a trusted master push, the existing publish
job builds both the application and `ui/Dockerfile.render-worker`. It passes
each immutable GHCR digest to the VKE reusable workflow. That workflow validates
the renderer reference before privileged operations, then calls
`hack/prepare-dashboard-renderer.sh` in the verified `vke` context.

The helper creates a dedicated random shared Secret only if it is absent,
validates an existing Secret without printing its contents, and writes temporary
Helm values containing only the digest, Secret reference and internal UI origin.
The chart grants the gateway Pod egress to this release's API server on TCP 3000.
After the normal rollout checks, deployment verifies the worker's loopback
health endpoint inside the gateway Pod. Publication and health do not replace
the final authenticated screenshot check.

Manual application deployments may omit `render_worker_image_ref`; the helper
preserves an already deployed immutable worker image. If no worker is deployed,
that manual path leaves it disabled. It never substitutes an unpinned tag.

## Helm activation (after real-browser verification)

An optional chart field `observabilityGateway.renderWorker` renders the
loopback Chromium sidecar, enables the Go MCP tool and injects a pre-existing
Kubernetes Secret into both containers. It stays **disabled by default**.
Enable only with a tested, immutable GHCR image digest, a private Secret and
the internal UI origin. The gateway Pod's network policy must permit egress
to the selected Paprika API-server UI Service on TCP 3000. Run
`helm template` and inspect the Pod SecurityContext/egress rules before
deployment; never disable network policy or reuse OAuth signing secrets
as the renderer shared secret.

```yaml
observabilityGateway:
  renderWorker:
    enabled: true
    image: ghcr.io/paprikacd/paprika-render-worker@sha256:<verified-image-digest>
    uiOrigin: http://paprika-e2e-api-server:3000
    secretName: paprika-dashboard-renderer
    secretKey: secret
```

For installations outside the trusted VKE workflow, publish the worker image
and provision the dedicated Secret before enabling these values. The Helm chart
itself does not create the shared Secret. Verify the deployed digest and run an
authenticated screenshot check after rollout.
