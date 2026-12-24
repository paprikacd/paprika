# Measuring platform engineering ROI in Kubernetes: DORA, TTD, TTT, TTR, and the navigation-hop metric

Platform engineering teams are routinely asked to justify consolidation or tooling investments using DORA metrics alone: Deployment Frequency, Lead Time for Changes, Change Failure Rate, and Time to Restore Service. DORA metrics are a strong macro scorecard—but they are too coarse to diagnose *why* a Kubernetes incident took forty minutes instead of six.

When you break down real production postmortems across Kubernetes teams, two services with identical CI pipelines and identical Prometheus scrape intervals can differ by 4× in Mean Time to Recovery. The hidden variable is **incident ergonomics**: how many disconnected tools, logins, kubeconfigs, and filter panels an on-call responder must stitch together by hand.

![Signal Line visual contrasting fragmented six-tab triage against Paprika's continuous four-station incident line](../../../docs/images/incident-triage-one-line.png)

<Focus eyebrow="Follow the operator runbook" badge="TTD · TTT · TTR" title="Review Paprika's Unified Incident Triage Workflow" href="../../../docs/guides/incident-triage-workflow.md" cta="Read triage runbook">
Step-by-step guide to running unified incident response across Paprika Stream, pinned Releases, Insights workbenches, and governed MCP.
</Focus>

## Four operational metrics that expose Kubernetes tool-sprawl drag

Pair DORA with four concrete metrics measured directly from your last five Sev-1 or Sev-2 reviews:

| Metric | What it measures | What a high number usually exposes |
| --- | --- | --- |
| **p50 / p90 TTD (Time to Detect)** | First anomalous pod/CRD event or SLO burn onset → responder acknowledgment | Over-reliance on slow aggregate 5xx alerts without real-time pod/CRD anomaly streaming |
| **p50 / p90 TTT (Time to Triage)** | Acknowledgment → confirmed responsible commit SHA, config diff, or dependency fault | Missing link between alerts, GitOps releases, and service dashboards |
| **p50 / p90 TTR (Time to Resolve)** | Detection → restored SLO compliance in production | Slow Git-revert races, auto-sync rollback fights, or unverified recovery criteria |
| **Navigation hops per incident** | Count of distinct URLs, CLI contexts, and SSO prompts touched during triage | Micro-tool sprawl forcing humans (and AI agents) to act as the integration glue |

## Why separating TTT from TTR changes platform priorities

Most teams lump triage and recovery together under MTTR and conclude they need faster CI builds or faster container pulls. Splitting **Time to Triage (TTT)** out of **TTR** almost always reveals a different truth: **60–75% of incident duration is spent figuring out what changed and verifying which telemetry is telling the truth**, not executing the rollback itself.

Consolidating the operational graph attacks TTT directly:
- **Zero-hop release provenance:** Every `Application` pins its active `Release` commit SHA and separates desired-state drift from live resource health.
- **Automatic dashboard discovery (`covers`):** Opening an `Application` surfaces every covering Insights dashboard automatically—no hunting through folders or re-typing `$namespace` filters.
- **No fake-zero traps:** Nine explicit evidence coverage states (`no_data`, `stale`, `partial`, `zero_valued`, etc.) and fail-closed `exact_id` Loki/Tempo correlation stop responders from chasing false leads for fifteen minutes.
- **Evicted-pod forensics preserved:** Black-Box Flight Recorder capsules eliminate the `kubectl logs --previous` race.

## How to run an honest before-and-after consolidation measurement

Never rely on vendor benchmarks to justify a platform change:

<Steps>
<Step title="Baseline five recent incidents before changing anything">
Record TTD, TTT, TTR, navigation hops, and evicted-evidence misses from real Slack/PagerDuty timestamps.
</Step>
<Step title="Unify the read path first against existing telemetry stores">
Connect Paprika's Observability Gateway and Stream to your existing Prometheus, Loki, Tempo, Pyroscope, and OpenCost backends without changing deployment pipelines.
</Step>
<Step title="Re-measure after 30 days on pilot services">
Compare p50/p90 TTT, TTR, and navigation hops across pilot namespaces before retiring legacy UIs or expanding delivery migration.
</Step>
</Steps>

<CardGrid cols="3">
<Card eyebrow="Blog · Playbook" title="The tool-sprawl consolidation playbook" href="platform-engineering-tool-sprawl-consolidation-playbook.md" cta="Read playbook">
Four-phase roadmap to unify observability first and migrate delivery beside Argo CD or Flux.
</Card>
<Card eyebrow="Blog · Incident Response" title="Cutting TTD and TTR by removing navigation tax" href="reducing-ttd-and-ttr-in-kubernetes-by-consolidating-navigation.md" cta="Read article">
See the exact before-and-after timeline of a six-tab triage vs. Paprika's one-line graph.
</Card>
<Card eyebrow="Docs · Triage" title="Unified Incident Triage Workflow" href="../../../docs/guides/incident-triage-workflow.md" cta="Read runbook">
Operational runbook for humans and MCP agents investigating live production incidents.
</Card>
</CardGrid>
