# Example 03: GitHub Actions Build, Promote, and Verify

**Pinned versions:** `actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1`, Paprika CLI `v0.5.0`.

## Workflow

Copy [workflow.yaml](./workflow.yaml) into `.github/workflows/deliver.yaml` and configure repository secret `PAPRIKA_OIDC_TOKEN` (or GitHub OIDC exchange).

## Expected Output

```text
# 1. Immutable image pushed as ghcr.io/<org>/<app>@sha256:<digest>
# 2. paprika apps sync orders --revision <git-sha>
# 3. paprika releases list -n prod shows pinned revision and Healthy phase
```

## Failure Injection & Recovery

```sh
# Supply an unreachable commit SHA to verify immutable release pinning fails closed:
paprika apps sync orders --revision 0000000000000000000000000000000000000000
# Expected: non-zero exit with "remote has no such commit"; previous Healthy release remains live.
```

## Teardown

```sh
rm -f .github/workflows/deliver.yaml
```
