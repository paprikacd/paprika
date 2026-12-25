# Application Authorization Design

**Date:** 2026-12-25
**Status:** Proposed. Step 1 (the permission list) and `report` from step 2 are implemented. Nothing here is switched on by default.

## 1. Overview

Paprika answers "who can do what on this application" with ready-made roles. An owner gives a role to a person, a group, a CI job or an agent, for a whole project or for named applications. The server checks the same role on every way in: console, CLI, streams, agent tools and plain HTTP.

It extends what exists. `AppProject.spec.roles` stays the place where access is given, and `auth.rbac` stays the install-wide setting. There is no second policy store and no policy language.

## 2. Goals and non-goals

### Goals

- One named permission for every API method, agent tool and HTTP route, with a test that fails when one is missing.
- Five roles that cover ordinary teams without writing rules.
- Access for one application, not only a whole project.
- Rules that can name a verified email.
- An agent never has more than its person, and can have less.
- A refusal says what was refused, which role is needed and who can give it.
- An existing install behaves the same until its owner switches this on.

### Non-goals

- Sign-in for the applications that Paprika deploys.
- Deny rules. Access only adds up, as in Kubernetes RBAC, so the answer never depends on rule order.
- Replacing Kubernetes RBAC. Anyone who can edit AppProjects in the cluster stays above this model.
- A terminal. The permission name `applications.exec` is reserved and no role holds it.

## 3. Roles

| Can | Viewer | Deployer | Approver | Maintainer | Owner |
|---|---|---|---|---|---|
| See status, history, logs, dashboards and manifests (secret values stay hidden) | yes | yes | yes | yes | yes |
| Sync, retry, restart, scale | | yes | | yes | yes |
| Promote, hold, resume, abort, roll back | | yes | | yes | yes |
| Approve or reject gates and environment promotions | | | yes | yes | yes |
| Create and change the application, pipelines, patches and drift rules; skip a step; override a breaker | | | | yes | yes |
| Delete, and give or remove access | | | | | yes |

Deployer and Approver are separate so that a team can require two people. Someone who needs both gets both, or Maintainer.

An install admin is an owner of every project. Only an install admin manages clusters, observability providers, install-wide dashboards and other people's agents.

## 4. Giving access

```yaml
apiVersion: core.paprika.io/v1alpha1
kind: AppProject
metadata:
  name: checkout
  namespace: prod
spec:
  roles:
    - name: team
      role: deployer                # new: one of the five roles
      subjects: ["group:checkout-team", "user:sam@example.com"]
    - name: payments-approvers
      role: approver
      applications: ["payments-*"]  # new: limits the grant to these applications
      subjects: ["group:payments-leads"]
```

- `role` and `applications` are new and optional. `actions` keeps its meaning until enforcement, and after it only in an entry without a `role`.
- No `applications` list means the whole project, including applications added later.
- Access is not written on the Application. Its manifest is often changed by the people it would limit. The application's page shows who has access and where each grant comes from.

### Subjects

| Subject | Matches |
|---|---|
| `user:<email>` | A sign-in whose provider says the email is verified. Compared without case |
| `group:<name>` | The provider's group claim |
| `ci:github:<owner>/<repo>` with an optional `:environment:<name>` or `:ref:<ref>` | A CI job that exchanged its own identity token for a short Paprika token |
| exact subject, `serviceaccount:<ns>:<name>`, `*` | As today |

### Install-wide roles

`auth.rbac` entries accept `role` in the same way, with `namespaces` and `projects` as the scope. Entries that use `actions` stay an outer limit on project roles, as they are today:

```text
allowed = install role grants it
       or (old install rules allow it, or there are none) and (a project role grants it)
```

Old entries never widen when enforcement starts. Project role entries that use `actions` map to the nearest role: read to Viewer, write to Maintainer, admin to Owner.

## 5. Agents

An agent acts for a person. What it may do is the smallest of three things:

1. what the person may do on that application,
2. what the person approved for the agent (look, or look and change),
3. the install's ceiling for agents, `auth.authorization.agentRole`.

The ceiling is Deployer by default. So an agent can sync or roll back when its person can, and can't approve a gate, change an application's definition or give access. An install can lower the ceiling to Viewer, or raise it as far as Maintainer. An agent never manages access.

The in-process call from an agent tool carries the agent's client name and scope beside the person, so checks and records can tell them apart. The two-step confirmation for destructive tools stays.

## 6. Refusals

- Application the person can't see: "not found", the same as one that doesn't exist.
- Application they can see: permission denied, with details the console, the CLI and agents all read: the permission, the role that gives it, the caller's roles, and up to three owners.

> You're a Viewer on checkout. Rolling back needs Deployer. Ask Sam Lee or the group checkout-leads.

The console asks what the caller may do in one call (`GetMyAccess`). It keeps an unavailable action visible and disabled, with that sentence, and hides only pages that would be empty. The server's check is the one that counts.

## 7. Records

- Every decision that refuses, and every change that is allowed, is an audit event with the person, the agent if there was one, the permission, the application and the grant that allowed it.
- A gate records the person who approved it.
- A change of access records who, for whom, the role, the scope and the state before, as an audit event and as a Kubernetes event on the project.

## 8. Safety

- **Way back in.** `auth.authorization.owners` in the chart lists subjects who are always install admins. It is read from the server's own settings, never from the cluster, and the console can't change it. The chart and the server refuse `enforce` when the list is empty.
- **Last owner.** A project can't lose its last owner through Paprika.
- **No raising yourself.** Someone can give only roles they hold themselves on that scope.
- **Freshness.** Project roles come from the watched cache. A removed grant stops new calls within seconds, and open streams at their next re-check.

## 9. Switching on

`auth.authorization.mode`:

| Mode | What decides | What else happens |
|---|---|---|
| `legacy` (default) | Today's checks | Nothing |
| `report` | Today's checks | The new model runs beside them. Each call it would refuse is logged, counted and listed for admins |
| `enforce` | The new model | Refusals as in section 6 |

Moving over: set `owners`, switch to `report`, give roles, wait until the list of would-be refusals holds nothing unexpected, then switch to `enforce`. Setting the mode back takes effect at the next rollout and needs no data change.

A grant with `role` has no effect in `legacy`, so roles can be prepared first.

## 10. Comparison

| | Argo CD | Kubernetes RBAC | Paprika |
|---|---|---|---|
| Rules | Policy lines with allow and deny | Verbs on resources, only adds | Five roles, only adds |
| Per application | Yes, by project/name pattern | By object name; no patterns | Yes, by name or pattern in the project |
| Where given | One ConfigMap and project roles | Bindings | Project, or install settings |
| Everyone's default | `policy.default`; a deny can't take it away | None | None under `enforce` |
| Separate approval of a gate | No gate role | n/a | Approver |

From Argo CD: application patterns, project-held roles, and keeping "deploy something other than the source" apart from sync (Maintainer here). From Kubernetes: additive rules, no granting what you don't hold, and asking the server what you may do.

Two alternatives were set aside. A policy language such as Casbin or OPA is more flexible, but few owners can read it and a mistake is hard to see. Free-form permission lists per role can be added later on the same permission names if five roles prove too few.

## 11. Delivery

Each step is a pull request that is useful alone and changes nobody's access in `legacy`.

1. **Permission list.** Each API method, agent tool and HTTP route declares a permission. Today's read, write and resource are derived from it, and a golden test proves they are unchanged. A new method without a permission fails the build.
2. **Roles and `report`.** The two new fields, email subjects, the evaluator, `report` and owners.
3. **Every way in, and `enforce`.** The same evaluator decides everywhere. Agent identity and ceiling. Records.
4. **Console.** `GetMyAccess`, disabled actions with a reason, an Access tab on applications and projects, the report list for admins.
5. **CLI and docs.** `paprika access check`, `paprika access list`, the setup and move-over guides.
6. **CI identity.** The `ci:` subject. Exchange a GitHub Actions identity token for a ten-minute Paprika token.

## 12. Tests

- Table test: every permission against every role, written out in full.
- Coverage: generated descriptors against the permission list; agent tool registry against it; HTTP routes against it.
- For each handler that acts on an application: the caller's role on that application decides.
- `legacy` golden test over all methods; `report` never changes an answer.
- Property test: `enforce` never allows what old rules refuse, unless an entry with `role` grants it.
