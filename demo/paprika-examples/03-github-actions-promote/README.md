# Example 03: GitHub Actions Build, Promote, and Verify

**Pinned versions:** `actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1`, Paprika CLI `v0.5.0`.

## Workflow

Copy [workflow.yaml](./workflow.yaml) into `.github/workflows/deliver.yaml` and configure repository secret `PAPRIKA_OIDC_TOKEN` (or GitHub OIDC exchange).

## Expected Output

```text
# 1. Immutable image pushed as ghcr.io/<org>/<app>@sha256:<digest>
# 2. paprika apps sync orders -n prod starts a sync of the revision the Application names
# 3. paprika releases list -n prod shows pinned revision and Healthy phase
```

## Failure Injection & Recovery

```sh
# Supply an unreachable commit SHA to verify immutable release pinning fails closed:
kubectl -n prod patch applications.pipelines.paprika.io orders --type merge \
  -p '{"spec":{"source":{"revision":"0000000000000000000000000000000000000000"}}}'
paprika apps get orders -n prod
# Expected: the source fails to resolve with "the remote has no such commit" and the previous Healthy release stays live.
```

## Teardown

```sh
rm -f .github/workflows/deliver.yaml
```
