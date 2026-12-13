# Debugging Stuck Kubernetes Rollouts: A Systematic Checklist

When a Kubernetes rollout stalls past `progressDeadlineSeconds`, classify the root cause across four distinct layers in under five minutes: **scheduling capacity**, **image/secret access**, **container startup/probes**, or **disruption/quota constraints**.

## Five-Step Diagnostic Sequence

```sh
# 1. Check Deployment conditions (ProgressDeadlineExceeded, ReplicaFailure)
kubectl describe deployment/<name> -n <ns>

# 2. Identify the new ReplicaSet and its exact failure event
kubectl get rs -n <ns> -l app=<name> --sort-by=.metadata.creationTimestamp

# 3. Inspect Pending or CrashLooping pods
kubectl get pods -n <ns> -l app=<name> -o wide
kubectl describe pod/<pod> -n <ns>

# 4. Read previous crash logs before the container restarts again
kubectl logs pod/<pod> -n <ns> --previous --tail=100

# 5. Check PodDisruptionBudgets and ResourceQuotas blocking surge pods
kubectl get pdb,resourcequota -n <ns>
```

## Common Root Causes and Exact Fixes

| Symptom | Root Cause | Immediate Recovery |
| --- | --- | --- |
| `0/N nodes are available: Insufficient cpu/memory` | `maxSurge` exceeds cluster allocatable capacity or node taints | Lower surge/requests or scale node pool; check with [Capacity Calculator](/paprika/tools/) |
| `ImagePullBackOff` / `ErrImagePull` | Wrong digest, private registry `imagePullSecret` missing, or rate limit | Verify exact `@sha256:` digest and namespace-scoped pull Secret |
| `CrashLoopBackOff` / `OOMKilled` (exit 137) | Missing env/Secret, bad config, or memory limit too low | Inspect `--previous` logs; compare memory usage against `limits.memory` |
| Old pods never terminate (`maxUnavailable: 0` + strict PDB) | `PDB.minAvailable` equals `replicas` while new pod cannot become Ready | Fix failing readiness probe on candidate pod or roll back |
| `ProgressDeadlineExceeded` with pods `Running` (0/1 Ready) | `readinessProbe` path/port mismatch or slow startup without `startupProbe` | Add `startupProbe` or fix probe target port |

## What Readiness Alone Does Not Explain

Even when pods turn `1/1 Ready`, a rollout can still be degraded by silent 5xx errors or high latency. Pair rollout troubleshooting with [Kubernetes Release Dashboards](/paprika/blog/kubernetes-release-dashboard/) and [How to Roll Back a Failed Deployment](/paprika/blog/rollback-failed-kubernetes-deployment/).
