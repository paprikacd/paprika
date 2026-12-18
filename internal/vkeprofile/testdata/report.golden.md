# VKE sizing evidence

Cluster UID: cluster\-uid\-safe

Interval: 5m0s

UTC inclusive bounds: 2026-08-01T00:00:00Z to 2026-08-02T00:00:00Z

Samples: 288/289 (observed/expected)

Minimum per-container coverage: CPU 0/289; memory 0/289

Raw evidence SHA-256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef

Policy SHA-256: ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff

## Workload sizing matrix

| namespace | controller | container/type | replicas | owner repo/path | resource class | placement class | risk/rationale | current request/limit | P95 CPU | P99 memory | peak memory | coverage/window | template/cohort | restarts/OOM | proposed request/limit | action | short-lived/fit concurrency | confidence | blocked reasons |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| prod | CronJob/nightly | job/regular | 0/0 | https://github.com/acme/repo/deploy/workload.yaml | stateless | selective\_shared | medium: reviewed | request n/a / n/a; limit n/a / n/a | n/a | n/a | n/a | CPU 0/289, memory 0/289; 2026\-08\-01T00:00:00Z to 2026\-08\-02T00:00:00Z | sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb; desired=0 | restarts=0; reasons=none | CPU n/a/n/a; memory n/a/n/a | CPU=blocked; memory=blocked | true/1 | CPU=none; memory=none | short\_lived\_workload |
| prod | Deployment/api | main/regular | 2/2 | https://github.com/acme/repo/deploy/workload.yaml | stateless | selective\_shared | medium: review &lt;script&gt;\nline\|two \*\_ \[link\]\(bad\) | request 250m / 256Mi; limit 500m / 512Mi | 40m | 96Mi | 110Mi | CPU 288/289, memory 287/289; 2026\-08\-01T00:00:00Z to 2026\-08\-02T00:00:00Z | sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef; desired=2 | restarts=1; reasons=OOMKilled, hostile\|reason | CPU 250m/500m; memory 128Mi/192Mi | CPU=recommend; memory=recommend | false/n\-a | CPU=high; memory=high | none |
| prod | Deployment/scaled\-zero | proxy/restartable\_init | 0/0 | https://github.com/acme/repo/deploy/workload.yaml | stateless | selective\_shared | medium: reviewed | request 50m / 64Mi; limit n/a / n/a | n/a | n/a | n/a | CPU 0/289, memory 0/289; 2026\-08\-01T00:00:00Z to 2026\-08\-02T00:00:00Z | sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa; desired=0 | restarts=0; reasons=none | CPU n/a/n/a; memory n/a/n/a | CPU=blocked; memory=blocked | false/n\-a | CPU=none; memory=none | insufficient\_cpu\_coverage, insufficient\_memory\_coverage |
| prod | Deployment/scaled\-zero | setup/init | 0/0 | https://github.com/acme/repo/deploy/workload.yaml | stateless | selective\_shared | medium: reviewed | request 25m / 32Mi; limit n/a / n/a | n/a | n/a | n/a | CPU 0/289, memory 0/289; 2026\-08\-01T00:00:00Z to 2026\-08\-02T00:00:00Z | sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa; desired=0 | restarts=0; reasons=none | CPU n/a/n/a; memory n/a/n/a | CPU=blocked; memory=blocked | false/n\-a | CPU=none; memory=none | insufficient\_cpu\_coverage, insufficient\_memory\_coverage |
| prod | Deployment/scaled\-zero | worker/regular | 0/0 | https://github.com/acme/repo/deploy/workload.yaml | stateless | selective\_shared | medium: reviewed | request 250m / 256Mi; limit 500m / 512Mi | n/a | n/a | n/a | CPU 0/289, memory 0/289; 2026\-08\-01T00:00:00Z to 2026\-08\-02T00:00:00Z | sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa; desired=0 | restarts=0; reasons=none | CPU n/a/n/a; memory n/a/n/a | CPU=blocked; memory=blocked | false/n\-a | CPU=none; memory=none | insufficient\_cpu\_coverage, insufficient\_memory\_coverage |
| prod | Job/one\-off | job/regular | 0/0 | https://github.com/acme/repo/deploy/workload.yaml | stateless | selective\_shared | medium: reviewed | request n/a / n/a; limit n/a / n/a | n/a | n/a | n/a | CPU 0/289, memory 0/289; 2026\-08\-01T00:00:00Z to 2026\-08\-02T00:00:00Z | sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc; desired=0 | restarts=0; reasons=none | CPU n/a/n/a; memory n/a/n/a | CPU=blocked; memory=blocked | true/1 | CPU=none; memory=none | short\_lived\_workload |

## Controller-template inventory

Includes scaled-zero Deployments and Job/CronJob templates without Pods.

| namespace | controller | desired/ready | container/type | current declaration | pod-level request | overhead | template digest | scheduling | short-lived |
|---|---|---:|---|---|---|---|---|---|---|
| prod | CronJob/nightly | 0/0 | job/regular | request n/a / n/a; limit n/a / n/a | n/a / n/a | n/a / n/a | sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb | search\-toleration=false; distinct\-host=false; persistent\-volume=false | true |
| prod | Deployment/api | 2/2 | main/regular | request 250m / 256Mi; limit 500m / 512Mi | 0m / 0Mi | 5m / 8Mi | sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef | search\-toleration=false; distinct\-host=false; persistent\-volume=false | false |
| prod | Deployment/scaled\-zero | 0/0 | proxy/restartable\_init | request 50m / 64Mi; limit n/a / n/a | n/a / n/a | n/a / n/a | sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa | search\-toleration=false; distinct\-host=false; persistent\-volume=false | false |
| prod | Deployment/scaled\-zero | 0/0 | setup/init | request 25m / 32Mi; limit n/a / n/a | n/a / n/a | n/a / n/a | sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa | search\-toleration=false; distinct\-host=false; persistent\-volume=false | false |
| prod | Deployment/scaled\-zero | 0/0 | worker/regular | request 250m / 256Mi; limit 500m / 512Mi | n/a / n/a | n/a / n/a | sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa | search\-toleration=false; distinct\-host=false; persistent\-volume=false | false |
| prod | Job/one\-off | 0/0 | job/regular | request n/a / n/a; limit n/a / n/a | n/a / n/a | n/a / n/a | sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc | search\-toleration=false; distinct\-host=false; persistent\-volume=false | true |

## Actual utilization and effective requests

Actual usage is measured utilization; it is not a request or limit. Effective requested fields are shown separately.

### Per-node ACTUAL usage

| name | pool | ACTUAL CPU P95 | ACTUAL memory P99 | valid/expected | effective requested CPU | effective requested memory |
|---|---|---:|---:|---:|---:|---:|
| node\|a | core\nblue | 12.50% | 25.00% | 288/289 | 750m | 768Mi |

### Per-pool ACTUAL usage

| name | pool | ACTUAL CPU P95 | ACTUAL memory P99 | valid/expected | effective requested CPU | effective requested memory |
|---|---|---:|---:|---:|---:|---:|
| core | core | 20.00% | 30.00% | 288/289 | 1500m | 1536Mi |

## Scheduler fit projection

**Fit status:** blocked

Blocked reasons: insufficient capacity\|core\nretry

### Scenario 1

Surviving core nodes: node\-b, node\|a

Removed core nodes: node\-c

Scenario blocked reasons: anti\-affinity &lt;blocked&gt;

#### Pod scheduler-fit/effective-request table

| namespace | controller | replica | target node | effective request |
|---|---|---:|---|---|
| prod | Deployment/api | 0 | node\|a | 150m / 192Mi |

#### Fit node accounting

| node | pool | allocatable | effective requested | free |
|---|---|---|---|---|
| node\-b | core | 2000m / 4096Mi | 0m / 0Mi | 2000m / 4096Mi |
| node\|a | core | 2000m / 4096Mi | 150m / 192Mi | 1850m / 3904Mi |

## Analysis warnings

owner\_resolution\_incomplete, warning\|hostile
