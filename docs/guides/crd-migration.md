# CRD Upgrade & Migration Runbook (`v1alpha1` → `v1beta1`)

This runbook covers upgrading live Paprika clusters across the `v1alpha1` →
`v1beta1` CustomResourceDefinition (CRD) graduation, migrating persisted
objects in etcd to the `v1beta1` storage version, updating GitOps manifests,
rolling back safely, and reviewing every operator-facing change since `v0.7.0`.

<Important title="Backward-compatible dual-version serving">
All 16 graduated core CRDs serve **both** `v1alpha1` and `v1beta1`
simultaneously (`v1beta1` is the storage version; `v1alpha1` remains served).
Existing `v1alpha1` manifests, controllers, CLI clients, and Terraform configs
continue working without modification during and after the upgrade.
</Important>

## 1. Graduated API Groups vs Experimental Track

| API Group | Served Versions | Storage Version | CRDs |
| --- | --- | --- | --- |
| `pipelines.paprika.io` | `v1alpha1`, `v1beta1` | `v1beta1` | `Application`, `ApplicationSet`, `Release`, `Stage`, `Template`, `Pipeline`, `Artifact`, `AnalysisTemplate`, `AnalysisRun`, `ConftestPolicy`, `NotificationConfig` |
| `rollouts.paprika.io` | `v1alpha1`, `v1beta1` | `v1beta1` | `Rollout` |
| `core.paprika.io` | `v1alpha1`, `v1beta1` | `v1beta1` | `AppProject`, `Repository` |
| `clusters.paprika.io` | `v1alpha1`, `v1beta1` | `v1beta1` | `Cluster` |
| `observability.paprika.io` | `v1alpha1`, `v1beta1` | `v1beta1` | `ObservabilityProvider` |
| `policy.paprika.io` | `v1alpha1` | `v1alpha1` | `Policy` *(pre-GA track)* |
| `featureflags.paprika.io` | `v1alpha1` | `v1alpha1` | `FeatureFlag`, `FeatureFlagBinding` *(experimental)* |
| `providers.paprika.io` | `v1alpha1` | `v1alpha1` | `CapacityProvider`, `DataProviderBinding` *(experimental)* |
| `sandboxes.paprika.io` | `v1alpha1` | `v1alpha1` | `Sandbox`, `SandboxRun` *(opt-in)* |

## 2. How Lossless Conversion Works

- **Structurally identical OpenAPI v3 schemas**: Every graduated CRD maintains
  identical `v1alpha1` and `v1beta1` structural schemas (enforced on every PR
  by `TestMultiVersionCRDContract` in `api/pipelines/v1alpha1/crd_multiversion_test.go`).
  Kubernetes performs lossless in-apiserver conversion via
  `conversion.strategy: None`, eliminating conversion-webhook TLS failure modes
  during cluster upgrades.
- **Typed Go Hub/Spoke conversion**: Every `v1beta1` root type implements
  `conversion.Hub` and every `v1alpha1` root type implements
  `conversion.Convertible`, verified by round-trip unit tests across all 16
  CRDs and live Kind dual-version soak tests (`hack/test-helm-upgrade-rollback.sh`).
- **Admission webhook equivalence**: Every entry in
  `ValidatingWebhookConfiguration` and `MutatingWebhookConfiguration` declares
  `matchPolicy: Equivalent`, ensuring objects written via `v1beta1` pass
  through every Paprika admission rule identically to `v1alpha1`.
- **Compact CRD footprints**: `make manifests` generates CRDs with
  `crd:allowDangerousTypes=true,maxDescLen=0` so every multi-version CRD stays
  well under etcd's `1.5 MiB` object ceiling (`rollouts.rollouts.paprika.io`
  stays under `450 KiB`, and the full Helm release compresses under `80 KiB`)
  without removing any OpenAPI validation rule, enum, default, or printer column.

## 3. Upgrading an Existing Cluster

<Steps>
<Step title="Confirm cluster context and current Helm release">

Verify you are targeting the intended cluster and capture the current release
revision so rollback remains immediate:

```sh
kubectl config current-context
helm history paprika -n paprika-system --max 5
```

</Step>
<Step title="Apply CRDs before upgrading workloads (when crd.enable=false)">

If your cluster manages CRDs outside Helm (`--set crd.enable=false`), apply
the updated multi-version CRDs using **Server-Side Apply** so large schemas
never hit client-side `last-applied-configuration` annotation limits:

```sh
kubectl apply --server-side --force-conflicts -f config/crd/bases/
```

When `crd.enable=true` (the chart default), Helm updates the chart-managed CRD
templates automatically and retains `helm.sh/resource-policy: keep` so
uninstalls never delete cluster CRDs.

</Step>
<Step title="Upgrade Paprika via Helm and verify health">

Upgrade the release preserving existing Secrets, signing keys, and Insights
volumes:

```sh
helm upgrade paprika oci://ghcr.io/paprikacd/charts/paprika \
  --version <TARGET_VERSION> \
  -n paprika-system \
  -f your-values.yaml \
  --wait
```

Verify that all workloads report `0` restarts and HTTP `200` on `/healthz` and
`/readyz`, and confirm all 16 core CRDs serve `v1beta1` as the storage version:

```sh
kubectl get crd \
  applications.pipelines.paprika.io \
  releases.pipelines.paprika.io \
  stages.pipelines.paprika.io \
  templates.pipelines.paprika.io \
  pipelines.pipelines.paprika.io \
  rollouts.rollouts.paprika.io \
  appprojects.core.paprika.io \
  repositories.core.paprika.io \
  clusters.clusters.paprika.io \
  observabilityproviders.observability.paprika.io \
  -o custom-columns='NAME:.metadata.name,STORED:.status.storedVersions,VERSIONS:.spec.versions[*].name'
```

</Step>
<Step title="Verify cross-version readback">

Pick any existing `v1alpha1` resource and read it through `v1beta1`:

```sh
kubectl get applications.v1beta1.pipelines.paprika.io -A
kubectl get appprojects.v1beta1.core.paprika.io -A
```

Both commands should return your existing objects with identical UIDs, specs,
and statuses.

</Step>
</Steps>

## 4. Migrating Persisted etcd Objects to `v1beta1`

Upgrading the CRD switches the **storage version** for all new writes to
`v1beta1`, while objects that have not been written since the upgrade remain
encoded in etcd at `v1alpha1` (visible in `.status.storedVersions`, which will
read `["v1alpha1", "v1beta1"]`).

To rewrite existing objects in etcd to `v1beta1` before any future removal of
`v1alpha1` (planned no earlier than `v1.x` after a documented deprecation
window), run a safe no-op patch loop per graduated CRD or use Kubernetes
`StorageVersionMigration`:

```sh
for resource in \
  applications.v1beta1.pipelines.paprika.io \
  applicationsets.v1beta1.pipelines.paprika.io \
  releases.v1beta1.pipelines.paprika.io \
  stages.v1beta1.pipelines.paprika.io \
  templates.v1beta1.pipelines.paprika.io \
  pipelines.v1beta1.pipelines.paprika.io \
  artifacts.v1beta1.pipelines.paprika.io \
  analysistemplates.v1beta1.pipelines.paprika.io \
  analysisruns.v1beta1.pipelines.paprika.io \
  conftestpolicies.v1beta1.pipelines.paprika.io \
  notificationconfigs.v1beta1.pipelines.paprika.io \
  rollouts.v1beta1.rollouts.paprika.io \
  appprojects.v1beta1.core.paprika.io \
  repositories.v1beta1.core.paprika.io \
  clusters.v1beta1.clusters.paprika.io \
  observabilityproviders.v1beta1.observability.paprika.io; do
  kubectl get "$resource" -A -o jsonpath='{range .items[*]}{.metadata.namespace} {.metadata.name}{"\n"}{end}' \
    | while read -r ns name; do
        [ -n "$name" ] || continue
        kubectl patch "$resource" "$name" -n "$ns" --type=merge \
          -p '{"metadata":{"annotations":{"paprika.io/storage-migrated-to":"v1beta1"}}}'
      done
done
```

<Note title="Updating GitOps manifests cleanly">
Because `v1alpha1` and `v1beta1` map to the exact same Kubernetes resource
identity (`Group` + `Kind` + `Namespace` + `Name`), changing
`apiVersion: pipelines.paprika.io/v1alpha1` to `apiVersion: pipelines.paprika.io/v1beta1`
in Git updates objects in place without recreating pods, Releases, or PVCs.
</Note>

## 5. Rollback Procedure

If an upgrade must be reversed:

1. Run `helm rollback paprika <PREVIOUS_REVISION> -n paprika-system --wait`.
2. Leave the upgraded multi-version CRDs installed—**never** delete Paprika
   CRDs during rollback, as deleting a CRD cascades deletion to all custom
   resources of that kind.
3. Previous Paprika controller binaries using `v1alpha1` clients continue
   reading and writing every object seamlessly through the Kubernetes API
   server because `v1alpha1` remains `served: true` with lossless conversion.

## 6. Operator-Facing Changes Since `v0.7.0`

- **Split-plane durable execution journal (`v0.8.0`+)**: Enabling
  `executionJournal.enabled=true` enforces a single-writer guard at Helm render
  time (`apiServer.replicas == 1`, HPA disabled, and `strategy.type: Recreate`
  when `executionJournal.persistence.enabled=true`). Clusters where CSI cannot
  provision new `ReadWriteOnce` volumes can set
  `executionJournal.persistence.enabled=false` and
  `executionJournal.kubernetesStore.enabled=true` to persist journal history in
  a gzip-compressed namespace ConfigMap (`768 KiB` cap).
- **Helm `strategy.rollingUpdate: null` overlays**: Setting
  `strategy.type: Recreate` with `strategy.rollingUpdate: null` now renders
  cleanly under both Helm 3 (`v3.21.2`) and Helm 4 without `dig` nil-map
  template errors.
- **Compact multi-version CRDs (`v1beta1` graduation)**: Core CRDs now serve
  both `v1alpha1` and `v1beta1` (`storage: true` on `v1beta1`) using
  `maxDescLen=0` schema compaction and explicit `matchPolicy: Equivalent` on
  validating and mutating admission webhooks.
