# Open-Source Kubernetes CD Tools Compared: Argo CD, Flux, Spinnaker, Tekton, and Paprika

Selecting a Kubernetes continuous delivery stack involves balancing maturity, operational overhead, progressive rollout support, and observability integration. No single tool fits every team.

## Landscape Overview

| Tool | Primary Strength | Built-In Pipelines | Progressive Rollouts | Built-In Observability UI | Maturity |
| --- | --- | --- | --- | --- | --- |
| **Argo CD** | Visual GitOps reconciliation & multi-cluster hub | External (Argo Workflows / CI) | External (Argo Rollouts) | Resource tree only | CNCF Graduated |
| **Flux CD** | Modular Kubernetes-native GitOps toolkit & Helm lifecycles | External CI | External (Flagger) | Headless core | CNCF Graduated |
| **Tekton** | Cloud-native CI/CD pipeline building blocks | Yes (core focus) | External | Tekton Dashboard (pipeline runs) | CDF Graduated |
| **Spinnaker** | Multi-cloud enterprise pipelines & bake/deploy stages | Yes | Yes (Kayenta) | Execution stages | Mature (higher ops footprint) |
| **Paprika** | Unified pinned `Release` delivery, optional `Pipeline` Jobs, canary `Stage` rollouts, Insights dashboards & MCP | Yes (**Verified**) | Yes — Istio & Gateway API (**Verified**) | Yes — 36-chart Insights + workbenches (**Verified**) | Early-stage (`v1alpha1`) |

## How to Evaluate Honestly

- **Start with operational failure modes:** Test how each candidate handles drift reconciliation, unreachable Git commits, failed canary analysis, and RBAC tenant boundaries on a disposable Kind cluster before committing.
- **Avoid double-ownership:** Pick one controller per Kubernetes namespace or resource set. See [GitOps Interoperability](../../../docs/guides/gitops-interoperability.md).
- **Test before adopting:** Try Paprika's zero-sign-in [Kubernetes Tools](/paprika/tools/) and reproducible [Kind Examples](/paprika/examples/), or review our [Production Credibility & Verification Gates](../../../docs/guides/production-credibility.md).
