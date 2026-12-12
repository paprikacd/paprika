# Check an Agent37 workspace before enabling compute

Use this check for [provider discovery](https://github.com/paprikacd/paprika/issues/279).
It reads the workspace behind one API key. It makes no guest calls and cannot
create, wake or delete an instance. A successful inventory check establishes
read access only. Keep the production [Sandbox adapter](https://github.com/paprikacd/paprika/issues/282)
disabled until it can enforce the [Sandbox contract](../architecture/sandbox-api-adr.md).

## Reproduce the check

Run the offline tests without a key. For the next two commands, supply
`AGENT37_API_KEY` from the workspace secret store in the invoking environment.
Never put the key in an argument, workload, trace or receipt.

```sh
go test -race ./hack/agent37-inspect
go run ./hack/agent37-inspect
go run ./hack/agent37-inspect -usage-days 7
```

The first query counts listed and running instances. The second also returns
daily compute costs in USD millionths and awake minutes over the previous seven
complete UTC days. Both meters are decimal strings. Use 1–90 days. Zero skips
the usage request. A zero meter reading requires an explicit zero in the
response. A missing day or field fails the check. No partial report is emitted.

The report covers the **whole workspace**, including spending on instances that
have since been deleted. It cannot establish a price for a worker or a charge
for a Sandbox. Keep it separate from [Fleet → Compute](compute-console.md#compare-providers).
The tool sends authenticated GETs to the fixed control origin, rejects redirects,
caps each response at 8 MiB and omits identifiers, metadata and API error bodies.
Protect the resulting totals as billing data.

## Capability matrix

Reviewed against Agent37's API reference on 12 December 2026. The operation column
describes the published interface. The last column states what Paprika can rely on.
Control calls use the workspace bearer token on `https://api.agent37.com`.

| Capability | Documented operation | Paprika evidence and limits |
| --- | --- | --- |
| Inventory and inspection | [List](https://www.agent37.com/docs/agents-api/instances/list) with `GET /v1/instances` and [inspect](https://www.agent37.com/docs/agents-api/instances/get) with `GET /v1/instances/{id}` | The Go check validates list shape, unique IDs and reported status. The hosted acceptance harness also checks identity and running state. A match by name alone cannot establish ownership. |
| Create and recover | [Create](https://www.agent37.com/docs/agents-api/instances/create) with `POST /v1/instances`, type `vm` and an explicit template, region and resource shape | The existing VM test checks a unique ownership marker. For production, persist the key and immutable request before dispatch. A workspace can replay an identical request with `Idempotency-Key` for 24 hours. A changed body conflicts. Failure or deletion frees the key. Reconcile by UID before a retry, especially after expiry or a lost reply. Never replay a create during deletion. |
| Cleanup | [Delete](https://www.agent37.com/docs/agents-api/instances/delete) with `DELETE /v1/instances/{id}` | The hosted test verifies ownership first, then absence by inspection and inventory. A repeated delete can return 404. An inconclusive read must leave cleanup pending. |
| Command execution | [Exec](https://www.agent37.com/docs/agents-api/exec) via `POST https://sandbox.agent37.app/v1/instances/{id}/exec` with `X-Agent37-Key` | The test checks exit status and output truncation. A shell command can wake a VM. This interface alone cannot prove fenced argv dispatch or exactly-once execution. Preserve an unknown outcome when a response is lost. |
| File access | [Files](https://www.agent37.com/docs/agents-api/files) via `/v1/files` and `/v1/files/content` on an agent-enabled instance | Template dependent. Do not assume support on a plain Ubuntu VM or expose a workspace key to a guest. Bounded artifact collection and path confinement still need tests. |
| Snapshots | [Snapshot](https://www.agent37.com/docs/agents-api/instances/snapshot) via `POST /v1/instances/{id}/snapshot` | A disk copy can retain data and credentials. No cross-tenant reuse or warm pool is enabled. A VM image must restore to a compatible VM. |
| Network | [Network policy](https://www.agent37.com/docs/agents-api/instance-network) is configurable at creation and by instance PATCH | Default public egress, deny-all and allow lists are documented. Outbound policy does not close ingress. Reject restricted placement until the adapter can verify the full policy before running user code. |
| Capacity and quota | [Create failures](https://www.agent37.com/docs/agents-api/instances/create#capacity-and-limit-errors) distinguish wallet rejection (402), workspace memory limits (409) and regional exhaustion (503) | Match the provider reason as well as the HTTP status. A 409 can also indicate a mismatched idempotency key. These limits cannot enforce Paprika project quotas. |
| Usage and costs | [Workspace usage](https://www.agent37.com/docs/agents-api/billing#read-workspace-usage) via `GET /v1/usage?from=YYYY-MM-DD&to=YYYY-MM-DD` | The optional Go query uses daily compute meters only. Model and tool spend are separate. Even an instance filter leaves daily totals workspace-wide. Per-Sandbox accounting needs the verified instance binding and billing interval. |

## Evidence boundary

The [2 December hosted test](local-sandbox.md#run-the-same-test-on-agent37)
exercised the UI, Connect and MCP inside one test VM. The separate
[worker receipt](https://github.com/paprikacd/paprika/blob/master/hack/agent37-node/receipt-2026-12-02.json)
records removal of the hosted worker. Neither proves a production controller
can provision and recover one VM per Sandbox. The [offline Go tests](https://github.com/paprikacd/paprika/blob/master/hack/agent37-inspect/main_test.go)
use simulated HTTP responses and no credentials. Rerun the live read check
with the intended workspace before authorizing hosted work. The existing
hosted acceptance workflow creates a metered VM and is a separate test.
