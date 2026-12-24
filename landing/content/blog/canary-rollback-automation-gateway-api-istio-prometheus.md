# Automated Kubernetes canary rollbacks with Gateway API, Istio, and fail-closed Prometheus analysis

Canary deployments are supposed to make production releases boring: shift 10% of live traffic to the new revision, watch latency and 5xx rates, and either promote safely or roll back before 90% of users notice. Yet in practice, two classic failure modes turn automated canaries into false confidence:

1. **Fail-open metric checks:** A broken Prometheus scrape, a renamed OTel metric, or an empty canary query returns zero series—and the analysis engine treats "no errors found" as a pass, blindly promoting broken code to 100% of production traffic.
2. **GitOps auto-sync rollback fights:** The canary controller rolls back traffic weights, only for a separate GitOps sync controller to fight the rollback or leave the cluster stranded in an inconsistent half-reverted state.

Paprika combines **Istio `VirtualService` and Kubernetes Gateway API `HTTPRoute` traffic shifting**, **fail-closed Prometheus and CEL analysis**, **real-time streaming `RolloutGuardian` comparison**, and **deterministic pinned-SHA rollbacks** inside the same delivery control plane.

<Focus eyebrow="Simulate a canary right now" badge="Client-Side · Zero Cluster Required" title="Test canary traffic weights and fail-closed rollbacks in your browser" href="/paprika/tools/" cta="Launch canary simulator">
Run Paprika's strictly client-side canary rollout simulator to see how threshold breaches and zero-traffic intervals halt progression instead of promoting.
</Focus>

## Why fail-closed analysis is non-negotiable

In real Kubernetes clusters, telemetry fails in boring ways all the time: a ServiceMonitor label drifts, a Prometheus remote-write target lags, or a low-traffic staging service receives zero requests during a two-minute canary step.

Paprika enforces two strict analysis invariants across both `AnalysisTemplate` checks and Insights dashboards:

- **An absent sample is never a zero:** If Prometheus returns an empty vector or fails to respond during a canary gate, the check fails closed and halts promotion rather than assuming `0%` errors.
- **Zero-traffic windows stay undefined:** Error ratios (`5xx / total_requests`) require observed traffic (`> 0`). A canary that handled zero requests has *not* proven it works—it waits or halts instead of advancing automatically.

## Layering Prometheus metrics with live streaming `RolloutGuardian`

Prometheus scrape intervals and PromQL `rate()` windows are essential for SLO error-budget gates, but they naturally lag behind sudden container crashes by 30 to 90 seconds.

Paprika pairs periodic metric gates with **`RolloutGuardian`** inside `Paprika Stream`:

<Steps>
<Step title="Shift weighted traffic through Gateway API or Istio">
Your `Stage` drives standard `HTTPRoute` (Kubernetes Gateway API) or Istio `VirtualService` weights step by step (for example `10% → 25% → 50% → 100%`) using immutable SHA-pinned `Release` manifests.
</Step>
<Step title="Compare canary vs. stable pods live on the stream">
While traffic splits, `RolloutGuardian` watches both the canary and stable pod cohorts over native protobuf informers and targeted log tailing. If canary containers crash-loop, `OOMKill`, or emit error signatures absent from the stable cohort, Paprika flags the divergence immediately—often before the first 1-minute PromQL window completes.
</Step>
<Step title="Freeze pre/post evidence and restore the pinned prior Release">
When either Prometheus/CEL analysis fails closed or `RolloutGuardian` breaches its threshold, Paprika shifts routing back to 100% stable, seals a Black-Box Flight Recorder capsule with the crashing canary's final stderr logs and YAML snapshots, and restores the verified prior pinned `Release` commit SHA cleanly—with zero GitOps self-heal conflict.
</Step>
</Steps>

## Comparing stitched rollouts vs. unified delivery and rollback

| Canary lifecycle stage | Separate GitOps + Rollout controller | Paprika unified delivery & Stream |
| --- | --- | --- |
| **Traffic router** | Istio or Gateway API via separate `Rollout` CRD | Standard Istio `VirtualService` or Gateway API `HTTPRoute` driven directly by `Stage` + `Release` |
| **Empty / broken Prometheus query** | Often requires custom `inconclusiveLimit` tuning to avoid silent promotion | **Fail-closed by default**—empty or unreachable metric queries never pass a canary gate |
| **Sub-minute pod crash detection** | Waits for next PromQL evaluation window | Real-time `RolloutGuardian` compares canary vs. stable events & stderr logs on the live stream |
| **Post-mortem evidence after rollback** | Terminated canary pods vanish before engineers run `kubectl logs` | Flight Recorder freezes `T0 - 120s` pre-window + post-window stderr logs and K8s YAML into a gzip LRU capsule |
| **Rollback execution** | Must coordinate Git revert + rollout abort to avoid auto-sync loops | Restores the prior SHA-pinned `Release` snapshot directly with execution-journal auditability |

<Tip title="Try an Istio canary rollback locally on Kind">
You can run a complete, reproducible Istio canary and rollback scenario locally using Paprika's verified Kind example repository under [Examples → `02-canary-istio-rollback`](/paprika/examples/).
</Tip>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Docs · Canary" title="Configure canary steps, intervals & analysis" href="../../../docs/guides/canary.md" cta="Read canary guide">
Reference for `VirtualService` and `HTTPRoute` steps, Prometheus queries, and pause intervals.
</Card>
<Card eyebrow="Blog · Multi-Cluster" title="Multi-cluster ring promotions without contagion" href="multi-cluster-ring-promotions-without-blast-radius-contagion.md" cta="Read article">
Extend single-cluster canary gates into sequential multi-cluster promotion rings with wave circuit-breakers.
</Card>
<Card eyebrow="Compare · Rollouts" title="Paprika vs Argo Rollouts" href="/paprika/compare/argo-rollouts/" cta="Compare tradeoffs">
Factual architecture comparison covering CRDs, traffic routers, analysis gates, and maturity.
</Card>
</CardGrid>
