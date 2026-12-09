# Insights as a package: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move Insights into `ui/packages/insights` (`@paprika/insights-ui`), port the paprika-charts work into it, and
add a mock-data dev host and a shadow-DOM dashboard-viewer embed bundle. The package must run, test and document
itself in isolation and be easy to take out of the repo later.

**Architecture:** An npm workspace rooted at `ui/`. The console imports the package's source at build time
(`transpilePackages`), so there is still one deploy. Inside the package, a host bridge replaces every Next/console
assumption. A Vite build produces the embed bundle, and Vite also serves the dev host. A boundary script keeps imports
from crossing the package edge in either direction.

**Tech Stack:** Next.js 16 (static export), React 19.2, TypeScript 5, Vitest 4 + happy-dom, Vite, Tailwind 4,
CSS modules, ESLint flat config, Task, buf/protoc-gen-es, Playwright (node scripts), Go tests.

**Spec:** `docs/superpowers/specs/2026-12-04-insights-package-design.md` (approved 2026-12-04). Read it first.

**Incoming source:** `castlemilk/paprika-charts` at `e9f881a`, a copy of master `53ade943`'s
`ui/src/features/insights` with changes. A local clone is at
`/private/tmp/claude-501/s/914061901308/scratchpad/src/paprika-charts`. If that scratch path is gone, re-clone with
`gh repo clone castlemilk/paprika-charts <dir>`. Its engine lives under `src/mfe/insights/engine/`, its platform files
under `src/mfe/insights/platform/`, and its shell under `src/mfe/insights/{mount,manifest,index}.ts*`, `mock/` and
`src/host/`. Do not install or run anything inside that clone.

**Worktree:** `/Users/benebsworth/projects/paprika/.worktrees/insights-package`, branch `feat/insights-package`. Commits
run the main checkout's stale `.githooks`. Run lint and tests by hand, then commit with `--no-verify`. Containers run on
micropod only. Never start Docker Desktop or switch the Docker context.

## Global Constraints

- Package path `ui/packages/insights`, package name `@paprika/insights-ui`. `@paprika/insights` is the SDK in
  `sdk/typescript`, so do not rename or shadow it.
- Public entry points, and the only ones: `.` → `src/index.ts`, `./mock` → `src/mock/index.ts`,
  `./embed` → `src/embed/index.ts`, `./testing` → `src/testing.ts`.
- `react` and `react-dom` are peer dependencies of the package (19.2.4, as in `ui`). The embed bundle includes them.
- `react-grid-layout` stays pinned at `2.3.0` with `react-grid-layout+2.3.0.patch` applied. Installation fails if it
  does not apply.
- Nothing in the package imports from outside `ui/packages/insights`, except `*.contract.test.ts(x)` files, which may
  reach the repo only through `src/contract-paths.ts`.
- Nothing outside the package imports a path inside it. Everything goes through `@paprika/insights-ui[/mock|/embed|/testing]`.
  Inside the package, `lab/` may import `src/` internals.
- No `next/*` import and no `process.env` in package source, apart from `vite.config.ts` and scripts.
- The first-view budget in `ui/scripts/check-insights-budget.mjs` is not raised.
- No test is deleted to get green. A test changed in Part 2 must trace to a paprika-charts change and be listed in the
  PR body.
- No Gemini or AI Studio code or dependencies (`@google/genai`, `express`, `dotenv`, `DISABLE_HMR`, `metadata.json`).
- Do not hand-edit generated files: the protos, the example `catalog.json`, `fixtures.json` and `catalog-meta.json`,
  `time-zones.generated.ts`, `chart-sources.generated.json`, and the `docs/design/insights/*.schema.json` artifacts.
  Regenerate them instead.
- Visual checks use 1512, 1024, 768 and 390 px, in light and dark.
- Before trusting a running server, confirm its LISTEN pid with `lsof -nP -iTCP:<port> -sTCP:LISTEN`.
- One PR for all 14 tasks (owner's call, 2026-12-04). The three parts below are milestones inside it, and each ends green.

## Review Focus

1. **Two embeds on one page.** paprika-charts' `host-bridge.tsx` keeps the bridge in a module-level variable
   (`setActiveHostBridge`), so a second `<paprika-insights>` overwrites the first one's `basePath` and `onNavigate`.
   Each instance must keep its own bridge. The test is in Task 11.
2. **The console under a base path.** With `PAPRIKA_BASE_PATH=/paprika` (`build:gh-pages`), dashboard links, Back and
   Forward, and `HostLink` targets must carry `/paprika`, as they do on master today. The test is in Task 3.
3. **Node scripts importing the package's TypeScript.** `hack/insights-patch`, `hack/dashboard-presentation`,
   `hack/shorted-queries`, `demo/insights-gallery` and `ui/e2e` load `.ts` through Node type stripping. Node refuses to
   strip types inside `node_modules`, and the workspace symlink must resolve to the real path. Their `node --test`
   suites must pass unchanged. That check is in Task 4.
4. **Host page theme versus embed theme.** A host whose `<html class="dark">` or `prefers-color-scheme` differs from the
   embed's `theme` must not flip the embed. The embed follows its own `theme` prop. The test is in Task 13.
5. **Mount, unmount and remount the web component.** SPA hosts detach and reattach elements, and they may set `props`
   before the element connects. That must produce exactly one React root, no leaked document listeners, and no error.
   The test is in Task 12.

---

## Part 1: package, pure move, boundary, isolation (Tasks 1–6)

Part 1 makes no visible change: the console renders exactly as on master. Every gate that passes on master passes here.

### Task 1: Workspace and package skeleton

**Files:**
- Create: `ui/packages/insights/package.json`, `tsconfig.json`, `vitest.config.mts`, `eslint.config.mjs`,
  `src/index.ts` (temporary, exports `INSIGHTS_UI_PACKAGE = "@paprika/insights-ui"`), `src/contract-paths.ts`,
  `src/contract-paths.contract.test.ts`
- Modify: `ui/package.json` (add `"workspaces": ["packages/*"]` and the dependency `"@paprika/insights-ui": "*"`),
  `ui/package-lock.json` (via `npm install`), `ui/tsconfig.json` (add `"packages"` to `exclude`),
  `ui/next.config.ts` (`transpilePackages: ["@paprika/insights-ui"]`), `ui/Dockerfile` (copy
  `packages/insights/package.json` and `packages/insights/patches/` before `npm ci`)

**Interfaces:**
- Produces: `repoRoot: string`, and `repoPath(...segments: string[]): string` in `src/contract-paths.ts`. Both resolve
  from `import.meta.url` four levels up (`src → insights → packages → ui → repo`), and `PAPRIKA_REPO_ROOT` overrides them.
- Produces package scripts: `test` (both projects), `test:unit` (`vitest run --project unit`), `test:contract`
  (`vitest run --project contract`), `typecheck` (`tsc --noEmit`), `lint` (`eslint .`). Later tasks add the others.
- Vitest projects: `unit` includes `src/**/*.test.{ts,tsx}` and excludes `**/*.contract.test.*`. `contract` includes
  only `src/**/*.contract.test.{ts,tsx}`. Both use `happy-dom`, `globals: true`, `css: false`, and a package-local
  `src/test-setup.ts` that starts as a copy of `ui/src/test-setup.ts`. Keep the `--no-experimental-webstorage` execArgv logic.
- The ESLint config is typescript-eslint plus `eslint-plugin-react-hooks` (recommended). It does not use
  `eslint-config-next`. Task 2 moves the Insights rules from `ui/eslint.config.mjs` into it.

- [ ] **Step 1: Write `contract-paths.contract.test.ts`.** `repoPath("go.mod")` exists. `repoPath("ui", "package.json")`
  exists. With `PAPRIKA_REPO_ROOT=/x`, `repoPath("a")` is `/x/a`.
- [ ] **Step 2: Run `npx vitest run --project contract`** from `ui/packages/insights`. Expected: FAIL, the module is
  missing.
- [ ] **Step 3: Create the skeleton files above.** Get the package's dependencies from the bare imports in
  `ui/src/features/insights`: `@bufbuild/protobuf`, the `@codemirror/*` set, `@grafana/lezer-traceql`,
  `@lezer/highlight`, `@openuidev/lang-core`, `@prometheus-io/codemirror-promql`, `@tanstack/charts`, `d3-hierarchy`,
  `d3-shape`, `lucide-react`, `react-grid-layout`, `react-resizable`, `yaml` and `zod`. Use the versions in
  `ui/package.json`. devDeps: vitest, happy-dom, `@testing-library/*`, typescript, eslint and its plugins.
- [ ] **Step 4: Run `npm install` in `ui`,** then `npx vitest run --project contract` in the package. Expected: PASS.
  Then `cd ui && npm run build`. Expected: the build is green and unchanged.
- [ ] **Step 5: Commit:** `build(ui): add the @paprika/insights-ui workspace package`.

### Task 2: Move the source and rewrite every path

**Files:**
- Move: `git mv ui/src/features/insights ui/packages/insights/src`. Merge the Task 1 `src/` files into it, so that
  `src/index.ts` and `src/contract-paths*.ts` survive.
- Move: `ui/e2e/fixtures/rich-chart-data.ts` and `ui/e2e/fixtures/reference-dashboard-data.ts` →
  `ui/packages/insights/src/testing/fixtures/` (package tests use them, so they belong to the package).
- Rename: every package test that reads or imports repo files becomes `*.contract.test.ts(x)` (about 79 files). To find
  them, run `git grep -lE "process\.cwd|\.\./\.\./\.\./|docs/design|internal/insights|e2e/fixtures|demo/insights" -- ui/packages/insights/src`
  and filter to test files. Their repo file reads and imports go through `repoPath(...)`. An import from outside the
  package becomes `await import(repoPath(...))`.
- Modify: `ui/eslint.config.mjs` (remove the Insights blocks) and `ui/packages/insights/eslint.config.mjs` (add them, with
  `src/` globs). `ui/vitest.config.mts` stays the same. `ui/package.json`: `schema:generate` becomes
  `npm run schema:generate -w @paprika/insights-ui`, and the package gets `schema:generate` (the same three tests,
  now contract tests, under `UPDATE_INSIGHTS_CONTRACT=1`).
- Path rewrite outside the package. Exclude `docs/superpowers/**`, `docs/design/insights/receipts/**` and
  `labs/widget-lab/docs/premium-audit*.json`, which are dated records. Replace `ui/src/features/insights/` with
  `ui/packages/insights/src/` everywhere: Go tests and comments, `hack/`, `demo/`, `docs/`, `.agents/`, `AGENTS.md`
  and `ui/scripts`. Within `ui/` files only, replace `src/features/insights/` with `packages/insights/src/`. The
  `@/features/insights/*` imports in `ui/src` are handled by Task 3.

**Interfaces:**
- Consumes: Task 1's `repoPath`.
- Produces: package `src/` as the only home of Insights code. The `.contract.test` naming is the marker that the
  Task 4 boundary script relies on.

- [ ] **Step 1: Do the move, the renames and the rewrites.**
- [ ] **Step 2: Check what still mentions the old path:** `git grep -n "features/insights" -- . ':!docs/superpowers' ':!docs/design/insights/receipts' ':!labs/widget-lab/docs'`.
  Expected: only the three `ui/src` files Task 3 rewires (`app/dashboard/insights/page.tsx`,
  `lib/insights-console-client.ts`, `lib/insights-link.ts`), and `labs/widget-lab`, which Task 4 handles.
- [ ] **Step 3: Run the package suites** from `ui/packages/insights`: `npm run test:unit` and `npm run test:contract`.
  Expected: the same test count as master's `cd ui && npx vitest run src/features/insights`. Record both numbers in the
  commit body. The known happy-dom MutationObserver flake was fixed by #399, so any failure is real.
- [ ] **Step 4: Run Go:** `go test ./internal/insights/... ./cmd/paprika-insights/... ./internal/observabilitygateway/...`.
  Expected: PASS.
- [ ] **Step 5: Run `npm run typecheck && npm run lint`** in the package. Expected: PASS. A react-hooks lint error that
  `eslint-config-next` also reported on master is a real error. Fix it rather than disabling the rule.
- [ ] **Step 6: Commit:** `refactor(insights): move Insights into ui/packages/insights`.

### Task 3: Host seams and the console's front door

The package stops depending on Next and on the console. The console imports Insights only through `@paprika/insights-ui`.

**Files:**
- Create: `src/platform/host-bridge.tsx`, `src/platform/clipboard.ts`, `src/platform/insights-storage.ts`, each from
  paprika-charts' `src/mfe/insights/platform/`. `src/platform/host-bridge.test.tsx` comes from paprika-charts'
  `host-bridge.test.ts`, extended.
- Modify: `observe-connection.tsx` and `provider-manager.tsx` (`next/link` → `HostLink`), `insights-theme.tsx`
  (`process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME` → bridge `demoHome`), `dashboard-view.ts` (hard-coded
  `/dashboard/insights/` → bridge `basePath`), and the two `@/lib/{clipboard,insights-storage}` importers →
  `./platform/*`. For each of these files, copy paprika-charts' engine version. The only edits allowed are import paths
  (`../platform/` → `./platform/` at the top level), so that Part 2's patch applies cleanly.
- Modify `src/index.ts` to export the public API: the default `InsightsApp` and `InsightsAppProps`,
  `readEmbedRequest` and `EmbedRequest`, `HostBridgeProvider`, `InsightsHostBridge`, `HostLink`, `deleteInsightsSnapshots`,
  `snapshotRevocation`, and the client types and errors `paprika-charts/src/mfe/insights/index.ts` lists from
  `engine/client`. Also export the schema types the console uses. Nothing else.
- Modify: `ui/src/app/dashboard/insights/page.tsx`, `ui/src/lib/insights-console-client.ts` and `ui/src/lib/insights-link.ts`
  to import from `@paprika/insights-ui`. The page wraps `InsightsApp` in `HostBridgeProvider` with:
  - `basePath`: `${process.env.NEXT_PUBLIC_BASE_PATH ?? ""}/dashboard/insights/`
  - `observabilityPath`: `${base}/dashboard/observability/`
  - `demoHome`: `NEXT_PUBLIC_PAPRIKA_DEMO_HOME`
  - `LinkComponent`: `next/link`
  - `onNavigate`: `router.push`

  `@/lib/clipboard` and `@/lib/insights-storage` stay only if a non-Insights console file imports them. Otherwise delete
  them, and point sign-out at the package's `deleteInsightsSnapshots`.
- Modify `ui/src/app/globals.css`: add `@source "../../packages/insights/src";` so Tailwind keeps the classes Insights uses.

**Interfaces:**
- Produces `InsightsHostBridge`, exactly as in paprika-charts: `basePath?`, `observabilityPath?`, `demoHome?`,
  `LinkComponent?`, `onNavigate?(href)` and `onEvent?(event)`. Task 11 adds `routing?` and `initialView?`.
- Produces `HostLink(props: HostLinkProps)` and `useHostBridge(): InsightsHostBridge`.

- [ ] **Step 1: Write `host-bridge.test.tsx` cases.** (a) `HostLink` with `LinkComponent` renders that component with the
  resolved href. (b) Without `LinkComponent` and with `onNavigate`, a click prevents default and calls `onNavigate(href)`.
  (c) `/dashboard/observability/` resolves to the bridge's `observabilityPath`. (d) Under a bridge with
  `basePath: "/paprika/dashboard/insights/"`, `serialiseDashboardView({dashboardId:"a"})` starts with
  `/paprika/dashboard/insights/?dashboard=a`. This is Review Focus 2.
- [ ] **Step 2: Run** `npx vitest run src/platform`. Expected: FAIL.
- [ ] **Step 3: Implement the seams and rewire the console** as described above.
- [ ] **Step 4: Run the package `test`, `typecheck` and `lint`,** then `cd ui && npm run lint && npm run build && node scripts/check-insights-budget.mjs`.
  Expected: all PASS, and the budget numbers are within ±1% of master's. Put both in the commit body.
- [ ] **Step 5: Demo build check.** Run `cd ui && NEXT_PUBLIC_PAPRIKA_DEMO_HOME=https://example.test PAPRIKA_BASE_PATH=/paprika npm run build`,
  serve `out/` on a free port, and load `/paprika/dashboard/insights/` with Playwright. Expected: it opens dark in example
  mode, the home link points at `https://example.test`, and a dashboard switch writes a `/paprika/dashboard/insights/?dashboard=`
  URL. Stop the server.
- [ ] **Step 6: Commit:** `refactor(insights): host bridge replaces Next and console coupling`.

### Task 4: Protos, patch, widget lab, outside importers and the boundary check

**Files:**
- Create `buf.gen.insights-ui.yaml` (the same `protoc-gen-es` plugin, `out: ui/packages/insights/src/gen`,
  `target=js+dts`), with its inputs limited to `proto/paprika/insights/v1`. Modify `Makefile` `generate` to also run
  `buf generate --template buf.gen.insights-ui.yaml`. Commit the generated files. Package imports of
  `@/gen/paprika/insights/v1/*` become `./gen/paprika/insights/v1/*` (relative depth as needed).
- Move: `ui/patches/react-grid-layout+2.3.0.patch` and `ui/patches/README.md` → `ui/packages/insights/patches/`.
  Change `ui/package.json` `postinstall` to `patch-package --patch-dir packages/insights/patches --error-on-fail`.
  If `ui/patches` ends up empty, delete it.
- Move: `git mv labs/widget-lab ui/packages/insights/lab`. Update `lab/tsconfig.json` and `lab/vite.config.ts` so
  `@insights/*` → `../src/*`, and the lab's `postinstall` uses `--patch-dir ../patches`. In
  `hack/ci/jobs/ui.sh`, `hack/verify-landing-charts.mjs`, `hack/build-landing-demo.mjs`, `hack/verify-landing-demo.mjs`
  and docs, replace `labs/widget-lab` with `ui/packages/insights/lab` (same exclusions as Task 2). The lab stays its own
  npm project with its own lockfile. It is not a workspace member, and the package's tsconfig, vitest and eslint ignore `lab/`.
- Create `src/testing.ts`, exporting what the outside tooling uses today: schema parsing and types,
  `workspace-transfer`, `example-catalog-query`, `repository-examples`, `query-step`, `slo`, `dashboard-patch`, and
  the two fixtures from Task 2. Use explicit `.ts` extensions so Node type stripping resolves them. Rewire
  `ui/e2e/*.mjs`, `ui/e2e/fixtures/*`, `demo/insights-gallery/dashboards.mjs`, `hack/insights-patch/apply.mjs` and
  `hack/*/*.test.mjs` to `@paprika/insights-ui/testing`.
- Create `ui/packages/insights/scripts/check-boundary.mjs` and `scripts/check-boundary.test.mjs`. Add the package
  script `boundary`.

**Interfaces:**
- Produces `checkBoundary({ repoRoot, packageDir }): { violations: Array<{ file: string; specifier: string; rule: "out" | "in" | "next" | "env" }> }`.
  The CLI exits 1 when there are violations and prints `file: specifier (rule)` lines.
  - Rule `out`: an import or require in `packageDir/{src,dev,scripts}` that resolves outside `packageDir`. Files
    matching `*.contract.test.*` are exempt.
  - Rule `in`: a file in the repo outside `packageDir` (`ui/src`, `ui/e2e`, `ui/scripts`, `hack`, `demo`, `landing`,
    `sdk`, `internal/api/mcp/ui/src`) whose import resolves into `packageDir`, other than through
    `@paprika/insights-ui`, `/mock`, `/embed` or `/testing`.
  - Rule `next`: a `next` or `next/*` import in `packageDir/src`.
  - Rule `env`: `process.env` in `packageDir/src` outside tests.
  - `node_modules` and `lab/` are skipped. `lab/` is the in-package exemption.

- [ ] **Step 1: Write `check-boundary.test.mjs`** against a temp-dir fixture repo, with one case per rule (a violation
  is reported) and one per exemption (a contract test importing out is fine, `lab/` importing `src/` is fine, and the
  console importing `@paprika/insights-ui/testing` is fine).
- [ ] **Step 2: Run** `node --test scripts/check-boundary.test.mjs`. Expected: FAIL.
- [ ] **Step 3: Implement `check-boundary.mjs`.** Use a regex import scan (`import … from`, `import(…)`, `export … from`,
  `require(…)`) and resolve relative specifiers with `path.resolve`. No new dependency.
- [ ] **Step 4: Do the proto, patch, lab and `testing.ts` moves.**
- [ ] **Step 5: Verify.**
  - `npm run boundary` → `0 violations`.
  - `make generate && git diff --exit-code ui/packages/insights/src/gen` → clean.
  - `rm -rf ui/node_modules && cd ui && npm ci` → the patch applies.
  - `cd ui/packages/insights/lab && npm ci && npm test -- --maxWorkers=2 && npm run build && node ../../../../hack/verify-landing-charts.mjs --gallery dist` → PASS.
  - `node --test hack/service-overview/*.test.mjs hack/shorted-queries/*.test.mjs ui/e2e/service-overview-coverage.test.mjs hack/insights-patch/*.test.mjs hack/dashboard-presentation/*.test.mjs ui/e2e/insights-suites.test.mjs`
    → PASS. This is Review Focus 3. If Node refuses type stripping, the cause is a non-realpath resolution, so fix the
    resolution. Do not move the files.
- [ ] **Step 6: Commit:** `refactor(insights): own its protos, patch and lab; tooling imports through ./testing; boundary check`.

### Task 5: Taskfile, CI wiring and Docker

**Files:**
- Create `ui/packages/insights/Taskfile.yml`. Modify the root `Taskfile.yml`:
  `includes: { insights: { taskfile: ./ui/packages/insights/Taskfile.yml, dir: ./ui/packages/insights } }`.
- Modify `hack/ci/jobs/ui.sh`: after `ci_npm_ci ui`, add `(cd ui/packages/insights && npm run test && npm run typecheck && npm run lint && npm run boundary)`.
  Replace the widget-lab lines with the moved paths from Task 4.
- Modify the root Taskfile's `ui:test` and `ui:lint` (and `check`/`ci`, whichever calls `ui:lint`) to also call `insights:check`.

**Interfaces — package tasks**, each a thin wrapper around a package npm script. Task 10 and Task 13 add `dev`,
`build`, `pack` and the embed scripts. Until then, those tasks print `not yet available` and exit 1.

| Task | Runs |
|---|---|
| `setup` | `npm ci` in `../..` (the workspace root), then `npm ci` in `lab/` |
| `dev` | `npm run dev` (Task 10) |
| `test`, `test:unit`, `test:contract`, `typecheck`, `lint`, `boundary` | the matching npm script |
| `build`, `pack` | Task 13 |
| `embed:sandbox`, `embed:check` | Task 13 |
| `lab:dev`, `lab:build`, `lab:test` | `npm run dev`, `npm run build`, `npm test -- --maxWorkers=2` in `lab/` |
| `check` | `typecheck`, `lint`, `boundary`, `test` (no browser, no server) |

Server tasks (`dev`, `embed:sandbox`, `lab:dev`) use fixed ports with `strictPort`, so an occupied port fails instead
of moving. Once listening, they print the URL and the `lsof -nP -iTCP:<port> -sTCP:LISTEN` line.
| `verify` | `check`, then `lab:test`, `lab:build`, `build` and `embed:check` |

- [ ] **Step 1: Run `task --list`** at the root. Expected: the `insights:*` tasks are listed next to the existing root
  `insights:lab`. If Task rejects the namespace clash, rename the root task to `insights:console-lab` and update its
  mentions in `AGENTS.md` and `docs/guides/insights-dev-loop.md`.
- [ ] **Step 2: Run `task insights:check`** from the root, and `task check` from `ui/packages/insights`. Expected: both PASS.
- [ ] **Step 3: Run the full local CI** (`task ci`, the stamp gate). Expected: PASS. Include
  `cd ui && docker build -f Dockerfile .` through micropod (`BUILDX_BUILDER=micropod-buildkit`) to prove the workspace
  installs in the image.
- [ ] **Step 4: Commit:** `build(insights): package Taskfile, CI and image wiring`.

### Task 6: README and agent instructions (Part 1 edition)

**Files:**
- Create `ui/packages/insights/README.md`, `ui/packages/insights/AGENTS.md`, and `ui/packages/insights/CLAUDE.md`
  (containing `@AGENTS.md`).
- Modify the root `AGENTS.md` (the Insights section) and `ui/AGENTS.md`: one line each pointing to the package's
  `AGENTS.md`. Move the root Insights lines about unit tests and lint there if they are package-only.

Content is in the spec's "Running it in isolation" section. Sections the Part 1 code does not yet back (the mock engine,
embedding) are written in Tasks 10 and 13, not here. Do not document tasks that do not exist yet.

- [ ] **Step 1: Write the three files.**
- [ ] **Step 2: Follow the README literally** in a fresh clone of the branch (`git clone --branch feat/insights-package`
  into the scratchpad): `task insights:setup && task insights:check`. Expected: PASS with no other steps. Note anything
  missing and fix the README.
- [ ] **Step 3: Extraction rehearsal.** Copy `ui/packages/insights` alone into a scratch directory, `npm install`
  (without workspaces), then `npm run test:unit && npm run typecheck && npm run lint`. Expected: PASS. If it fails, the
  cause is a dependency the package relies on through hoisting, so add it to the package's `package.json`.
- [ ] **Step 4: Commit:** `docs(insights): package README and agent instructions`.
- [ ] **Step 5: Push the branch** (no PR yet). Part 1 is a checkpoint, and every gate must be green before Part 2.

---

## Part 2: port paprika-charts (Tasks 7–9)

### Task 7: Apply the chart and shell changes

**Files:** every file paprika-charts added or modified under `src/mfe/insights/engine/`, relative to master `53ade943`,
excluding the generated example JSON (Task 8). Expect about 70 modified and 11 added, including the tests listed in
the spec.

- [ ] **Step 1: Build the patch.** Do this outside the repo, in the scratchpad.
  1. `git -C <paprika> archive 53ade943 ui/src/features/insights | tar -x -C <scratch>/base`
  2. `git diff --no-index --diff-filter=AM --src-prefix=a/ --dst-prefix=b/ <scratch>/base/ui/src/features/insights <clone>/src/mfe/insights/engine > charts.patch`
  3. Rewrite the patch headers to `ui/packages/insights/src/`.
  4. Drop the hunks for `repository-examples/{catalog,fixtures,catalog-meta}.json`.

  `--diff-filter=AM` leaves out the ~350 test deletions on purpose.
- [ ] **Step 2: Apply** with `git apply --3way charts.patch` in the worktree. Resolve conflicts in the Task 3 seam files
  by taking paprika-charts' side. Rewrite imports of `../platform/` to `./platform/` at the right depth, and imports
  of `@/gen/…` to `./gen/…`.
- [ ] **Step 3: Run the package `typecheck`, `lint` and `boundary`.** Expected: PASS. Common causes of failure: the
  incoming code uses TS 7-only syntax (paprika-charts was on TS 7), or a lint rule paprika-charts never ran. Fix the
  code. Do not loosen the config.
- [ ] **Step 4: Run `npm run test`.** For each failing test, decide whether a paprika-charts change explains the new
  behaviour. For example, the header now has a settings (cog) menu with History, Manage and Build with AI, "Save
  dashboard" became "Save", "Edit dashboard" became "Edit", and there are copy-link, theme and density toggles.
  - Explained: update the test to the new behaviour, and list it under a `Changed tests` heading in the PR body as
    `test name: the change that explains it`.
  - Not explained: it is a bug in the port. Fix the code.

  Expected: all PASS, with the count equal to master's count plus the added tests.
- [ ] **Step 5: Update the console e2e suites the same way.** Run `cd ui && npm run test:e2e:insights` against a fresh
  `next dev`, after confirming its LISTEN pid. Update selectors that depend on the redesigned labels. Compare against
  master's known baseline failures (explorer and live-editing suites), which must stay the only failures. Also run
  `node e2e/insights-chart-browser.e2e.mjs`.
- [ ] **Step 6: Commit:** `feat(insights): port the paprika-charts chart and shell work`. Body: the source commit
  `castlemilk/paprika-charts@e9f881a`, the changed-tests list, and the new files.

### Task 8: `paprika-showcase` comes from the generator

**Files:** `ui/packages/insights/src/repository-examples/generate.py`, plus a new module if it is large (follow
`storefront.py` and `studies.py`). Regenerate `catalog.json`, `fixtures.json` and `catalog-meta.json`. Also regenerate
`docs/design/insights/repository-examples/` if `generate.py` writes it.

- [ ] **Step 1: Target.** paprika-charts' `catalog.json` and `fixtures.json` hold the `paprika-showcase` entry: a
  catalog of 20 and fixtures of 251. Extract that dashboard and its fixtures into a scratch JSON file as the expected output.
- [ ] **Step 2: Implement the showcase** in the generator. Run it, then diff the generated `paprika-showcase` dashboard
  and fixtures against the scratch target with `python3 -I`, using a JSON-normalised compare. Expected: identical. Any
  remaining difference must be generator randomness that the existing seed rules produce, explained in the commit body.
- [ ] **Step 3: Example-library checklist.** Run `npm run schema:generate`, update the count pins, merge the visual-matrix
  baseline (never `--update` on macOS, use `ui/e2e/insights-visual-matrix-linux.sh` on micropod), update the landing
  list and the chart browser notes, and run `go run ./cmd/paprika-insights lint --served-schema-examples ui/packages/insights/src/repository-examples/catalog.json internal/insights/starters`.
  Expected: all PASS.
- [ ] **Step 4: Commit:** `feat(insights): generate the paprika-showcase example`.

### Task 9: Visual review evidence

- [ ] **Step 1: Screenshot master and the branch.** Use Playwright from a fresh browser context. Capture the chart
  browser (`?view=charts`), every repository example dashboard, and the showcase, at 1512, 1024, 768 and 390 px, light
  and dark, on master (`.worktrees/deploy-master` or a detached worktree at `origin/master`) and on the branch. Save them
  under `artifacts/insights-package/{before,after}/`, which is gitignored.
- [ ] **Step 2: Review in pairs.** Every difference must trace to a paprika-charts change. Fix anything that doesn't,
  and check the 390 px widths and narrow tiles for clipping or overflow.
- [ ] **Step 3: Publish a private before/after artifact page** for the owner and link it in the PR body. Push the branch.

---

## Part 3: mock dev host and embeddable viewer (Tasks 10–14)

### Task 10: Mock engine and dev host

**Files:**
- Create `src/mock/{mock-engine.ts,prng.ts,types.ts,mock-engine.test.ts,index.ts}` from paprika-charts' `mock/`.
  `index.ts` re-exports what paprika-charts' `index.ts` exports from `mock/*`.
- Create `dev/` from paprika-charts' `src/App.tsx`, `src/main.tsx`, `src/index.css` and `src/host/*`, plus
  `dev/index.html`. Leave out anything that names Gemini or AI Studio.
- Create `ui/packages/insights/vite.config.ts` with the dev server root `dev/`, port `4317` and `strictPort: true`,
  plus `@vitejs/plugin-react` and `@tailwindcss/vite`.
- Add the package script `dev`, and wire the Taskfile `dev` task.

**Interfaces:**
- Produces `createMockInsightsEngine(options?: MockInsightsEngineOptions): MockInsightsEngine`. A `MockInsightsEngine` is an
  `InsightsClient` plus `getConfig()`, `updateConfig(patch)`, `subscribe(listener)`, `getTraceLog()` and
  `resetWorkspace()`. Its config fields are the `MockEngineConfig` fields in paprika-charts `mock/types.ts`, verbatim.

- [ ] **Step 1: Copy `mock-engine.test.ts`** and add one case: the same seed and scenario give identical `query()`
  results on two engines.
- [ ] **Step 2: Run it.** Expected: FAIL.
- [ ] **Step 3: Copy the engine and the dev host.**
- [ ] **Step 4: Verify.** `npm run test:unit` passes. Run `task dev`, check its LISTEN pid, then use Playwright to load
  `http://localhost:4317/`. Expected: a dashboard renders with mock data, and switching the scenario to `incident-outage`
  changes the charts. Stop the server.
- [ ] **Step 5: Commit:** `feat(insights): mock engine and standalone dev host`.

### Task 11: Viewer prerequisites: per-instance bridge, memory routing, portal container

**Files:**
- Modify `src/platform/host-bridge.tsx`. Remove the module-level `activeBridgeConfig` and `setActiveHostBridge`.
  Non-React readers (`dashboard-view.ts`, `insights-theme.tsx`) get the bridge passed in, or read it through
  `useHostBridge()` at the hook level. Add `routing?: "url" | "memory"` (default `"url"`) and
  `initialView?: string` (a search string, used when `routing` is `"memory"`).
- Modify `dashboard-view.ts`. In `"memory"` routing, `reflect` never touches `window.history`, and
  `readDashboardLink` parses `bridge.initialView ?? ""` instead of `location.search`.
- Create `src/platform/portal-container.tsx` with `PortalContainerProvider({ container, children })` and
  `usePortalContainer(): HTMLElement` (default `document.body`). Every `createPortal(…, document.body)` and every
  `document.body` use for scroll locking or floating panels in `src/` goes through it:
  - `gamma/{select,multi-select,search-combobox,action-menu,scroll-lock,use-floating-panel}`
  - `observation-tooltip`
  - `trace-dialog`
  - `chart-data-inspector`
  - `metric-inspector`
  - `gamma/confirmation`

  Find the full set with `git grep -nE "createPortal|document\.body" -- ui/packages/insights/src ':!*.test.*'`.
  Document-level keyboard listeners take a `useShortcutTarget(): EventTarget` from the same provider (default `document`).

**Interfaces:**
- Produces `InsightsHostBridge.routing`, `InsightsHostBridge.initialView`, `PortalContainerProvider`,
  `usePortalContainer` and `useShortcutTarget`.

- [ ] **Step 1: Write the tests.**
  - (a) Two `HostBridgeProvider`s with different `basePath` and `onNavigate`: each `HostLink` calls its own
    `onNavigate`, and each view serialises with its own base. This is Review Focus 1.
  - (b) Under `routing: "memory"`, applying `variables`, `range`, `brush` and `navigate` actions leaves
    `history.length` and `location.href` unchanged.
  - (c) Under `PortalContainerProvider` with a detached `div`, an opened `GammaSelect` menu renders inside that `div`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run the full package `test`** and the console e2e smoke (`node ui/e2e/insights-dashboard-query.e2e.mjs`).
  Expected: PASS. The console behaves as before, because the defaults are `url` routing and `document.body`.
- [ ] **Step 5: Commit:** `feat(insights): per-instance host bridge, memory routing and portal container`.

### Task 12: `InsightsViewer`, mount and `<paprika-insights>`

**Files:**
- Create `src/embed/viewer.tsx`, `src/embed/mount.tsx` (adapted from paprika-charts' `mount.tsx`), `src/embed/index.ts`,
  `src/embed/manifest.ts` (from paprika-charts, with `name: "@paprika/insights-ui"`, `version` read from `package.json`
  at build time, and `sourcePath: "ui/packages/insights"`), and `src/embed/viewer.test.tsx` and `src/embed/mount.test.tsx`.

**Interfaces:**
- Produces:
  ```ts
  type InsightsEmbedProps = {
    client: InsightsClient
    hostBridge?: InsightsHostBridge        // routing is forced to "memory"
    theme?: "light" | "dark"               // default "light"; never read from the host document
  } & (
    | { view: "dashboard"; dashboardId: string; initialView?: string }
    | { view: "widget"; dashboardId: string; widgetId: string; initialView?: string }
    | { view: "charts" }
  )
  function InsightsViewer(props: InsightsEmbedProps): JSX.Element
  function mountInsightsEmbed(host: HTMLElement, props: InsightsEmbedProps): { update(p: Partial<InsightsEmbedProps>): void; unmount(): void }
  function defineInsightsElement(tag?: string /* "paprika-insights" */): void
  ```
- `InsightsViewer` with `view: "dashboard"` composes the existing toolbar's time range, variables and refresh controls
  with `DashboardCanvas` at `editing={false}`. There is no editor, document editor, Build with AI, saved-query authoring,
  history or manage panel, and none of their modules are imported, so the bundle stays lean. `view: "widget"` is today's
  `EmbedView`, given `dashboardId` and `initialView` instead of reading `location`. `view: "charts"` is the chart browser.
- `mountInsightsEmbed` attaches an open shadow root if the host has none. It renders into a container `div` inside it,
  applies `theme` as a class on that container (never on `document.documentElement`), and wraps the tree in
  `PortalContainerProvider` with a portal `div` inside the shadow root. `unmount` removes the root and every listener
  it added.

- [ ] **Step 1: Write the tests.**
  - (a) The dashboard view renders a mock-engine dashboard's widgets and has no Edit button.
  - (b) The widget view renders one widget.
  - (c) The module graph of `src/embed/viewer.tsx` (via `import.meta.glob` or a static import scan) does not include
    `document-editor`, `widget-editor`, `ai` or `dashboard-history`.
  - (d) Setting `element.props` before `appendChild`, then remove, re-append, and change `props` produces exactly one
    shadow root and one React root, with `document` listener counts back to baseline after the final remove. This is
    Review Focus 5. Spy on `addEventListener` and `removeEventListener`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run the tests.** Expected: PASS.
- [ ] **Step 5: Commit:** `feat(insights): embeddable dashboard viewer and <paprika-insights>`.

### Task 13: Embed bundle, sandbox and isolation check

**Files:**
- Modify `vite.config.ts`: add a library build (`build.lib`, entry `src/embed/element.ts`, which calls
  `defineInsightsElement()` and re-exports the embed API) to `dist/embed/`, as ESM plus one CSS file. React is bundled.
  Create `src/embed/embed.css` for the shadow root: Tailwind (`@import "tailwindcss"`, with `@source "../"`), the console
  tokens from `ui/src/app/globals.css` (scoped to `:host` and the container instead of `:root`), and the `.dark`
  variant keyed to the container's class. CSS modules compile into the same sheet. The element adopts it as a
  constructable stylesheet, falling back to `<style>`. `@font-face` rules are added to `document.head` once, keyed by a
  data attribute.
- Create `embed-sandbox/index.html` and `embed-sandbox/hostile.css`. Hostile means `* { all: revert }`-style resets,
  `button { background: red }`, `html.dark`, and global `.dark`/`.flex` rules. The page loads `dist/embed` and mounts
  two `<paprika-insights>` elements on the mock engine: a dashboard, and the charts view.
- Create `scripts/embed-check.mjs`, a Playwright node script.
- Add package scripts `build` (`npm run typecheck && vite build`), `pack` (`npm pack --pack-destination dist`),
  `embed:sandbox` (`vite preview` of the sandbox on port `4318` with `strictPort`) and `embed:check`. Wire the Taskfile.

- [ ] **Step 1: Write `embed-check.mjs` assertions.**
  - (a) Computed styles of a widget title inside the shadow root are the same with and without `hostile.css`.
  - (b) A host `<button>` keeps `background: red` after the embed mounts, so styles do not leak out.
  - (c) An opened time-range menu, a tooltip and the chart data dialog are inside the shadow root.
  - (d) Changing variables and the time range, and following a drilldown, leaves `location.href` and `history.length`
    unchanged, and the drilldown reaches the sandbox's `onNavigate` log.
  - (e) The host page has `<html class="dark">` and `prefers-color-scheme: dark` emulated, and the embed has
    `theme="light"`. The embed renders light (check a container background). This is Review Focus 4.
  - (f) The two instances navigate independently.
  - (g) `data-mfe-version` equals the `package.json` version.
- [ ] **Step 2: Run `npm run build && npm run embed:check`.** Expected: FAIL until the bundle works.
- [ ] **Step 3: Implement the bundle and CSS.**
- [ ] **Step 4: Run `task verify`** from the package. Expected: PASS. Run `npm run pack`. Expected:
  `dist/paprika-insights-ui-<version>.tgz`, whose `package.json` `files` cover `dist/embed`, `src` and `README.md`.
- [ ] **Step 5: Commit:** `feat(insights): embed bundle with shadow-DOM isolation check`.

### Task 14: Final docs and stand-up rehearsal

**Files:** `ui/packages/insights/README.md` and `AGENTS.md`. Add the mock engine (scenarios, faults, overrides), the
embedding section (a minimal host snippet using `mountInsightsEmbed` and `<paprika-insights>`, memory routing,
`onNavigate`, `theme`), `task verify`, cutting a version (bump `package.json` → `task pack`), and the full task table.
In `AGENTS.md`, `task verify` becomes the gate for embed and shell changes.

- [ ] **Step 1: Write the sections.**
- [ ] **Step 2: Fresh-clone rehearsal.** Run `task insights:setup && task insights:verify` with no other steps.
  Expected: PASS. Fix the docs where a step was missing.
- [ ] **Step 3: Extraction rehearsal (full).** Copy the package folder alone and run `npm install`, then
  `npm run test:unit && npm run typecheck && npm run lint && npm run build`. Expected: PASS, with only `test:contract`
  needing the repo.
- [ ] **Step 4: Commit, run `superpowers:requesting-code-review` on the whole branch, and open the one PR.** Its body has three sections (Part 1–3), the changed-tests list, the before/after artifact link, and the budget numbers. Deploying the console follows the
  usual path (the `task ci` stamp, then the deploy from the main checkout on master) and only on the owner's word.
