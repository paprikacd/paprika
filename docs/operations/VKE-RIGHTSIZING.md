# VKE rightsizing evidence runbook

This runbook is Phase A only: capture and review evidence. The profiler is a
read-only operator tool. It does not change workloads, nodes, cloud resources,
or source configuration, and a completed report is not authorization to make a
change.

## Hard safety boundary

The operator identity may use only Kubernetes discovery plus these read calls:

- `get` the `kube-system` Namespace to obtain the stable cluster UID;
- `list` Pods and Nodes from the core API;
- `list` Deployments, StatefulSets, DaemonSets, and ReplicaSets from `apps/v1`;
- `list` Jobs and CronJobs from `batch/v1`;
- `list` PodMetrics from `metrics.k8s.io/v1beta1`.

The identity does not need access to Secrets, ConfigMap contents, logs, exec,
port-forwarding, or mutation verbs. Do not grant `create`, `update`, `patch`,
or `delete`. Stop if Metrics API discovery or any whole-list request fails; a
partial response is not evidence.

During Phase A, explicitly prohibited actions include:

- workload writes, rollouts, evictions, scaling, or resource edits;
- node cordon, drain, taint, label, pool, or capacity changes;
- Terraform plan application or state changes;
- Vultr/VKE API writes or cluster/node-pool changes;
- applying, patching, or committing generated recommendations.

## 1. Verify the OIDC context and read-only access

Use an OIDC kubeconfig stored as a private regular file. Confirm the exact
context name before profiling, then check `auth can-i` for every `get`/`list`
operation above and Metrics API discovery. A context mismatch, symlinked
kubeconfig, missing Metrics API, or denied list is a stop condition.

Kubeconfig exec credentials are rejected by default. For the reviewed int128
kubelogin configuration only, `--allow-oidc-exec` explicitly authorizes the
profiler to resolve and verify the local `kubectl-oidc_login` executable. The
profiler gives client-go a private mode-`0500` copy of its own internal
credential runner, not the helper path. On every authentication invocation,
that runner revalidates the reviewed helper's path, ownership, mode, inode,
SHA-256, and allowlisted arguments; copies the exact descriptor-opened helper
bytes into a fresh private mode-`0500` location; and executes only that copy.
The profiler rejects auth-provider
plugins, arbitrary exec commands, unknown kubelogin flags, environment
injection, non-loopback listeners, insecure issuers, unsafe token-cache paths,
and untrusted executable paths. This opt-in does not authorize any Kubernetes
write. Because the upstream exec-plugin interface passes arguments to a local
process, an OIDC client secret stored in kubeconfig arguments may be visible to
other processes running as the same operating-system user. Use a dedicated
operator account and follow the credential issuer's rotation policy.

The internal runner applies an effective 120-second deadline even when the
reviewed kubeconfig's `authentication-timeout-sec` is higher (values above 900
or zero are rejected). It accepts at most 1 MiB of helper stdout and 64 KiB of
helper stderr, validates stdout as one v1 or v1beta1 `ExecCredential`, never
forwards helper stderr, and reports only a fixed error on failure. Warm the
reviewed helper's private token cache during the operator preflight and stop if
interactive login or token refresh cannot finish inside this bound; a 24-hour
collection must not depend on an open browser or a long-running login prompt.

Prefer an exact reviewed helper copy over PATH lookup. Every parent directory
of both the selected path and executable must be owned by the current user or
root and must not be group/world writable. The private helper itself must be a
regular executable owned by the current user or root and must not be
group/world writable. A default Homebrew hierarchy that is group-writable is
rejected even when the binary itself has safe permissions. Record and verify a
reviewed upstream SHA-256 before and after making the private mode-`0500` copy:

```sh
OIDC_HELPER_SOURCE=/reviewed/path/to/kubectl-oidc_login
OIDC_HELPER_DIR=/private/operator/bin
OIDC_HELPER_PATH="$OIDC_HELPER_DIR/kubectl-oidc_login"
EXPECTED_OIDC_HELPER_SHA256=reviewed-lowercase-sha256
mkdir -m 0700 "$OIDC_HELPER_DIR"
printf '%s  %s\n' "$EXPECTED_OIDC_HELPER_SHA256" "$OIDC_HELPER_SOURCE" | shasum -a 256 -c -
install -m 0500 "$OIDC_HELPER_SOURCE" "$OIDC_HELPER_PATH"
printf '%s  %s\n' "$EXPECTED_OIDC_HELPER_SHA256" "$OIDC_HELPER_PATH" | shasum -a 256 -c -
```

`--oidc-helper` is valid only together with `--allow-oidc-exec`. It bypasses
PATH lookup and selects only that validated, clean, absolute, non-symlink path;
the internal runner still executes a fresh private same-byte copy rather than
the selected pathname.

Example placeholders below must be replaced deliberately; never paste bearer
tokens or kubeconfig contents into a terminal transcript:

```sh
KUBECONFIG_PATH=/private/path/to/oidc.kubeconfig
CONTEXT_NAME=reviewed-oidc-context
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" config current-context
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i get namespaces/kube-system
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list pods --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list nodes
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list deployments.apps --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list statefulsets.apps --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list daemonsets.apps --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list replicasets.apps --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list jobs.batch --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list cronjobs.batch --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" auth can-i list pods.metrics.k8s.io --all-namespaces
kubectl --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT_NAME" get --raw /apis/metrics.k8s.io/v1beta1
```

Every authorization answer must be `yes`, and Metrics discovery must return an
`APIResourceList`. Do not broaden RBAC to get past a failed check without a
separate access review.

## 2. Capture and reconcile inventory

Choose new, explicit paths beneath a private operator-controlled directory.
The profiler rejects traversal, symlink destinations, and existing outputs.

```sh
mkdir -m 0700 -p artifacts/vke-profile
./bin/vke-profiler inventory \
  --kubeconfig "$KUBECONFIG_PATH" \
  --context "$CONTEXT_NAME" \
  --allow-oidc-exec \
  --oidc-helper "$OIDC_HELPER_PATH" \
  --output artifacts/vke-profile/inventory.md
```

Review every exact namespace/controller/container/type key, including scaled-
zero templates, init containers, restartable sidecars, Jobs, CronJobs, and
standalone Pods. Record ownership, placement, risk, and limit policy in a
reviewed YAML policy. Then require an exact live-to-policy comparison:

```sh
./bin/vke-profiler inventory \
  --kubeconfig "$KUBECONFIG_PATH" \
  --context "$CONTEXT_NAME" \
  --allow-oidc-exec \
  --oidc-helper "$OIDC_HELPER_PATH" \
  --policy config/vkeprofile/reviewed.yaml \
  --output artifacts/vke-profile/policy-review.md
```

Any missing, stale, duplicate, or unmatched key is a stop condition. A
committed Markdown sizing matrix can be checked separately with
`--compare-matrix`; it is also an exact-key comparison.

## 3. Collect the inclusive 24-hour window

Keep the collection in an observable terminal. The production minimum remains
24 hours at five-minute cadence, yielding 289 inclusive slots:

```sh
./bin/vke-profiler collect \
  --kubeconfig "$KUBECONFIG_PATH" \
  --context "$CONTEXT_NAME" \
  --allow-oidc-exec \
  --oidc-helper "$OIDC_HELPER_PATH" \
  --output artifacts/vke-profile/evidence.ndjson \
  --interval 5m \
  --duration 24h
```

The evidence file is mode `0600`. Collection stops nonzero on any API/list
failure and never persists a warning-only substitute or partial JSON line.
After the cause is understood, resume only the same validated file:

```sh
./bin/vke-profiler collect \
  --kubeconfig "$KUBECONFIG_PATH" \
  --context "$CONTEXT_NAME" \
  --allow-oidc-exec \
  --oidc-helper "$OIDC_HELPER_PATH" \
  --output artifacts/vke-profile/evidence.ndjson \
  --interval 5m \
  --duration 24h \
  --resume
```

Resume cannot extend the original persisted deadline or change the cluster,
scope, schema, interval, or cadence.

## 4. Validate evidence

During an actively growing collection, `--allow-incomplete` reports status but
does not waive permission, schema, header, duplicate, or integrity failures:

```sh
./bin/vke-profiler validate \
  --input artifacts/vke-profile/evidence.ndjson \
  --policy config/vkeprofile/reviewed.yaml \
  --allow-incomplete \
  --output json
```

After the deadline, omit `--allow-incomplete` and require `status=complete`,
289/289 samples, no duplicates, exact inclusive UTC bounds, the expected
cluster UID and interval, acceptable per-container coverage, and recorded raw
evidence and policy SHA-256 values.

## 5. Generate the report

```sh
./bin/vke-profiler report \
  --input artifacts/vke-profile/evidence.ndjson \
  --policy config/vkeprofile/reviewed.yaml \
  --window latest-complete-24h \
  --output artifacts/vke-profile/report.md
```

The newest cohort is authoritative. An incomplete newest cohort blocks report
generation even if an older cohort was complete. Review warning codes,
coverage, recommendation blocks, and the Phase A scheduler-fit stop with a
second operator.

## 6. Export the Cloud Guardian evidence document

After a second operator has reviewed the report, export the same complete
cohort into Cloud Guardian's machine-readable V1 contract. The provider values
must come from the current Cloud Guardian/Vultr inventory; `--source-pool` is
the Kubernetes node-pool label observed by the profiler, while `--pool-id` is
the opaque Vultr node-pool ID. Never put a Vultr API key or account email in
this command or document.

```sh
./bin/vke-profiler export \
  --input artifacts/vke-profile/evidence.ndjson \
  --policy config/vkeprofile/reviewed.yaml \
  --window latest-complete-24h \
  --connector-account-key VULTR_ACCOUNT_KEY \
  --cluster-id VULTR_CLUSTER_ID \
  --source-pool core \
  --pool-id VULTR_NODE_POOL_ID \
  --plan-id VULTR_PLAN_ID \
  --target-node-count 2 \
  --provider-min-node-count 1 \
  --provider-max-node-count 100 \
  --output artifacts/vke-profile/cloudguardian-vke-sizing-v1.json
```

Add `--pool-auto-scaler` only when the live pool reports autoscaling enabled;
Cloud Guardian will retain the evidence but block the manual resize workflow.
The exporter accepts only the newest exact 289-sample cohort, derives a
deterministic fit-proven survivor set, replaces node names with opaque SHA-256
keys, reconciles scheduler-effective requests, and fails closed when a hard
scheduling constraint cannot be represented by Cloud Guardian V1. It writes
one private regular JSON file atomically and never calls Kubernetes or Vultr.

Upload this JSON through the Cloud Guardian UI or CLI. Do not upload or scrape
the Markdown report. Cloud Guardian independently decodes, canonicalizes,
hashes, analyzes, rechecks live provider state, and exposes the resulting
bounded detail through its VKE MCP list/view tools.

## 7. Approval gate and evidence retention

Stop here. Do not turn the report into workload, node, Terraform, or Vultr
writes. Any Phase B change needs a separately reviewed plan, explicit human
approval, rollback criteria, and fresh pre-change health evidence.

Raw NDJSON is sensitive operational evidence even though the schema excludes
tokens, Secret values, raw Pod UIDs, and arbitrary Kubernetes payloads. Retain
it in the private evidence directory until the designated approver explicitly
authorizes cleanup of the exact file. There is no profiler cleanup command.
After approval, verify the exact path and remove only that approved raw-evidence
file using the operator's normal recoverable retention procedure; keep the
reviewed report and its recorded hashes according to the audit policy.
