# Migrating from Argo CD, Argo Rollouts, and Grafana glue to Paprika without downtime

Argo CD, Argo Rollouts, and Grafana are battle-tested tools—which is exactly why so many engineering teams end up running all three side by side. The pain rarely starts on day one. It shows up a year later when platform engineers spend half their sprint maintaining separate RBAC hierarchies, annotation templates linking Argo apps to Grafana UIDs, Argo Rollouts CRDs that diverge from standard Deployments, and incident handoffs where on-call engineers still race pod evictions in a terminal.

If you want to consolidate onto Paprika's unified control plane, you do **not** need a risky cutover weekend. You can migrate cleanly—one pilot namespace at a time—with **zero pod restarts, zero cascade-delete incidents, and zero changes to your existing Prometheus, Loki, or Tempo storage**.

![Signal Line architectural illustration of deploying and onboarding a Kubernetes application from Git manifests through AppProject policy to a live workload and bound dashboard](../../../docs/images/app-deploy-onboarding.png)

<Focus eyebrow="Step-by-step migration guide" badge="Zero-Downtime Handover" title="Follow the complete Argo CD & Argo Rollouts migration runbook" href="../../../docs/guides/migrating-from-argocd.md" cta="Read migration guide">
Exact concept mapping, non-cascading Argo Application removal commands, prune-safety guardrails, and coexistence rules.
</Focus>

## The three mistakes that cause GitOps migration outages

When teams migrate between Kubernetes CD controllers hastily, almost every outage traces back to one of three avoidable errors:

1. **Dual-reconciler fights:** Creating a Paprika `Application` for a namespace while Argo CD still has `automated.selfHeal: true` active causes both controllers to fight over annotations, labels, and field ownership continuously.
2. **Cascade-deleting live workloads:** Removing an Argo CD `Application` while its `resources-finalizer.argocd.argoproj.io` finalizer is still attached deletes every live Deployment, Service, and PVC in that namespace.
3. **Enabling prune before verifying zero drift:** Turning on `prune: true` during initial adoption before verifying rendered manifest parity risks deleting live objects whose ownership labels differ.

## The safe three-step handover sequence

<Steps>
<Step title="Step 1: Unify observability and streaming first (zero mutations)">
Install Paprika alongside Argo CD, connect your existing Prometheus, Loki, Tempo, Pyroscope, and OpenCost stores via `ObservabilityProvider` resources, and turn on `Paprika Stream` + Black-Box Flight Recorder. Your team gets evicted-pod forensics, release-aware Insights boards, and `/observe/mcp` immediately without changing how a single service deploys.
</Step>
<Step title="Step 2: Hand over one pilot namespace non-cascading">
For your chosen pilot service: disable Argo CD auto-sync/prune, delete the Argo CD `Application` with `--cascade=false` (removing finalizers so live pods stay untouched), and apply the matching Paprika `Application` with `syncOptions.prune: false`. Confirm `ScalableDiffEngine` reports `status.outOfSync == 0` and `status.health == Healthy`.
</Step>
<Step title="Step 3: Retire Argo Rollouts CRDs and Grafana deep-link glue">
Move progressive traffic weights onto Paprika `Stage` canary steps (driving standard Kubernetes `Deployment` + Istio `VirtualService` or Gateway API `HTTPRoute` with fail-closed `AnalysisTemplate` checks) and replace `link.argocd.argoproj.io/*` annotations with declarative Insights `covers` selector rules.
</Step>
</Steps>

## What stays untouched

You keep your Git repositories, your Helm charts and Kustomize overlays, your Istio or Gateway API meshes, and every byte of historical data in Prometheus, Loki, Tempo, Pyroscope, and OpenCost. You only retire the overlapping control-plane glue and duplicated RBAC.

<CardGrid cols="3">
<Card eyebrow="Docs · Migration" title="Migrating from Argo CD & Argo Rollouts" href="../../../docs/guides/migrating-from-argocd.md" cta="Read runbook">
Complete side-by-side concept map and non-cascading handover commands.
</Card>
<Card eyebrow="Compare · Argo CD" title="Paprika vs Argo CD" href="/paprika/compare/argocd/" cta="Compare tradeoffs">
Factual breakdown across diffing, pipelines, canaries, observability, and maturity.
</Card>
<Card eyebrow="Docs · Dashboards" title="Linking Dashboards with covers Rules" href="../../../docs/guides/linking-dashboards.md" cta="Read guide">
Replace fragile Grafana deep-link annotations with declarative selector bindings.
</Card>
</CardGrid>
