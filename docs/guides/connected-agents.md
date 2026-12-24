# Connected agents

When you approve an agent, such as Claude Code, Codex or ChatGPT, it can use
Paprika as you, within the permissions you allowed. **Connected agents** in the
console lists every agent you have let in and lets you end any of them.

Open it from **Access** in the console's sidebar, or go to `/dashboard/agents/`.

## What the list tells you

Each agent is a branch with a stop for each permission: filled is allowed, hollow
is not. Choose an agent to see the rest.

| Field | Meaning |
|---|---|
| Name | What the agent calls itself. Paprika does not check it. |
| Permissions | What you allowed: see or change your fleet, read your signals, make dashboards. |
| Let in | The day you approved it. Access from before Paprika kept the date says so. |
| Last renewed | When the agent last renewed its access. An agent in use renews about once a day, so this can be up to a day behind its last use. |
| Runs out | When its access ends by itself if it does not renew. This is 30 days after the last renewal by default. |
| Goes back to | Where your browser was sent after you approved it: a website, or the computer the agent runs on. |
| Signed up as | The ID the agent registered with. |

Any program can call itself “Claude Code”. If you are not sure about an entry,
go by when you let it in and where it goes back to. End it if you do not
recognize those. You can always connect a real one again.

The list covers both agent endpoints: `/mcp` for your fleet and `/observe/mcp`
for your signals. An agent connected to both has two entries. Where one address
covers both (`mcp.includeSignals`), one entry shows what it may do with each.

## End an agent's access

1. Choose the agent, then **End its access**.
2. Read what happens next, then choose **End it**.

From then on the agent can't renew, and connecting it again asks for approval.

**What the agent already holds keeps working until it expires, up to 24 hours
later.** The page shows the latest time. Paprika does not check each call against
the list, so ending access is not an instant stop. If an agent that can change
your fleet worries you, stop the agent itself as well.

To give an agent more or fewer permissions, connect it again from the agent.

## How long an agent stays connected

An agent keeps its access by renewing it, and three things decide whether it can:

- **It is used.** Access that is not renewed for 30 days ends by itself.
- **You still sign in.** Renewal needs you to have signed in to Paprika in the
  last 7 days. Using the console counts. If it has been longer, the agent is told
  that a sign-in is needed. Sign in to Paprika, then reconnect or retry the
  agent.
- **You still have access.** Each renewal uses the groups you had at your latest
  sign-in. When your groups change, your agents follow at their next renewal
  after you sign in, and what they hold until then expires within 24 hours.

## For administrators

### Manage everyone's agents

Someone with `admin` on `agents` in every namespace and project can switch the
page to **Everyone's**, which shows whose each agent is, and can end any of them:

```yaml
auth:
  rbac:
    - subjects: ["group:platform-admins"]
      actions: ["admin"]
      resources: ["agents"]
      namespaces: ["*"]
```

A rule that already gives `admin` on resources `["*"]` in namespaces `["*"]`
includes this. An administrator of one namespace or project manages only their
own agents.

When someone leaves, end their agents here. Removing them from your identity
provider also stops their agents, at the latest 7 days after their last sign-in
plus the 24 hours that an agent may still hold.

### Audit

Every attempt to end access writes an audit event: action `delete` on resource
`agent_access`, with who asked, whose access it was, the client, the endpoint and
the latest time the agent can still work.

### Settings

| Helm value | Flag | Default | Controls |
|---|---|---|---|
| `mcp.accessTokenTTL` | `--mcp-access-token-ttl` | `24h` | How long an agent can work after its access is ended. |
| `mcp.refreshTokenTTL` | `--mcp-refresh-token-ttl` | `720h` | How long unused access lasts. |
| `mcp.signInMaxAge` | `--mcp-sign-in-max-age` | `168h` | How recently a person must have signed in for their agents to renew. |

A longer `signInMaxAge` keeps the agents of people who rarely open Paprika
connected, and also takes longer to notice someone who has left.

### Where sign-ins are kept

Paprika records each person's groups when they sign in, when their console
session renews, and when they approve an agent or open Connected agents. When
either endpoint [persists its sessions](mcp-client-setup.md#persist-oauth-sessions-across-restarts),
the chart keeps these records in an encrypted Secret,
`<release>-mcp-identities`, that both endpoints read. Back it up with the session
Secrets.

Without that Secret, each endpoint keeps its own record. The Observe endpoint
then learns about a person only when they approve an agent there or open Connected
agents. The [standalone Observe add-on](observability-addon.md) works this way.
Its users can open Connected agents once a week, or you can raise
`signInMaxAge`.

### Upgrading

Agents that are already connected stay connected and appear in the list at once,
without an approval date. At their next renewal they start following their
person's groups. Where Paprika has not seen that person sign in yet, the agent
keeps its present access and the 7 days start then.

Going back to an earlier release keeps agents connected too. Ended access stays
ended.

## The API

Both calls take your console session. An agent's own token is refused, so an
agent can neither list nor end access.

```text
GET    /mcp/agents                  your agents
GET    /mcp/agents?everyone=true    everyone's, for an administrator
DELETE /mcp/agents/{id}             end one; answers with accessUntil
```

Use `/observe/agents` for the Observe endpoint. Someone else's agent answers
`404`, the same as one that does not exist.
