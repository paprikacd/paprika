# Gateway-only Helm add-on

Use a separate add-on release when the existing Paprika release is newer than
the source chart being reviewed. Upgrading that main release from an older
checkout could remove resources or downgrade controllers. The add-on preserves
the existing main release and has its own Helm history and rollback path.

`hack/render-observability-addon.sh` performs local rendering only. It reads the
existing gateway Deployment, Service, NetworkPolicy and shared Helm helpers from
`charts/chart`, then freezes their rendered bytes into a standalone chart. There
is no second maintained gateway chart. The output contains no RBAC,
ServiceAccount, Secret or CRD; those prerequisites require separate approval.

Prepare a **nonsecret** values file with authentication configuration, an explicit
existing `observabilityGateway.serviceAccountName`, and existing Secret
references in `observabilityGateway.extraEnv`. Never export live secret values
or a whole release's potentially sensitive Helm values into this workflow.
The source gateway's normal authentication prerequisites still apply.

Application authorization is explicit: approved `auth.rbac` rules are passed to
the gateway as nonsecret JSON in `PAPRIKA_AUTH_RBAC_RULES`, without a ConfigMap
dependency. An empty rule list grants no provider access. Scope rules to the
approved subject, `read` action, `observabilityproviders` resource and provider
namespace. Adding or expanding application RBAC requires approval independently
of Kubernetes permissions. A legacy manual `PAPRIKA_AUTH_RBAC_RULES` extraEnv
entry remains supported only when `auth.rbac` is empty; combining both is rejected.

For durable OAuth sessions on a standalone gateway, first install the separate
`charts/mcp-session-store` release in the same namespace. Supply its public
resource URL, the exact gateway service account, and the Secret name rendered
by the add-on (`<addon-release>-observe-mcp-sessions`, subject to Helm's name
length limit). Review its retained Secret and the Role/RoleBinding granting only
`get` and `update` on that Secret. Then set
`observabilityGateway.persistSessions: true` in the add-on's nonsecret values
before rendering it. The add-on still creates no Secret or RBAC itself; keeping
the session store in a separate release prevents later add-on upgrades from
removing those prerequisites. See [MCP session persistence](mcp-client-setup.md#persist-oauth-sessions-across-restarts)
for encryption, backup and first-enablement behavior.

A standalone gateway has no sign-in of its own, so it learns a person's groups
when they approve an agent and when they open Connected agents. See
[Connected agents](connected-agents.md#for-administrators).

Preconfigured OAuth clients are optional for the gateway. For dynamic client
registration only, leave both `mcp.oauth.clientId` and
`mcp.oauth.redirectUris` empty; the renderer omits both static-client arguments,
and startup creates no preconfigured persistent client. Providing just one field
is rejected. Configuring an approved static client requires both fields. Rendering
does not register a client, sign anyone in or approve client access. Native OAuth
sign-in and client registration/access approval remain separate actions.
The gateway reads the shared `mcp.publicURL`, token TTLs and optional OAuth
fields without requiring `mcp.enabled`; that setting controls the independent
fleet MCP surface. The add-on keeps fleet MCP disabled in its isolated render.

```sh
bash hack/render-observability-addon.sh \
  --namespace paprika-system \
  --release paprika-observe \
  --context "$VERIFIED_GKE_CONTEXT" \
  --image "ghcr.io/paprikacd/paprika@sha256:$VERIFIED_IMAGE_DIGEST" \
  --values /path/to/nonsecret-observe-values.yaml \
  --output-dir /path/to/new-observe-render
```

Repeat `--values` for additional nonsecret overlays, in precedence order. The
helper requires a new output directory so earlier evidence is preserved. It
forces unique add-on resource names/selectors, a ClusterIP service, a
NetworkPolicy, and disabled service autodiscovery. It allows only the fixed
gateway listener, connection limits and loopback profiling arguments. It rejects
mutable image references, inline authentication credentials and extra containers.

Public routing is absent even when a supplied values file enables ingress.
Only `--include-route` adds an HTTPRoute, using the source chart's normal Gateway
reference and hostname values. Public routing requires approval of the exact
paths and target; selecting the rendering flag does not grant that approval.
Set `apiServer.ingress.gateway.gatewayRef.sectionName` to the approved HTTPS
listener name when preparing a public route. This restricts attachment to that
listener and preserves an existing HTTP listener's redirect behavior.

Review `manifests.yaml`, `provenance.json` and `chart/Chart.yaml` before installing.
Provenance records the Git commit, whether the source worktree was dirty, hashes
of source templates, input values and the frozen manifests, and the exact image
digest. A dirty render is explicitly identified; the helper does not attest
that an image was built from that commit. Verify the image's build identity
against the tested source commit during deployment preparation.

The helper prints a concrete `helm install` command with `--kube-context`,
`--atomic`, `--wait` and a bounded timeout, but never executes it. At actual
deployment time, run `kubectl config current-context` and compare the result to
the approved context. Keep the explicit `--kube-context` on Helm and `--context`
on every Kubernetes write. Confirm the existing namespace, approved identity,
provider-read permissions and image digest immediately before installation.

The generated chart refuses another release name or namespace. For subsequent
updates, render a new artifact and use the same add-on release with
`helm upgrade --atomic --wait`, retaining both artifacts and its previous Helm
revision. Verify the deployed image digest and rollout readiness. Use
`helm rollback ADDON_RELEASE PREVIOUS_REVISION --kube-context VERIFIED_CONTEXT
--namespace NAMESPACE --wait --timeout 5m` for an upgrade rollback; for a first
installation, `--atomic` removes an unsuccessful add-on installation. These
operations apply only to the separate add-on release.

Offline boundary tests use synthetic values and allow only `helm template`:

```sh
bash hack/test-observability-addon-rendering.sh
```
