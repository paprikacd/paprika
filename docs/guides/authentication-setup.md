# Authentication and RBAC Setup Guide

This step-by-step setup guide walks through configuring production authentication and authorization on Paprika: OIDC (Google, Okta, Entra ID, or Dex) for browser and CLI sign-in, Secret-backed signing keys and HttpOnly refresh cookies, least-privilege RBAC rules (including global Insights permissions), and optional GitHub Actions OIDC token exchange.

![Signal Line security architecture diagram showing a human operator identity passing through a split-channel airlock separating read-only telemetry from explicit-approval cluster mutations](../images/auth-rbac-split-mcp.png)

<Important title="Authentication fails closed by default">
Authentication is disabled on fresh installs (`auth.enabled: false`). The moment you enable `auth.enabled: true`, Paprika uses a deny-all default: authentication alone never grants read or write permissions until matching `auth.rbac` rules (and any active `AppProject` roles) explicitly allow the action.
</Important>

## Step 1: Create Kubernetes Secrets for signing and OIDC credentials

Never store signing keys or OIDC client secrets inline in `values.yaml` or Git. Helm will fail rendering if `auth.oidc.clientSecret` is non-empty.

Create two Kubernetes Secrets in your Paprika release namespace (for example `paprika-system`):

```sh
# 1. Generate a 32-byte random signing key for Paprika auth tokens and encrypted HttpOnly session cookies
kubectl create secret generic paprika-auth-signing \
  -n paprika-system \
  --from-literal=token-secret="$(openssl rand -hex 32)"

# 2. Store your OIDC confidential client secret (omit if using a public OIDC client)
kubectl create secret generic paprika-oidc \
  -n paprika-system \
  --from-literal=client-secret="${OIDC_CLIENT_SECRET}"
```

## Step 2: Register redirect URIs in your OIDC provider

Register **both** the HTTPS console callback and the exact fixed CLI loopback callback with your identity provider (Google Cloud OAuth, Okta, Auth0, Keycloak, or Dex):

| Flow | Required Redirect URI | Notes |
| --- | --- | --- |
| **Web console browser login** | `https://paprika.example.com/auth/callback` | Must match `auth.oidc.redirectURL` exactly |
| **Paprika CLI (`paprika login`)** | `http://127.0.0.1:17632/callback` | Exact IPv4 loopback, fixed port `17632`, HTTP, no trailing slash (do not substitute `localhost`) |

## Step 3: Configure Helm values (`values.yaml`)

Wire OIDC, the Secret-backed `PAPRIKA_AUTH_TOKEN_SECRET`, and least-privilege RBAC rules together:

```yaml
deploymentMode: split

auth:
  enabled: true
  basic:
    enabled: false
  oidc:
    enabled: true
    issuerURL: https://accounts.google.com
    clientID: "your-oidc-client-id"
    existingSecretName: paprika-oidc
    existingSecretKey: client-secret
    redirectURL: https://paprika.example.com/auth/callback
  rbac:
    # Platform admins: full access across namespaces, Insights, and everyone's connected MCP agents
    - subjects: ["group:platform-admins"]
      actions: ["admin"]
      resources: ["*"]
      namespaces: ["*"]

    # Service engineers: read & deploy in their namespace
    - subjects: ["group:checkout-team"]
      actions: ["write"]
      resources: ["applications", "releases", "stages", "pipelines", "rollouts"]
      namespaces: ["prod-checkout", "staging-checkout"]
      projects: ["checkout"]

    # Insights access: Insights is global and MUST use namespaces: ["*"]
    - subjects: ["group:checkout-team"]
      actions: ["write"]
      resources: ["insights"]
      namespaces: ["*"]

    # Read-only observers across all namespaces
    - subjects: ["group:sre-readonly"]
      actions: ["read"]
      resources: ["applications", "releases", "stages", "pipelines", "templates", "artifacts", "rollouts", "insights"]
      namespaces: ["*"]

apiServer:
  extraEnv:
    - name: PAPRIKA_AUTH_TOKEN_SECRET
      valueFrom:
        secretKeyRef:
          name: paprika-auth-signing
          key: token-secret
```

<Warning title="Insights RBAC rules require global namespace scope">
Because Paprika Insights dashboards and saved queries span namespaces and providers globally, any `auth.rbac` rule granting `insights` access **must** specify `namespaces: ["*"]`. Scoping an `insights` rule to a single namespace will deny dashboard access.
</Warning>

### RBAC rule reference

- **Actions:** `read` (`List*`/`Get*` RPCs), `write` (implies `read`), `admin` (implies all actions, including managing all users' connected MCP agents when granted across `namespaces: ["*"]` and all projects).
- **Subjects:** Exact user/email principal, `group:<claim-value>`, or `*` (any authenticated user).
- **AppProject intersection:** When both global `auth.rbac` and `AppProject` roles are active, Paprika intersects them—**both** must allow the operation.
- **Hidden-project safety:** Fleet summaries (`GetSystemStatus`) filter projects by caller `read` permission before computing totals so unauthorized namespaces never leak counts or names.

## Step 4: Render, upgrade, and verify sign-in

Always render and lint your Helm values before upgrading a live cluster:

```sh
helm lint charts/chart/ -f prod-values.yaml
helm template paprika charts/chart/ -f prod-values.yaml >/dev/null
```

After upgrading, verify all three paths:

<Steps>
<Step title="Verify browser OIDC sign-in and session renewal">
Open `https://paprika.example.com/`, complete OIDC PKCE sign-in, and confirm your dashboard loads. When `PAPRIKA_AUTH_TOKEN_SECRET` is set, Paprika issues a 7-day HttpOnly, AES-GCM encrypted refresh cookie scoped to `/auth` and coordinates cross-tab renewal via Web Locks without exposing refresh tokens to browser JavaScript. See [Console Sessions](console-sessions.md).
</Step>
<Step title="Verify CLI PKCE sign-in">
Run:
```sh
paprika config init --server https://paprika.example.com
paprika login
paprika status
```
Confirm `paprika status` reports your authenticated identity and server version. When your ID token expires, re-run `paprika login`.
</Step>
<Step title="Verify least-privilege denial">
Sign in with a read-only account and confirm a write action (such as syncing an Application or approving a gate) returns `PermissionDenied`, while unauthorized namespaces remain invisible.
</Step>
</Steps>

## Optional: HTTP Basic auth (local dev or break-glass)

For local development or emergency break-glass access, you can enable bcrypt-hashed HTTP Basic credentials alongside or instead of OIDC (`PAPRIKA_AUTH_TOKEN_SECRET` is required for browser Basic login):

```yaml
auth:
  enabled: true
  basic:
    enabled: true
    username: admin
    passwordHash: "$2a$12$..." # generated via htpasswd -nbBC 12 "" "..." | tr -d ':\n'
```

## Optional: GitHub Actions OIDC token exchange

To grant GitHub Actions workflows short-lived Kubernetes service-account tokens without storing static kubeconfigs in repository secrets, configure `githubActionsTokenExchange` in `values.yaml`. The API server exposes `/auth/github-actions/token`, validates GitHub's OIDC JWT claims, and mints a short-lived Kubernetes token scoped to the configured workflow subject.

## Troubleshooting common auth setup errors

| Error / Symptom | Root cause & fix |
| --- | --- |
| `helm template` fails on `auth.oidc.clientSecret` | Inline secrets are rejected; move the secret into a Kubernetes Secret and set `existingSecretName` + `existingSecretKey`. |
| OIDC provider rejects `paprika login` | Register the exact callback `http://127.0.0.1:17632/callback` (HTTP, IPv4, port `17632`, no trailing slash). |
| Login succeeds, but dashboards return `PermissionDenied` | Add an `auth.rbac` rule for `resources: ["insights"]` with `namespaces: ["*"]`. |
| Browser asks to sign in again after reload | Verify `PAPRIKA_AUTH_TOKEN_SECRET` is mounted on `api-server` and HTTPS is terminating cleanly for the `Secure` HttpOnly `/auth` cookie. |

## Related guides

- [Authentication and Authorization Reference](auth.md)
- [Console Sessions and Refresh Credentials](console-sessions.md)
- [MCP Server and AI Agent Guide](mcp-guide.md)
- [Securing AI Agents on Kubernetes (Blog)](/paprika/blog/kubernetes-mcp-security-split-audience-oauth-rbac/)
