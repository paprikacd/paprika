# Onboarding a New Application (Production Golden Path)

Onboarding a new production service to Kubernetes shouldn't mean updating six disconnected tools by hand. This checklist walks through Paprika's complete golden path—putting tenancy boundaries, credentials, delivery, health verification, dashboards, and Black-Box Flight Recorder protection in place in one cohesive workflow.

![Signal Line architectural illustration of deploying and onboarding a Kubernetes application from Git manifests through AppProject policy to a live workload and bound dashboard](../images/app-deploy-onboarding.png)

## Step 1: Define tenancy boundaries with `AppProject`

Before creating team workloads, scope allowed namespaces, target clusters, source repositories, and optional sandbox egress/spend quotas inside an `AppProject`:

- Restrict which target clusters and namespaces the team's `Application`s and `Stage`s may mutate.
- Enforce allowed Git/Helm/OCI repository URLs so untrusted sources cannot be deployed into production namespaces.
- If the service runs untrusted CI or AI agent steps, configure `AppProject` sandbox quotas and egress rules (`restricted` / `deny`)—see [Sandbox Execution Control Plane](sandboxes.md).

## Step 2: Configure source credentials and webhooks

- Store private Git or OCI registry credentials in a namespace-scoped Kubernetes Secret referenced by your `Template` or `Application` (`secretRef`). Never commit tokens into manifests or Git.
- Point your Git provider's push webhook at Paprika's isolated `webhook-receiver` endpoint so new commits trigger immediate reconciliation without waiting on polling intervals.
- Keep `syncOptions.prune: false` during initial onboarding until desired and live manifests converge cleanly (`0 OutOfSync`).

## Step 3: Add real health checks and rollback guardrails

Do not rely solely on kubelet readiness probes to protect production deploys:

```yaml
spec:
  selfHeal:
    autoRevertOnHealthFailure: true
    healthFailureThreshold: 3
    cooldown: 5m
  healthChecks:
    - name: api-readyz
      expression: http.statusCode == 200 && http.bodyJson.ok == true
      interval: 30s
      httpProbe:
        url: http://payments-api.prod-payments.svc.cluster.local:8080/readyz
        method: GET
        timeout: 5
```

- Set `healthFailureThreshold: 3` so one transient probe timeout never causes a flapping rollback.
- Attach a reusable Prometheus `AnalysisTemplate` for 5xx error rates and p99 latency thresholds if the service serves live traffic. See [Health Checks and CEL Probes](health-checks.md) and [Analysis Templates](analysis-templates.md).

## Step 4: Link release-bound Insights dashboards (`covers`)

Ensure every on-call engineer lands on real telemetry in one click from the `Application` page:

1. Verify your service's Prometheus/OTel metrics, Loki logs, and Tempo traces are reachable through an `ObservabilityProvider` (with read-only credentials in a Secret labeled `observability.paprika.io/credentials=true`).
2. Start from a first-party Insights starter (`service-overview`, `slo-burn-rate`, `namespace-capacity`) or bind an existing dashboard by adding a declarative `covers` rule matching the Application's namespace and name.
3. Verify live series coverage with `query_dashboard` (or **Insights → Explore**) so missing scrapes surface explicitly instead of drawing fake zeros. See [Linking Dashboards to Applications](linking-dashboards.md) and [Validating Dashboard Data Coverage](dashboard-data-coverage.md).

## Step 5: Protect critical workloads with Paprika Stream & Flight Recorder

Attach a saved stream filter or OpenAPI v3 **CEL recording trigger** for the new service's namespace and critical CRDs (`Certificate`, `HTTPRoute`, `ExternalSecret`). If a pod crashes or gets evicted during its first week in production, the **Black-Box Flight Recorder** freezes the `T0 - 120s` pre-window events, final stderr logs, and YAML snapshots automatically.

## Production onboarding checklist

| Gate | How to verify | Reference |
| --- | --- | --- |
| **Tenancy & RBAC** | `AppProject` bounds namespaces/repos; caller OIDC/RBAC tested | [Auth & Authorization](auth.md) |
| **Immutable source pinning** | First `Release` stamps exact Git commit SHA | [Deploying an App](deploying-an-app.md) |
| **Zero unintended drift** | `status.outOfSync == 0` with `syncOptions.prune: false` | [Drift & Pruning](drift-and-prune.md) |
| **Health & auto-rollback** | `status.healthChecks` fresh; `healthFailureThreshold` configured | [Self-Healing & Recovery](self-healing.md) |
| **Dashboard coverage** | `list_application_dashboards` resolves board; live series verified | [Linking Dashboards](linking-dashboards.md) |
| **DR & backup** | Namespace included in Velero CRD schedule | [Disaster Recovery](disaster-recovery.md) |

## Next steps

- Coming from Argo CD? Follow [Migrating from Argo CD and Argo Rollouts](migrating-from-argocd.md).
- Set up multi-cluster promotion rings in [Environment Promotion](environment-promotion.md) and [Multi-Cluster Delivery](multi-cluster.md).
