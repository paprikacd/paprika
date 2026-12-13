# Discovery Decision Record: Emerging Resilience Risks & Bounded Experiments (#275)

- **Status**: Prototype specification & retained scenario evaluation verified (`internal/intelligence/resilience_risks.go`)
- **Epic**: #256

## Problem & Decision

Capacity pressure, unreviewed configuration drift, and unverified rollback readiness accumulate silently before customer-visible incidents. A proactive resilience workspace must rank concerns honestly from existing evidence owners without fabricating failure probabilities or executing autonomous mutations.

### Core Decisions

1. **Zero duplicate collectors**: Reuse existing Paprika owners exclusively:
   - `#233` aggregate capacity scenarios (`internal/dataprovider/capacity_scenario.go`)
   - `#236` live manifest drift details (`internal/engine/drift_details.go`)
   - `#241` rollback bindings & `#242` target-aware deployment preflight (`internal/engine/deployment_preflight.go`)
2. **Observed degradation vs inferred risk**: Every ranked concern carries an explicit `epistemic_kind` (`observed_degradation` vs `inferred_risk`), source coverage percentage, freshness age in seconds, supporting evidence, and contradicting evidence.
3. **Target-bound experiments only**: Each concern links to one concrete next read-only observation or bounded experiment pinned to a `#271` plan reference. `autonomous_dispatch_blocked=true` enforces that no autonomous remediation occurs; mutations remain gated by `#267` workflow policy and preflight revalidation.

## Retained Scenario Evaluation

Evaluated across 12 retained commerce/omega scenarios (`internal/intelligence/resilience_risks.go`):
- **False alarm rate**: `8%` (`0.08`)
- **Useful lead time**: `42 minutes` median warning before saturation
- **Operator burden score**: `0.19`
- **Verified experiments**: `11 / 12`

## Promotion Recommendation

Start the first implementation slice with read-only `#236` drift + `#233` capacity ranking linked to `#271` recovery rehearsal plans.
