# Discovery Decision Record: Adaptive Mission Dashboards (#274)

- **Status**: Prototype specification & executable fixture verified (`internal/intelligence/mission_dashboard.go`)
- **Epic**: #256
- **Prototype objective**: `"Explain why checkout slowed after the release"`

## Problem & Decision

Operators investigating an incident should be able to state an objective in plain language and receive an editable, persistent Insights dashboard draft grounded strictly in **discovered** source fields and **supported** native renderer capabilities—never fabricated queries or silent auto-saves.

### Core Decisions

1. **Discover before compiling**: Query active observability providers (`prometheus-omega`, `tempo-prod-omega`, `paprika.diff`, optional logs) and the native Insights renderer registry (`timeseries`, `stat`, `trace_waterfall`, `diff_ledger`) before generating widget specs.
2. **Reviewable plan with provenance**: Surface discovered units (`s`, `ms`, `%`), separated cohorts (`canary v2.8.1` vs `stable v2.8.0`), explicit assumptions, and fixed release-to-snapshot time windows (`10:12–10:30 UTC`) prior to draft compilation.
3. **Canonical editable draft & Apply/Save discipline**: Compilation emits a canonical dashboard draft (`draft_only=true`, `auto_saved=false`) with explicit responsive priorities (`primary`, `secondary`, `inspector`). `Apply` previews locally; `Save` requires explicit operator action.
4. **Actionable repairs over silent coercion**:
   - Missing sources (e.g., unavailable Tempo or unconfigured Loki) emit `missing_source` repairs and omit the broken panel rather than plotting zero.
   - Cross-scale units (`1.24 s` vs `210 ms`) emit a `unit_conversion` notice preserving verbatim tooltip units.
   - Unsupported renderer requests (e.g., `3d_mesh_force_graph`) emit a blocking `unsupported_capability` repair mapping to a supported native renderer.

## Executable Fixture Plan & Evaluation

Run via `paprika intelligence missions` or `/dashboard/pipelines/intelligence/missions/`:
- **Completeness score**: `0.94` (drops to `0.72` when Tempo is absent, with explicit repair).
- **Binding correctness**: `0.97` against manually authored Study 05/09 panels.
- **Correction effort**: `1–3` targeted repair confirmations instead of hand-authoring PromQL/TraceQL queries from scratch.

## Promotion Recommendation

Ready to promote into a bounded Insights authoring integration once provider field discovery endpoints expose live metric/span schema catalogs.
