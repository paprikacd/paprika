# @paprika/insights-ui agent rules

Package README: `README.md` (setup, tasks, public API). This file holds only the rules to keep.

## Boundary

- Import only inside the package. No `@/` alias, no paths outside it, no Next imports, no `process.env` in source.
  `scripts/check-boundary.mjs` enforces it (`task boundary`).
- Code elsewhere in the repository imports the package only through `@paprika/insights-ui`, `/core`, `/app` or
  `/testing`, never `src/` paths. Outside `ui/` (`hack/`, `demo/`) use `hack/insights-ui-testing.mjs` for `/testing`.
- Load `/app` behind a dynamic import. Keep `/core` dependency-light. The first-view budget
  (`ui/scripts/check-insights-budget.mjs`) must stay green; raising it needs the owner's approval.
- Reach repository files from tests only through `src/contract-paths.ts` (`repoPath(...)`), and only in
  `*.contract.test.ts(x)` files.

## Before claiming done

- Run `task insights:check` from the repository root (or `task check` here). Not `vitest` alone.
- Changes to the widget lab also need `task insights:lab:test` and `task insights:lab:build`.
- `task insights:verify` is the full gate, but it fails until the `build` and `embed:check` tasks land.
- Changes to the console's page or bundle: `cd ui && npm run insights-budget`.

## Generated files

- Never hand-edit `src/gen/` (protobuf; regenerate with `make generate-proto`) or the example and schema JSON under
  `src/repository-examples/`. Regenerate with `npm run schema:generate` and commit the result.
- Data models are protobuf. Add fields to the proto, then regenerate.

## Visual checks

For any visible change, look at it in the real app or lab, not just in tests: light and dark themes, and widths 1512,
1024, 768 and 390 (also narrow tiles). Number display honours the decimals setting.

## react-grid-layout patch

`patches/react-grid-layout+2.3.0.patch` is load-bearing and the version is pinned. On a version bump, regenerate the
patch against the new source or replace it with an upstream option; never drop it silently. See `patches/README.md`.
