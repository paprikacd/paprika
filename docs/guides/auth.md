# Authentication and authorization

Paprika can protect the API server and dashboard with HTTP Basic credentials,
OIDC bearer tokens, and Paprika-signed bearer tokens. Authentication and
authorization are disabled by default.

![Signal Line security architecture diagram showing a human operator identity passing through a split-channel airlock separating read-only telemetry from explicit-approval cluster mutations](../images/auth-rbac-split-mcp.png)

For browser session renewal and HttpOnly refresh cookies, see [Returning to the Paprika console](console-sessions.md). For connecting AI coding agents via native OAuth 2.1 + PKCE and split-audience MCP (`/mcp` vs. `/observe/mcp`), see [Connect an agent to Paprika](mcp-client-setup.md) and [Connected agents](connected-agents.md).

## Enabling authentication

Set `--auth-enabled=true` on an operator or API-server process and configure at
least one authenticator:

- Basic authentication with `--auth-basic-username` and a bcrypt
  `--auth-basic-password-hash`.
- OIDC with `--auth-oidc-issuer-url` and `--auth-oidc-client-id`.
- A Paprika token-signing key through `PAPRIKA_AUTH_TOKEN_SECRET`; this also
  enables verification of tokens minted by the Basic browser-login endpoint.

Authentication success does not grant authorization by itself. See
[Authorization](#authorization) before enabling auth in production.

## Who may sign in

`auth.allowedSubjects` lists the people who may use this install at all. It is empty
by default, which lets in everyone your identity provider signs in. With a provider
that anyone can join, such as Google, set it, unless the provider's own app already
admits only your people.

```yaml
auth:
  enabled: true
  allowedSubjects:
    - user:sam@example.com
    - group:platform
```

`user:<email>` matches an email that the provider says is verified. `group:<name>`
matches a group in its token, which Google doesn't send. Anything else is compared
with the provider's own subject.

- It holds for the console, the CLI, agents, Observe and the live stream. Sessions,
  tokens and agents that someone already has stop working once the setting is
  deployed.
- Being on the list gives no access by itself. The [rules and roles](#authorization)
  below still decide what someone can do.
- `auth.authorization.owners` are always let in, and so is the `auth.basic` user,
  who has a password of their own.
- An entry that couldn't match, such as an email without `user:`, stops the deploy.
  To get back in after a mistake, fix the setting and deploy again.

Someone who isn't on the list is told so when they sign in. An agent whose owner last
signed in before Paprika kept verified emails asks to be connected again.

## HTTP Basic authentication

### Operator flags

| Flag | Description |
|------|-------------|
| `--auth-enabled` | Enable authentication and authorization. |
| `--auth-basic-username` | Allowed username. |
| `--auth-basic-password` | Plain-text password; deprecated and intended only for local development. |
| `--auth-basic-password-hash` | Bcrypt password hash (recommended). |

Prefer the Helm values `auth.basic.username` and
`auth.basic.passwordHash`. Do not commit the clear-text password.

```yaml
auth:
  enabled: true
  basic:
    enabled: true
    username: admin
    passwordHash: <bcrypt-hash>
```

The CLI can store Basic credentials for use on RPCs:

```sh
paprika config init \
  --server https://paprika.example.com \
  --username admin \
  --password "${PAPRIKA_BASIC_PASSWORD}"

paprika apps list
```

The config file contains the supplied password and is written with mode
`0600`. Use a dedicated, least-privilege account and protect the workstation.

## OIDC

### Provider redirect URIs

Register every callback used by the deployment with the OIDC provider. The CLI
callback is fixed and must be registered exactly as follows:

```text
http://127.0.0.1:17632/callback
```

Do not substitute `localhost`, change the port, add a trailing slash, or use
HTTPS. The loopback listener is bound only for the duration of `paprika login`.

If the dashboard also offers browser login, register its HTTPS callback (for
example `https://paprika.example.com/auth/callback`) and configure that value
as `auth.oidc.redirectURL`. Paprika permits either the configured dashboard
callback or the fixed CLI callback during the code exchange.

### Referencing the client secret from Helm

For a confidential OIDC client, create a Kubernetes Secret in the Paprika
release namespace. The key name is configurable; this example uses
`client-secret`:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: paprika-oidc
  namespace: paprika-system
type: Opaque
stringData:
  client-secret: <oidc-client-secret>
```

Reference the Secret from the chart:

```yaml
auth:
  enabled: true
  oidc:
    enabled: true
    issuerURL: https://issuer.example.com
    clientID: paprika
    existingSecretName: paprika-oidc
    existingSecretKey: client-secret
    redirectURL: https://paprika.example.com/auth/callback
```

`existingSecretName` and `existingSecretKey` must either both be set or both be
empty. Leave both empty for an OIDC public client. For a confidential client,
the chart reads the key through a Secret-backed environment variable and does
not render the client secret into container arguments.

### Breaking migration from inline `clientSecret`

Inline `auth.oidc.clientSecret` is no longer supported. Any nonempty value now
causes Helm rendering to fail, even when auth or an authenticated workload is
disabled. This fail-closed behavior prevents an old values file from silently
putting a secret into rendered values or process arguments.

Migrate before upgrading:

1. Create or update the Kubernetes Secret in the Helm release namespace.
2. Remove `auth.oidc.clientSecret` from every values file and `--set` argument.
3. Set both `auth.oidc.existingSecretName` and
   `auth.oidc.existingSecretKey`.
4. Render or lint the chart and confirm no
   `--auth-oidc-client-secret` argument is present.

When running the binary without Helm, pass the client secret through
`PAPRIKA_OIDC_CLIENT_SECRET`; avoid the command-line secret flag because
process arguments may be visible to other users on the host.

### CLI browser login

Configure the Paprika server and start the flow:

```sh
paprika config init --server https://paprika.example.com
paprika login
```

Or override the stored server for this login:

```sh
paprika --server https://paprika.example.com login
```

Paprika opens the provider authorization page with PKCE, accepts a
state-matched callback on the fixed loopback URI, exchanges the code through
the Paprika API, and stores the validated ID token and its expiry in
`~/.paprika/config.yaml`. The PKCE verifier remains in memory. If the browser
cannot be launched, the CLI prints the provider URL for manual use.

CLI sessions are not refreshed automatically. After the ID token expires, the
API returns `Unauthenticated`; run `paprika login` again. The `paprika status`
command turns this response into explicit relogin guidance.

For non-browser automation, a bearer token can still be supplied explicitly:

```sh
paprika --token "${PAPRIKA_TOKEN}" apps list
```

## Authorization

Each API method declares the permission it needs in
`internal/api/auth/permissions.go`, with the action and resource your rules are
matched against. Most `List*` and `Get*` RPCs are `read` and most others are
`write`. `write` permission implies `read`, and `admin` implies every action.
Resources include `applications`, `pipelines`, `releases`, `stages`,
`templates`, `artifacts`, and `rollouts`. `agents` is the access people have
given to MCP clients: everyone manages their own, and `admin` on `agents` in
every namespace and project manages everyone's. See
[Connected agents](connected-agents.md#for-administrators).

Global Helm RBAC rules match authenticated subjects, actions, resources,
namespaces, and optional projects:

```yaml
auth:
  enabled: true
  rbac:
    - subjects: ["group:operators"]
      actions: ["read"]
      resources: ["applications", "releases"]
      namespaces: ["production"]
      projects: ["payments"]
```

Subjects may be exact principal subjects, `group:<claim-value>`, or `*` for any
authenticated principal. Wildcards are also accepted for resources,
namespaces, and projects. An empty project list means that the rule is not
restricted by project.

Paprika also evaluates roles on `AppProject` objects when a Kubernetes reader
is available. When global RBAC and AppProject authorization are both active,
their results are intersected: every authorizer must allow the operation. If
no authorizer can be constructed, Paprika fails closed with a deny-all
authorizer. There is no implicit allow-all mode when authentication is enabled.

Fleet queries, including `GetSystemStatus`, defer project-set authorization to
the handler. The handler obtains the real project candidates from one snapshot,
filters them by `read` access to `applications`, and only then computes names,
counts, health/sync buckets, and attention rows. Unauthorized applications do
not influence aggregates. A principal with an empty authorized project set
receives a successful empty result rather than learning that hidden projects
exist.

### Roles

Instead of actions and resources, an entry can give one of five ready-made
roles, for a whole project or for some applications in it:

| Role | Can |
|---|---|
| `viewer` | See status, history, logs, dashboards and manifests |
| `deployer` | Also sync, restart, scale, run workflows, control rollouts and roll back |
| `approver` | View, and approve or reject gates |
| `maintainer` | All of the above, and change applications and pipelines, skip steps and override breakers |
| `owner` | Also delete applications and manage access |

```yaml
apiVersion: core.paprika.io/v1alpha1
kind: AppProject
metadata:
  name: checkout
  namespace: production
spec:
  roles:
    - name: team
      role: deployer
      subjects: ["group:checkout", "user:sam@example.com"]
    - name: payments-leads
      role: approver
      applications: ["payments-*"]
      subjects: ["group:payments-leads"]
```

`user:<email>` matches a sign-in whose provider says the email is verified (the
standard `email_verified` claim). It works for roles only, not for `actions`.
In `auth.rbac`, `role` also accepts `admin`, for everything in the install, and
needs `subjects` and `namespaces`.

**Roles decide access only once you switch them on.** `auth.authorization.mode`
says how far they count:

| Mode | What decides |
|---|---|
| `legacy` (default) | `actions`, as above. Roles do nothing |
| `report` | `actions` still decide. Each allowed call that roles would refuse is logged and counted |
| `enforce` | Roles decide |

```yaml
auth:
  authorization:
    mode: report
    owners: ["group:platform"]
    agentRole: deployer
```

To move over:

1. Set `owners` and `mode: report`, and deploy. Nobody's access changes.
2. Give people roles, in each project's `AppProject` or in `auth.rbac` for the whole
   install. Leave the old `actions` in place, since they decide until step 5.
3. Ask a few people to run `paprika access list`, and `paprika access check` on an
   application they work on. Your access in the console shows the same.
4. Wait until [the report](#what-the-report-shows) holds nothing you didn't expect. A
   week usually covers the jobs that run rarely.
5. Set `mode: enforce` and deploy.

Setting the mode back needs no other change.

`owners` are always admins. They come from this setting only, never from the
cluster, so there is always a way back in. `enforce` doesn't start without them.

#### What the report shows

**What roles would refuse**, which owners of the install open from **Your access**
in the console, lists who did what, on which applications, which role it needs, how
often and when last. It names people and their emails, so nobody else can open it,
whatever today's rules allow them.

The chart gives the list a ConfigMap, `<release>-access-report`, that the API server
and the Observe gateway save to every minute, so a deploy doesn't clear it. It keeps
the newest 500 entries, each for 30 days after it last happened. Leaving `report`
deletes it. Without the chart, set `PAPRIKA_AUTH_REPORT_CONFIGMAP` and
`PAPRIKA_AUTH_REPORT_NAMESPACE`, or the list starts again with each server.

Each refusal-to-be is also logged once an hour as `Roles would refuse this call`,
and is counted in `paprika.authz.report.refusals`. An agent
connected before the report was available shows no verified email until its owner
signs in again and the agent renews.

#### What changes under `enforce`

- Without a role someone sees and does nothing, in the `default` project too.
- An entry that has only `actions` gives the nearest role: `read` is `viewer`,
  `write` is `maintainer` and `admin` is `owner`. An entry for everyone (`*`) gives
  `viewer` at most, as in the `default` projects that Paprika creates. To give
  everyone more, set its `role`.
- `auth.rbac` entries without a role still limit what project roles give. They
  give nothing themselves, so people who rely on one need a role, in a project or
  in `auth.rbac`. Observability providers and their metrics, logs and traces take
  a role in `auth.rbac`, because they belong to no project.
- A role for some applications shows only those, in lists, counts, the live stream
  and the console's actions.
- Something that belongs to no known project, such as a node event, is shown to
  people with a role in every project of its namespace, or on the whole install
  when it has no namespace.
- Dashboards need `viewer` to see and `admin` to change.
- An application can deploy AppProjects only when its own project has
  `managesAccess: true`.

#### What people see

**Your access** in the console's sidebar, and `paprika access list`, list someone's
own roles and where they count. Under `report` they list what someone would have.
Under `enforce`, an action on an application that they have no role for stays in
place, switched off, and says why. A refused call says the same to the console, the
CLI and agents:

> You're a Viewer on application prod/web. Rolling back a release needs Deployer.
> Ask sam@example.com or the group checkout-leads.

It names up to three owners, from the project first and then from
`auth.authorization.owners`, and only to someone who has a role there. Clients
can read the parts from the `paprika.v1.AccessRefusal` error detail, and ask
`GetMyAccess` before they offer an action. A script can ask with
[`paprika access check`](../cli.md#paprika-access), whose exit code is the answer.

#### Agents

An agent can do what its person can, up to `agentRole`: `viewer`, `deployer` (the
default), `approver` or `maintainer`. It can never manage access. Changing
dashboards needs its own consent, so there the person's own access decides. The
scope and the confirmation of destructive tools stay as they are.

The audit log names the agent next to the person. It also records changes that
were refused.

## Mixed authentication

Basic, OIDC, and Paprika-signed bearer authenticators can be enabled together.
Paprika tries the configured authenticators until one succeeds, then applies
the same authorization policy to the resulting principal.

## Troubleshooting

| Symptom | Cause or next action |
|---------|----------------------|
| `Unauthenticated` | Credentials are missing, malformed, invalid, or expired. For a CLI OIDC session, rerun `paprika login`. |
| `PermissionDenied` | Authentication succeeded, but RBAC or the AppProject role does not allow the action. |
| CLI callback URI unavailable | Another process owns `127.0.0.1:17632`; stop it and retry. |
| Provider rejects the CLI callback | Register exactly `http://127.0.0.1:17632/callback`. |
| Helm rejects `auth.oidc.clientSecret` | Create a Kubernetes Secret and use `existingSecretName` plus `existingSecretKey`. |
| Helm rejects a partial Secret reference | Set both Secret reference fields, or clear both for a public client. |

For direct Connect requests, see the [API reference](../api.md). For command
output and flags, see the [CLI guide](../cli.md).

## Isolated read-only instances

A dedicated demo or tenant instance can set `apiServer.namespaceScope` to its
sample namespace. This passes `--api-namespace` to both the standalone API and
observability gateway. Their controller-runtime reads default to that namespace,
explicit foreign-namespace reads fail, and the API informer cache and gateway
provider discovery are restricted to it. Empty retains the existing scope.

The namespace-only API does not warm the cluster-scoped `Policy` informer.
An explicit Policy read still reaches Kubernetes and preserves its real RBAC
denial; an unavailable policy set is never treated as an empty successful
result. The default cluster-wide API continues caching Policies normally.
Check the main API listener as well as the separate probe port: a healthy
probe alone does not establish that initial informer synchronization finished.

This is additional isolation, not a replacement for Kubernetes RBAC. Use a
separate namespace-restricted service account, signing secret, and ordinary
service account login. The controller-manager and typed Kubernetes clients are
not scoped by this setting; disable the manager for a fixture-only read instance
and deny cluster-wide/foreign-namespace access in Kubernetes. Grant the reviewer
only normal read permissions in the sample namespace and request only
`paprika:read` or `paprika:observe` in native consent. Never reuse the production
OIDC client, signing key, cloud credentials, provider secrets or fleet data.

A query-only observability instance should disable automatic provider discovery
and provider status probing, registering only a synthetic mock provider. Use a
durable MCP client registry in the sample namespace for both MCP surfaces.
Validate real login, discovery, a sample read and denied foreign-namespace access
through each exposed endpoint before supplying its credentials for review.

### Resuming MCP consent after sign-in

Both MCP surfaces ask on one page, `/mcp/consent/?rid=...`; Observe's requests
arrive there from `/observe/consent` with `surface=observe` added. The page saves
that address, which names only an opaque pending request, before sending an
unauthenticated browser to sign in. Starting
Google sign-in from that page must preserve the saved destination. The return
path is stored in the current tab's session storage, alongside its PKCE state,
so another tab's login or dashboard redirect cannot replace or consume it. Both the
OIDC callback and basic-login success consume it once through the same
same-origin path validator. An already signed-in visitor to the login page
also resumes it; React effect replay must not consume it twice.

`/observe/consent` is a Go handler that only redirects, not a Next static page:
do not append a slash to it. `/mcp/consent/` and dashboard pages retain the static
export's trailing-slash convention. Authentication routes, external
URLs, protocol-relative URLs and backslash variants are never return targets.
This navigation fix does not change OAuth scopes, PKCE, token validation or
server-side pending-request expiry. Expired requests must be restarted from
the original MCP client, not reconstructed or automatically approved.

Deploy this change with the full image build (which rebuilds the embedded UI),
not the Go-only fast build against older checked-in static assets. Verify a
logged-out Observe connect through sign-in back to consent, then a bounded
read after explicit approval. Local UI tests do not establish live OAuth or
cluster rollout success.
