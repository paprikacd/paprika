# Paprika v0.9.0: 16 core CRDs graduate to v1beta1, ConfigMap execution journal store, and v1.0.0 GA readiness

**Paprika v0.9.0** is now published—our final pre-`v1.0.0` GA soak release. It graduates all **16 core CustomResourceDefinitions** across Paprika's 5 core API groups from `v1alpha1` to `v1beta1`, introduces a **PVC-free Kubernetes ConfigMap backend** for the split-plane execution journal, enforces dual-version `v1alpha1` ↔ `v1beta1` conversion live in Kind CI, and publishes the operator **CRD Upgrade & Migration Runbook**.

<Focus eyebrow="Release v0.9.0" badge="GHCR Image · OCI Helm Chart · CLI" title="Inspect the verified v0.9.0 release and supply-chain digests" href="https://github.com/paprikacd/paprika/releases/tag/v0.9.0" cta="Open v0.9.0 Release">
Every binary archive ships with SHA-256 checksums and SPDX 2.3 SBOMs alongside immutable `ghcr.io/paprikacd/paprika@sha256:94ea587b...` and `oci://ghcr.io/paprikacd/charts/paprika@sha256:7d01911c...` digests verified at publish time.
</Focus>

## 1. All 16 core CRDs graduate to `v1beta1` with lossless dual-version serving

Upgrading API versions across a running Kubernetes control plane should never force a flag day or put conversion-webhook TLS in the critical path of etcd reads. In `v0.9.0`, all 16 core CRDs across five API groups serve **both** `v1alpha1` (`served: true, storage: false`) and `v1beta1` (`served: true, storage: true`) simultaneously:

- **`pipelines.paprika.io/v1beta1`**: `Application`, `ApplicationSet`, `Release`, `Stage`, `Template`, `Pipeline`, `Artifact`, `AnalysisTemplate`, `AnalysisRun`, `ConftestPolicy`, and `NotificationConfig`
- **`rollouts.paprika.io/v1beta1`**: `Rollout`
- **`core.paprika.io/v1beta1`**: `AppProject` and `Repository`
- **`clusters.paprika.io/v1beta1`**: `Cluster`
- **`observability.paprika.io/v1beta1`**: `ObservabilityProvider`

Experimental and opt-in groups (`policy`, `featureflags`, `providers`, and `sandboxes`) intentionally stay on `v1alpha1` so the GA contract remains narrow and well-tested.

<Columns cols="2">
<Column title="Lossless conversion & CI schema-parity guard">
Every graduated CRD keeps identical OpenAPI v3 structural schemas between `v1alpha1` and `v1beta1`, enforced on every pull request by `TestMultiVersionCRDContract`. Kubernetes converts seamlessly inside the API server via `conversion.strategy: None`, while typed Go `conversion.Hub` / `conversion.Convertible` implementations and 16 round-trip unit tests guard against accidental schema drift.
</Column>
<Column title="Compact CRDs & admission webhook parity">
`make manifests` now generates CRDs with `crd:allowDangerousTypes=true,maxDescLen=0`, keeping `rollouts.rollouts.paprika.io` at `441 KiB` (well below etcd's `1.5 MiB` ceiling) and compressing the entire Helm release to `72.6 KiB` while retaining every OpenAPI validation rule and printer column. All 19 validating and mutating webhook rules declare explicit `matchPolicy: Equivalent` so `v1beta1` writes traverse every admission guard identically to `v1alpha1`.
</Column>
</Columns>

## 2. Live Kind dual-version soak and live cluster proof

`hack/test-helm-upgrade-rollback.sh` now exercises dual-version CRD conversion directly inside CI's `Kind and Helm integration` job:

<Steps>
<Step title="Verify all 16 CRDs serve v1alpha1 + v1beta1 (storage=v1beta1)">
Asserts every graduated CRD advertises `v1alpha1:true:false` and `v1beta1:true:true` before creating resources.
</Step>
<Step title="Write v1alpha1 and v1beta1 resources across all 5 core API groups">
Creates `v1alpha1` `AppProject` and `Stage` objects alongside `v1beta1` `Template`, `Repository`, `ObservabilityProvider`, `Cluster`, and `Rollout` objects, reading every object back through the opposite API version.
</Step>
<Step title="Survive helm upgrade and helm rollback with zero UID drift">
Verifies identical object UIDs, lossless cross-version readback, `0` pod restarts, HTTP `200` on `/healthz` and `/readyz`, and durable execution journal continuity across both upgrade and rollback.
</Step>
</Steps>

## 3. PVC-free Kubernetes ConfigMap store for split-plane execution journals

Not every Kubernetes cluster can allocate additional `ReadWriteOnce` block-storage PVCs—whether due to CSI quotas, account restrictions, or ephemeral dev/staging environments. `v0.9.0` adds `KubeConfigMapMirror` (`internal/journal/k8s_mirror.go`), giving `deploymentMode: split` deployments durable journal persistence without provisioning a new volume:

```yaml
executionJournal:
  enabled: true
  persistence:
    enabled: false
  kubernetesStore:
    enabled: true
    configMapName: paprika-execution-journal
```

- **Bounded & crash-safe**: Persists gzip-compressed `events.jsonl.gz`, `gaps.jsonl.gz`, and `meta.json` capped at `768 KiB` compressed (`16 MiB` gunzip safety ceiling), uses optimistic `retry.RetryOnConflict` writes, and hydrates fail-closed on startup so `api-server` pod replacements never silently drop run history.
- **Verified live**: Enabled on our shared Omega VKE cluster, where `cm/paprika-e2e-execution-journal` persisted live journal history across rolling control-plane deployments with zero new block-storage PVCs.

## 4. Operator CRD Upgrade & Migration Runbook

With all six pre-`v1.0.0` GA exit gates implemented and verified in CI, `v0.9.0` also ships the full operator [CRD Upgrade & Migration Runbook](../../../docs/guides/crd-migration.md) covering Helm-managed vs `crd.enable=false` Server-Side Apply upgrades, optional etcd stored-version migration loops, in-place GitOps manifest updates, and safe `helm rollback` procedures.

<CardGrid cols="3">
<Card eyebrow="Runbook · Operate" title="CRD Upgrade & Migration Runbook" href="../../../docs/guides/crd-migration.md" cta="Read migration runbook">
Step-by-step instructions for upgrading clusters across v1alpha1 to v1beta1, migrating etcd storage versions, and rolling back safely.
</Card>
<Card eyebrow="Readiness · GA" title="v1.0.0 GA Readiness Assessment" href="../../../docs/guides/v1-ga-readiness.md" cta="Inspect GA gates">
Review the updated 23-CRD stability matrix and all six verified pre-1.0 GA gates.
</Card>
<Card eyebrow="Guide · Operations" title="Execution Journal Storage Options" href="../../../docs/guides/operations.md" cta="Read Operations guide">
Configure ReadWriteOnce PVC or ConfigMap-mirrored journal persistence in monolith and split topologies.
</Card>
</CardGrid>
