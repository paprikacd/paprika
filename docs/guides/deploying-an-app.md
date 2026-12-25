# Deploying an Application

Deploying a Kubernetes workload with Paprika follows one continuous path from source revision to verified live pods: declare your source (`Git`, `Helm`, `Kustomize`, or `OCI`), let Paprika pin the exact commit SHA into an immutable `Release`, inspect live health and desired-state drift independently, and watch real-time events and logs from the same screen.

![Signal Line architectural illustration of deploying and onboarding a Kubernetes application from Git manifests through AppProject policy to a live workload and bound dashboard](../images/app-deploy-onboarding.png)

## Prerequisites

- Paprika installed on a Kubernetes cluster (Kind, VKE, GKE, EKS, or AKS) — see [Getting Started](../getting-started.md).
- `paprika` CLI configured against your server (`paprika config init --server https://paprika.example.com && paprika login`) or `kubectl` access to your Paprika namespace.
- A reachable Git repository, Helm chart repository, or OCI artifact containing Kubernetes manifests.

## Step 1: Declare an Application (Git, Helm, or Kustomize)

An `Application` (`pipelines.paprika.io/v1beta1`) binds a source repository, rendering path, sync policy, and target namespace or cluster stages:

```yaml
apiVersion: pipelines.paprika.io/v1beta1
kind: Application
metadata:
  name: checkout-api
  namespace: prod-checkout
spec:
  source:
    type: git
    repoUrl: https://github.com/example-org/checkout-api.git
    revision: main
    path: deploy/helm
  stages:
    - name: prod
      ring: 1
  strategy: Rolling
  syncPolicy: Auto
  syncOptions:
    prune: false
  healthChecks:
    - name: checkout-ready
      expression: http.statusCode == 200
      interval: 30s
      httpProbe:
        url: http://checkout-api.prod-checkout.svc.cluster.local:8080/readyz
        method: GET
        timeout: 5
```

<Note title="Safe defaults out of the box">
`syncOptions.prune` defaults to `false`, so deploying an Application for the first time—or onboarding an existing namespace—never deletes pre-existing Kubernetes objects by surprise. See [Drift Detection and Opt-In Pruning](drift-and-prune.md).
</Note>

Apply the manifest or create it directly from the CLI or web console:

```sh
kubectl apply -f checkout-api.yaml
# Start a sync from the Paprika CLI and watch it to the end
paprika apps sync checkout-api -n prod-checkout --watch
```

## Step 2: How Paprika pins and renders your first Release

When the `Application` controller detects a new commit or chart version:

1. **Resolve and pin commit identity:** `repo-server` fetches the Git revision into an isolated, content-addressed mirror and stamps the exact resolved commit SHA into the new `Release` (`stampTemplateSourceIdentity`). Future renders and rollbacks always use that immutable SHA.
2. **Label managed resources cleanly:** The `Release` controller applies rendered manifests with `app.paprika.io/managed-by=paprika`, `app.paprika.io/name=checkout-api`, and `app.paprika.io/release=<release-name>`.
3. **Compute API-group-qualified drift and health together:** `ScalableDiffEngine` compares desired manifests against live cluster objects and assesses resource health directly from the fetched live objects (`DiffResult.Live`)—evaluating Deployments, StatefulSets, Services, and existence-only kinds (`ServiceAccount`, RBAC, PDBs) accurately.

## Step 3: Verify health, drift, resources, and pod logs

After apply completes, verify four concrete signals in the **Application** console view or CLI:

<Steps>
<Step title="Confirm the active pinned Release SHA">
Inspect `status.revision` and verify the resolved commit SHA matches the intended revision in Git.
</Step>
<Step title="Confirm zero desired-state drift">
Check `status.outOfSync == 0` alongside `status.health == Healthy`. Remember that health and drift answer separate questions: a healthy service can still carry manual `kubectl edit` drift.
</Step>
<Step title="Inspect the Kubernetes resource tree and pod logs">
Open the resource hierarchy on the Application page to traverse `Deployment → ReplicaSet → Pod` and stream container logs directly without switching kubeconfigs.
</Step>
<Step title="Verify bound telemetry and health checks">
Confirm `status.healthChecks` reports fresh passing observations and open any automatically matched Insights dashboards via `covers` selectors.
</Step>
</Steps>

## What to read next

- [Onboarding a New App (Golden Path Checklist)](onboarding-a-new-app.md)
- [Health Checks and CEL Probes](health-checks.md)
- [Deployment Strategies and Deterministic Rollbacks](rollout-strategies.md)
- [Monitoring an Application](monitoring-an-app.md)
