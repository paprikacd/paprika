# @paprika/insights-ui

The Insights UI: dashboards, the chart browser, the query and dashboard editors, and the widget lab. It lives in
the Paprika repository under `ui/packages/insights` as an npm workspace package and is written to stand alone, so
it can later move to its own repository (see "Extraction boundary").

## Quick start

From the repository root (needs Node and [Task](https://taskfile.dev)):

```sh
task insights:setup   # npm ci in ui/ (workspace + react-grid-layout patch) and in lab/
task insights:check   # typecheck, lint, boundary, script tests, unit and contract tests
```

Or from this folder: `task setup && task check`. `task --list` shows every task.

## Public API

`package.json` `exports` is the only supported surface. Import from these entries, never from `src/` paths.

| Entry | Contents |
| --- | --- |
| `@paprika/insights-ui` | The package index. |
| `@paprika/insights-ui/core` | Dependency-light host helpers: the `InsightsClient` factory and types, `readEmbedRequest`, the host bridge, snapshot deletion. Safe to import eagerly. |
| `@paprika/insights-ui/app` | `InsightsApp`, the full workspace. Heavy: load it behind a dynamic import (`next/dynamic` with `ssr: false` in the console) so the first view stays within the budget. |
| `@paprika/insights-ui/testing` | Node-loadable helpers and fixtures for tooling (`ui/e2e`, `hack/`, `demo/`). |

`./mock` and `./embed` are declared in `exports` but are not implemented yet.

Repository folders outside `ui/` reach `./testing` through `hack/insights-ui-testing.mjs`, because only `ui/` has the
workspace symlink in its `node_modules`.

## Tasks

Run as `task <name>` here, or `task insights:<name>` from the repository root.

| Task | Does |
| --- | --- |
| `setup` | `npm ci` in `ui/` (applies the patch) and in `lab/`. |
| `test` | Both vitest projects (`unit`, `contract`). |
| `test:unit` | The unit project only. Needs nothing outside this folder. |
| `test:contract` | The contract project: tests that read repository files (Go schemas, examples, docs). |
| `test:scripts` | Node tests for `scripts/` (the boundary check) and `./testing` loadability. |
| `typecheck` | `tsc --noEmit`. |
| `lint` | `eslint .`. |
| `boundary` | The extraction boundary check. |
| `check` | typecheck, lint, boundary, test:scripts, test. No browser, no server. |
| `lab:dev`, `lab:build`, `lab:test` | The widget lab (`lab/`, its own `package.json`): dev server, gallery build, tests. |
| `verify` | `check`, then `lab:test` and `lab:build`. It also runs `build` and `embed:check`, which are not available yet, so `verify` currently fails at that step. |

`dev`, `build`, `pack`, `embed:sandbox` and `embed:check` are placeholders that exit with "not yet available".

The npm scripts behind the tasks are in `package.json`. `npm run schema:generate` rewrites the generated example
and schema artifacts (see "Generated files").

## Contract tests

`*.contract.test.ts(x)` assert agreement with the rest of the repository (Go-served schemas, starter dashboards,
design docs). They are the only code that needs the surrounding repository, and they find it only through
`src/contract-paths.ts` (`repoPath(...)`). The repository root defaults to four folders above `src/`; set
`PAPRIKA_REPO_ROOT` to point at it from elsewhere. Outside the repository, run `npm run test:unit`.

## Extraction boundary

`node scripts/check-boundary.mjs` (`task boundary`) enforces four rules:

- **out**: nothing in `src/`, `dev/` or `scripts/` imports a path outside the package, including the console's `@/`
  alias. Contract tests are exempt, through `contract-paths.ts`.
- **in**: nothing else in the repository imports a path inside the package. Importers use the package name and a
  declared entry.
- **next**: package source does not import Next.
- **env**: package source does not read `process.env`, except tests and `src/contract-paths.ts`.

`lab/` is the package's own tooling and may import `src/` internals.

To check extraction for real, copy this folder (without `node_modules` and `lab/node_modules`) somewhere else, run
`npm install` there (its postinstall, `scripts/apply-patch.mjs`, applies the react-grid-layout patch when the package is
installed on its own), then `npm run test:unit && npm run typecheck && npm run lint`. Contract tests need the
repository and are skipped in a copy.

## Generated files

- `src/gen/` holds protobuf output from `buf generate --template buf.gen.insights-ui.yaml` (run by
  `make generate-proto`). Do not edit it.
- The example catalog and schema artifacts under `src/repository-examples/` are written by
  `npm run schema:generate`. Do not edit them by hand.

## react-grid-layout patch

`patches/react-grid-layout+2.3.0.patch` forwards `enableUserSelectHack` through the grid's drag and resize
config. `ui/`'s postinstall (`--patch-dir packages/insights/patches`) and the lab's (`--patch-dir ../patches`)
apply it, and installation fails on a mismatch. A standalone copy applies it through its own postinstall. Details and the upgrade rule are in `patches/README.md`.
