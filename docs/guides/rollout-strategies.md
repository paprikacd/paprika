# Deployment Strategies and Deterministic Rollbacks

Paprika manages Kubernetes workload rollouts through declarative `Application`, `Stage`, and `Release` CustomResources. Every `Release` stamps the exact resolved Git commit SHA (`stampTemplateSourceIdentity`) so deployments, promotions, and rollbacks render deterministically without floating branch skew.

## Choosing a rollout strategy

| Strategy | Best fit | Traffic control | Rollback speed & safety |
| --- | --- | --- | --- |
| **RollingUpdate** | Stateless services with fast readiness probes and backward-compatible APIs | Native Kubernetes Deployment `maxSurge` / `maxUnavailable` + PDB | Fast; restores previous pinned `Release` revision |
| **Blue-Green** | Services requiring full side-by-side preview validation before instant traffic cutover | Service selector / router cutover after preview verification | Instant traffic flip back to standby stable revision |
| **Canary** | High-traffic APIs where incremental exposure (`10% → 25% → 50% → 100%`) limits blast radius | Istio `VirtualService` or Kubernetes Gateway API `HTTPRoute` weights | Automated halt and shift to 100% stable on fail-closed gate breach |

## Fail-closed canary analysis

Progressive canary steps combine three verification layers:

1. **Prometheus and CEL `AnalysisTemplate` checks:** Evaluate error rates, latency quantiles, and HTTP health probes against explicit `successCondition` / `failureCondition` expressions. See [Analysis Templates](analysis-templates.md).
2. **Strict missing-data semantics:** An empty Prometheus result, unreachable scrape target, or zero-traffic window **never** passes as `0%` errors. Checks fail closed so broken monitoring cannot silently promote a faulty release.
3. **Real-time `RolloutGuardian`:** Watches canary and stable pod cohorts live over `Paprika Stream` to catch crash loops, `OOMKilled` exits, and novel stderr error signatures before the next PromQL evaluation window finishes.

## Multi-stage promotion and gates

Chain `Stage` resources across rings (`dev → staging → prod`) with explicit [Approval Gates](gates.md):

- **Smoke-test gates:** Verify live HTTP readiness against the deployed stage before advancing.
- **Duration soak gates:** Hold promotion for a configured soak window while background `AnalysisRun` checks observe steady-state behavior.
- **Manual approval gates:** Pause promotion into sensitive production rings until an authorized operator approves via CLI (`paprika gates approve`), console, or API.

## Deterministic rollbacks without GitOps auto-sync fights

When a health check breaches `healthFailureThreshold` ([Self-Healing and Recovery](self-healing.md)) or an operator triggers a rollback:

<Steps>
<Step title="Inspect rollback candidates and execution evidence">
Review the active `Release` pinned commit SHA, live desired-state diff, health check history (`status.healthChecks`), and any sealed Flight Recorder capsule.
</Step>
<Step title="Shift traffic back and restore the prior pinned Release">
Paprika shifts `VirtualService` / `HTTPRoute` weights back to 100% stable and restores the verified prior `Release` snapshot with full execution-journal auditability.
</Step>
<Step title="Hold cleanly until a new revision or explicit operator retry">
Paprika holds the rolled-back release without fighting itself in an auto-sync loop. Once the fix is pushed (or a transient issue is resolved), trigger a fresh rollout or run `paprika apps retry <app> -n <namespace> --watch`.
</Step>
</Steps>

<Warning title="Never delete a Release to retry a rollout">
Every applied resource carries the `app.paprika.io/release` label so `cleanupManagedResources` can clean up deliberately deleted releases. Deleting an active `Release` can remove its live managed workloads—always use `paprika apps retry` or rollback instead.
</Warning>

## Related guides

- [Canary deployments with Istio and Gateway API](canary.md)
- [Environment promotion across stages](environment-promotion.md)
- [Drift detection and safe opt-in pruning](drift-and-prune.md)
- [Interactive Deployment YAML Generator and Canary Simulator](/paprika/tools/)
