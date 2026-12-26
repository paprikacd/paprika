# Rollbacks and Recovery

A rollback in Paprika is deterministic: because every `Release` stamps the exact resolved Git commit SHA into its template spec (`stampTemplateSourceIdentity`), rolling back restores a verified prior revision cleanly—without waiting on CI rebuilds or fighting a GitOps auto-sync loop.

![Signal Line schematic of a canary branch passing through a caliper health gate and executing a deterministic return arc back to a pinned stable release anchor](../images/rollouts-health-rollback.png)

## Three ways a rollback happens

| Rollback mode | Trigger | Behavior |
| --- | --- | --- |
| **Manual operator rollback** | Web console **Rollback** action, CLI, Connect-RPC API, or confirmed MCP write | Restores the selected prior `Release` snapshot and records every step in the durable execution journal |
| **Automatic health rollback** | `spec.selfHeal.autoRevertOnHealthFailure: true` after `healthFailureThreshold` consecutive fresh failed probes, within `healthRevertWindow` (10 minutes by default) of the release completing | Requests rollback cleanly while respecting `cooldown`, sync windows, and management policies |
| **Canary / Analysis rollback** | Fail-closed `AnalysisTemplate` breach (`onFailure.action: rollback`), missing/zero-traffic canary metric, or `RolloutGuardian` stream divergence | Shifts Istio `VirtualService` / Gateway API `HTTPRoute` traffic back to 100% stable and seals a Flight Recorder capsule |

## Step-by-step manual rollback

<Steps>
<Step title="Inspect the active Release and prior healthy candidates">
Open the `Application` page (or run `paprika apps get <app> -n <namespace>`) to compare the active `Release` commit SHA against the last verified `Complete` / `Healthy` release. Capture or pin any relevant **Flight Recorder** capsule first if you need postmortem logs from the failing pods.
</Step>
<Step title="Trigger rollback and confirm target context">
Trigger rollback from the Application's release history in the console or via the CLI/API. Notice that Paprika's MCP write surface requires an explicit second confirmation bound to the exact rollback arguments before executing.
</Step>
<Step title="Verify traffic cutover and live convergence">
Watch the Application's live resources, `status.healthChecks`, and `covers`-bound Insights dashboards until 5xx error rates and latency recover and `status.health` returns to `Healthy`.
</Step>
</Steps>

## Why Paprika does not fight your rollback

In many GitOps controllers, rolling back a live Deployment triggers an immediate auto-sync conflict that re-applies the broken commit from `main`. In Paprika:

- **Held state after rollback:** Once rolled back (or once `ReleaseRetriesExhausted` latches), Paprika holds the release cleanly rather than re-applying the bad commit in a loop.
- **Continuous observation while held:** Paprika keeps evaluating live resource health and desired-state drift while the release is held so operators always see true live status.
- **Explicit recovery forward:** Shipping a fixed commit to Git—or running `paprika apps retry <app> -n <namespace> --watch` after resolving a transient dependency failure—starts a fresh release flow and clears the exhausted latch cleanly.

<Warning title="Never delete a Release CR to retry or roll back">
Every applied Kubernetes object carries `app.paprika.io/release`. Deleting a `Release` invokes `cleanupManagedResources`, which can delete its live managed workloads. Always roll back to a prior revision or use `paprika apps retry`.
</Warning>

## Related guides

- [Self-Healing and Thresholded Recovery](self-healing.md)
- [Deployment Strategies and Deterministic Rollbacks](rollout-strategies.md)
- [Health Checks and CEL Probes](health-checks.md)
- [Unified Incident Triage Workflow](incident-triage-workflow.md)
