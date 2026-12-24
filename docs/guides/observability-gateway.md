# Observability Gateway

The observability gateway is Paprika's MCP surface for querying observability
backends — **logs, metrics, and traces** — through pluggable connectors. It runs
as its own microservice (its own Deployment in split mode, its own `--mode` in
the shared binary) and exposes:

```
https://<paprika-host>/observe/mcp
```

on the same hostname and TLS identity as the console (`/mcp` keeps serving the
fleet surface). Gateway tokens carry the **`paprika-observability`** audience and
the **`paprika:observe`** scope for reads. When Insights is configured, the separate
**`paprika:insights:write`** scope enables saved-query and dashboard authoring,
subject to the user's Insights RBAC permissions. A token minted for the console
or fleet MCP surface is not replayable here and vice versa — even though all
surfaces share the deployment's HMAC token secret.

For request budgets, scope boundaries, repeatable local checks, profiling and live
acceptance, see [validation guidance](observability-validation.md).

## Architecture

```
Claude/Codex → https://paprika.example.com/observe/mcp     (HTTPRoute, /observe)
                     │ h2c
                     ▼
       Deployment/<release>-observability-gateway
                     │  mcp.Server (RoutePrefix /observe, ScopeObserve + optional authoring,
                     │  console resource extensions disabled; /observe/consent
                     │  hands over to the console's consent page)
                     ▼
       internal/observabilitygateway.Backend
                     │  per call: get ObservabilityProvider CR
                     │  (namespace/name) → resolve credentialsSecretRef
                     ▼
       connector.New(type).Query(...)  (stateless; config travels per-request)
                     │
                     ▼
       prometheus / loki / tempo / otlp / pyroscope / opencost / AWS / GCP / vultr / uptime / postgresql
```

- `internal/observabilitygateway/connector` — the connector framework:
  `Connector` interface (`Descriptor` / `ValidateConfig` /
  `Query`), a dup-rejecting `Registry`, signal/state/sentinel vocabulary that
  deliberately parallels `internal/clusterprovider` and `internal/dataprovider`
  (state strings OK/NotConfigured/NotAvailable/Error/Forbidden; sentinels
  `ErrForbidden` / `ErrNotConfigured` / `ErrUnsupported` / `ErrNotAvailable`).
- Connector errors never echo endpoints, credentials, or response bodies into
  tool results — users get fixed sentences, detail goes to the gateway log
  (clusterprovider sanitize discipline).
- Unsupported query shapes return a `StateNotAvailable` result plus an error
  wrapping `ErrUnsupported`; the backend returns the result and logs the error.

## Query backpressure and provider bulkheads

Paprika Observe now admits short bursts through bounded queues instead of
rejecting every query when execution is busy:

- MCP per-principal token buckets (50 requests/s, burst 100) permit up to 8
  queued requests per authenticated user and 64 globally, each waiting at most
  2 seconds. A canceled MCP call does not execute after disconnect.
- The observability backend permits **4 concurrent queries globally** and
  **2 concurrent queries per provider**, with at most 32 global waiters and 8
  per-provider waiters. Admission waits no longer than 5 seconds, while each
  execution retains its 30-second budget and any earlier caller deadline.
  These are the defaults. The `--observability-query-*` flags and the
  `observabilityGateway.capacity` chart values change them, and the gateway
  refuses to start on a combination that cannot work (see below).
- Insights permits **16 concurrent query executions** and up to **64 queued
  requests** waiting at most 2 seconds. `query_dashboard` executes distinct
  saved queries once and propagates the request deadline to providers.
- Overfull queues still return an explicit capacity error (429 / resource
  exhausted); holding a connection indefinitely would consume worker memory,
  create head-of-line blocking and hide provider outages.
- All limits are per process. Multiple replicas do not provide a single global
  cluster-wide queue; shared ordering across pods requires a separate durable
  scheduler, which is not appropriate for synchronous MCP requests.

Query results are returned synchronously. Queuing does not change OAuth scopes,
provider RBAC, saved dashboard versions or query timeout/error semantics.

### End-to-end capacity

A dashboard query passes eight hops between the browser and the provider, and
two edge bounds (E1 and E2) sit in front of them. Each
row gives the hop's default limit, where it is configured, and what a caller
sees when the hop is full. The defaults are the values in code. A changed flag
or chart value replaces them, and the gateway validates the combination at
startup.

| # | Hop | Limit (default) | Configured in | When full, the caller sees | Retry |
|---|---|---|---|---|---|
| E1 | Cloudflare proxy in front of the public hostname (`proxied` record, outside this chart) | Proxy read timeout **125 s** (Cloudflare default, measured between reads). An origin that stays silent past it gets **524** `origin_response_timeout`. An origin 504 is passed through as **504** `origin_gateway_timeout`, so a 504 from that origin does not by itself mean Cloudflare timed out | Cloudflare zone setting | Cloudflare's own error page, 524 at 125 s | Yes, with backoff |
| E2 | Envoy Gateway route request timeout (`timeouts.request` on the HTTPRoute rule, `charts/chart/templates/observability-gateway/httproute.yaml` and `api-server/httproute.yaml`) | `/observe` **50 s** (`observabilityGateway.ingress.requestTimeout`, valid 46 to 119 s). `/api/insights/` **35 s** (`apiServer.ingress.insightsRequestTimeout`, valid 29 to 119 s). The follow-mode log stream `/paprika.v1.PaprikaService/StreamResourceLogs` (Exact) is **no timeout** (`0s`, `apiServer.ingress.logStreamRequestTimeout`, valid `0s` or at least 120 s, at most 5 digits), so Envoy Gateway's 15 s default does not cut a follow. `/` sets no explicit timeout, so every other api-server path gets Envoy Gateway's default of **15 s**. That timer starts only after the client has finished sending its request, so it does not cut an open SatelliteLink stream (see the stream notes). Browser SSE is disabled on the api-server | `observabilityGateway.ingress.requestTimeout`, `apiServer.ingress.insightsRequestTimeout`, `apiServer.ingress.logStreamRequestTimeout` | Envoy answers **504** `upstream request timeout` at the route's limit and resets the upstream stream, which cancels the gateway's tool or query | Yes, with backoff, since the earlier attempt may have used provider time |
| 1 | Browser scheduler (`createQueryScheduler`, `ui/packages/insights/src/query.ts`) | 4 queries in flight per viewer, maximum 16 | Code only | Nothing is sent; further widgets wait in the local queue. A 429 on `/query` frees the slot and re-queues the query after a jittered Retry-After (at most 3 replays and 30 s in total). Queued queries for the same provider wait out that Retry-After too, so they do not reach the refused provider early; other providers keep starting | Automatic, by the scheduler |
| 2 | Browser replay (`capacityRetryDelay`, `ui/packages/insights/src/client.ts`) | A 429 on a read or a conditional write (not `/query`, which the scheduler replays) is replayed up to 3 times, waiting Retry-After seconds. A wait over 10 s is not retried | Code only | After the replays fail the widget shows "Query failed" with a Retry button (`ui/packages/insights/src/charts.tsx`) | Manual |
| 3 | Console API proxy (`insightsProxyRequestHandler`, `internal/api/insights_proxy.go`) | No admission limit. Response-header timeout 25 s (transport) and a 28 s request budget (`insightsProxyRequestHandler`); the header timeout cuts in first if Insights sends no headers. The console's connection cap is `--api-max-conns` (128) | Code; `--api-max-conns` | An unreachable or slow Insights gets **502** "Insights service is unavailable" | Yes, with backoff |
| 4 | Insights admission (`acquireQuery`, `internal/insights/server.go`) | 16 executing, 64 waiting, 2 s wait. The shared catalog has its own pool: 4 phases, 16 waiting, 5 s | `--query-concurrency`, `--query-queue`, `--query-queue-wait`, `--catalog-concurrency`, `--catalog-queue`, `--catalog-queue-wait`, `--dashboard-query-parallelism` (per read); chart `insights.capacity.*` (unset values emit no flag) | `/query`: **429** "too many active queries; retry shortly". Its `Retry-After` is the pool's observed hold time, 1 to 10 s (1 s before any sample). A busy catalog is **429** with the same computed hint. Dashboard queries: a per-signal `rate_limited` error inside a 200 response, not an HTTP 429 (`dashboardProviderError`) | Yes, after Retry-After |
| 5 | Gateway HTTP admission (`observabilityAdmissionPool`, `limitObservabilityProtocolRequestsWith`) | Intake 8 (waiters cover all pool capacity), MCP work 4 (up to 32 waiting, the budget queue), catalog 4 and dashboards 2 (each up to its own size waiting). One deadline of 1 s covers the intake and pool waits | `--observability-http-*` flags; chart `observabilityGateway.capacity.http*` | **429** "observability gateway is at its request limit; retry later", `Retry-After` from the refused pool's observed hold time, 1 to 10 s, `Cache-Control: no-store` | Yes, after Retry-After |
| 6 | Gateway per-subject rate limit for `/observe/mcp` and the REST data routes (`mcpRatePerSecond`, `mcpRateBurst`, `mcpRateQueueWait` in `internal/api/mcp/ratelimit.go`) | 50 requests/s, burst 100 per principal, shared by MCP and the REST data routes. Queue: 8 per principal, 64 in total, each waiting at most 2 s | Code only | **429** "rate limit queue is full; retry shortly", `Retry-After` from the reservation's delay, rounded up, 1 to 10 s | Yes, after Retry-After |
| 7 | Gateway execution budget (`DefaultBudgetConfig`, `executionBudget.begin`, `internal/observabilitygateway/budget.go`) | 4 executing across providers, 2 per provider. Queued: 32 across providers, 8 per provider. The admission cap is 36 (concurrency + queue). Per provider, the budget holds 2 running and 8 waiting, so 36 is reachable only across at least four providers (see below). A waiter holds its place for at most 5 s. Each execution has a 30 s budget that starts when it is admitted | `--observability-query-*` flags; chart `observabilityGateway.capacity.query*` | A full queue and a queue wait that expired while the caller still had budget are both `resource_exhausted` with a `RetryInfo` delay computed from the observed hold time, 1 to 10 s (`internal/capacityhint`, one estimate per budget and per provider, the one-second floor until a sample exists). On REST (`/observe/api/query`) either is **429** `temporarily_unavailable` with that delay as `Retry-After` (`writeDashboardError`). On MCP either is an error result with code `resource_exhausted`, text from `operationalToolErrorText`, and `retryAfterSeconds` carrying the same delay. Insights forwards a gateway `Retry-After` of 1 to 10 seconds as its own **429**, which the browser scheduler replays. Only the caller's own deadline ending the wait, or the 30 s budget used up, is `deadline_exceeded`: **504** on REST, "tool execution timed out" on MCP | 429: yes, after Retry-After. 504: yes, with backoff, since the earlier attempt may have used provider time |
| 8 | Backend connector (`internal/observabilitygateway/connector/…`) | Per-connector client timeouts: Uptime `queryTimeout` 20 s (`connector/uptime`), PostgreSQL connect 5 s (`connector/postgresql`), application RPC connectors 10–20 s. The 30 s budget applies to all of them | Code only | A provider failure is a sanitized error state in the result, or **502** `server_error` on REST. Insights passes a gateway 504 through as 504 without Retry-After (`observeHTTPError`) | Yes, with backoff |

**Which limit refused a 429.** Every gateway 429 carries `X-Paprika-Limit-Scope`:
`edge` (HTTP admission pools), `budget` (the gateway-wide execution slots),
`provider` (one provider's bulkhead), `queue` (the admission queue that bounds
both), `principal` (the per-caller request rate that `/mcp` and the REST routes
share) or `unknown` (a `resource_exhausted` that names no limit). Insights holds
only the widgets of a provider when the scope is `provider`, and every widget on
the board otherwise, including when the header is missing (an older gateway) or
names a value it does not know. A 429 from Insights' own query pool names no scope
and also holds the board.

**What each hop's wait costs.**

- **Edge bounds (E1 and E2).** The `/observe` route allows 50 s. That is above
  the 45 s HTTP write timeout and the gateway's roughly 31 s `query_dashboard`
  ceiling (1 s admission, 2 s rate queue, 28 s client), so the gateway's own
  answer, success or typed error, arrives before Envoy cuts the stream. The
  `/api/insights/` route allows 35 s, above the 28 s Insights budget. Envoy
  Gateway's 15 s default cut a six-read dashboard (about 14.8 s of serial Uptime
  reads) at 15.00 s with a 504 while the gateway was still working. The chart
  rejects a `/observe` timeout under 46 s or over 119 s, and an Insights timeout
  under 29 s or over 119 s, so the route never falls inside the write or budget
  window or past Cloudflare's 125 s.
- **Edge (hops 5 and 6).** The intake and pool waits share one deadline of
  `--observability-http-admission-wait` (1 s by default), measured from the start
  of the handler. A request that is refused there has waited at most that long.
  The MCP rate queue (hop 6) runs after edge admission and adds at most 2 s.
- **Budget (hop 7).** A query waits at most `--observability-query-queue-wait`
  (5 s) for a slot. The 30 s execution budget starts when the query is admitted,
  so after a wait its execution time is still a full 30 s. Over REST the dashboard
  handler applies its 30 s to the whole request, queue wait included. A wait that
  expires while the caller is still within its own deadline answers
  `resource_exhausted` (retry after 1 s), so a busy provider is never reported as
  a timeout; the caller's own deadline keeps `deadline_exceeded`.
- **Per MCP request, worst case:** admission wait + 2 s rate queue + queue wait +
  30 s execution. At defaults that is 38 s. The validator requires the sum to
  stay at or below 40 s, which leaves 5 s to read, serialise and write the
  response before the 45 s HTTP write timeout.
- **Per Insights `/query`, worst case:** the console proxy ends a UI query at
  28 s, whatever the gateway is doing, and its 25 s response-header timeout cuts
  in earlier when Insights has sent no headers. Insights' own write timeout is
  30 s (`cmd/paprika-insights/main.go`), so the proxy's 28 s decides. Inside that
  budget Insights holds a query for at most 2 s at hop 4, and each provider
  connection it opens has a 20 s budget (`observe_mcp.go`).
- **Disconnects.** Once a request's body has been read, a client that leaves
  while the request waits for its pool is noticed at once, because the server
  then watches the connection. A request that is still waiting for an intake
  slot, before its body is read, is noticed only when that wait ends, which is
  at most the admission wait. A body larger than the classification limit is
  read only in part, so the same applies to it. REST POST bodies
  (`/observe/api/query`, `/observe/api/explore`) are read the same way as MCP
  bodies, so a departed client is noticed at the same point for both.

**Timeout chain.** A hop's read timeout must be at least the time the hop below
it may legitimately take, or a read still running downstream is reported as a
timeout upstream. The chain, outermost first:

| Hop | Bound | Source |
|---|---|---|
| Cloudflare to origin | 125 s read (between reads), then 524 (proxied records, Cloudflare default) | `terraform/main.tf` |
| Envoy Gateway, api-server route | `/` 15 s (default, no `timeouts`); `/api/insights` 35 s; `StreamResourceLogs` no request or idle timeout (`0s`) | `charts/chart/templates/api-server/httproute.yaml`; `idleTimeout()` in Envoy Gateway v1.4 `internal/xds/translator/route.go` |
| Envoy Gateway, `/observe` route | 50 s (`observabilityGateway.ingress.requestTimeout`) | `charts/chart/templates/observability-gateway/httproute.yaml` |
| Console Insights proxy | 25 s until response headers, 28 s total | `internal/api/insights_proxy.go` |
| Gateway HTTP server | read 15 s, write 45 s | `cmd/main_observability_gateway.go` |
| Insights dashboard query | 22 s budget; up to `dashboardQueryParallelism` queries at once per read (2 by default) | `internal/insights/dashboard_query.go` |
| Insights `/query` | 22 s budget (`queryBudget`) | `internal/insights/server.go` |
| Insights to gateway, per operation | min(20 s, remaining budget). Response-header wait and client timeout are 20 s too. The bound includes the gateway queue wait | `internal/insights/observability_provider.go`, `internal/insights/observe_mcp.go` |
| Gateway execution | queue wait 5 s, then 30 s budget, started on admission | `internal/observabilitygateway/budget.go` |
| Uptime connector read | 20 s per query, transport response-header wait 10 s | `internal/observabilitygateway/connector/uptime/uptime.go`, `internal/observabilitygateway/connector/uptime/http.go` |

Insights' header wait was 15 s, so a 15 to 20 s read was reported as a timeout
while the gateway was still running it. It now equals the 20 s operation bound,
so a read is cut only by its own budget. Two caveats remain:

- The 20 s Insights bound includes up to 5 s of gateway queue wait, and the
  uptime connector's 20 s starts only once the query is admitted. A read that
  queues first can therefore outlast Insights' bound while the gateway finishes.
- The `/` rule on the api-server route sets no `timeouts`, so Envoy Gateway's
  default 15 s applies to every api-server path except `/api/insights` (35 s, the
  browser widget path, above the 28 s console budget and below Cloudflare's 125 s)
  and `StreamResourceLogs` (`0s`). A new api-server RPC inherits the 15 s limit
  unless it gets a rule of its own.

**Stream notes (which streams have no timeout, and what still bounds them).**

- `StreamResourceLogs` (`follow` true, the log stream the resource detail panel
  uses) has a route rule of `0s` (`logStreamRequestTimeout`). Envoy Gateway v1.4
  turns a `0s` request timeout into route timeout 0 and also sets the route's
  `idle_timeout` to 0 (`idleTimeout()` in `internal/xds/translator/route.go`), so
  nothing at Envoy ends a silent or abandoned follow. The panel aborts its stream
  when the Logs tab closes or the panel unmounts, which closes the request. Bounds
  that still apply: Cloudflare's proxy read timeout (E1, 125 s between reads). Once
  the response has started Cloudflare cannot replace it with a 524, so a silent
  origin can only end the stream there (not verified on a live zone). The browser
  tab also ends it. The stream sends one `LogChunk` per log line and no keepalive,
  so a pod that logs less often than every two minutes may be cut at Cloudflare.
- **Auth: a follow authenticates from its headers before the body is read.** The
  interceptor (`Interceptor` in `internal/api/auth/middleware.go`) is a
  `connect.Interceptor`. For a server stream, `WrapStreamingHandler` runs the same
  authenticators as unary RPCs on the request headers before connect reads the
  request message. Those authenticators read only the `Authorization` header. Neither
  path has a cookie, Origin or CSRF check: the browser-session cookie is set on
  `/auth`, and no Connect authenticator reads it. An unauthenticated or bad-token
  stream gets `unauthenticated`, and its handler never runs. The API listener serves
  HTTP/2 over h2c as well as HTTP/1.1, and over h2c that reply does not wait for the
  request body (`TestStreamAuth_UnauthenticatedReplyDoesNotWaitForBodyOverH2C`).
- **Fail-closed list.** Only procedures in `handlerAuthorizedStreams` reach a
  handler, and today that is `StreamResourceLogs` alone. Any other streaming
  procedure gets `permission_denied` after authentication, until someone adds it to
  the list on purpose once its handler checks the request.
  `TestStreamingProceduresAreListedOrDenied` enumerates the generated streaming
  methods and fails when one is neither listed nor denied. `StreamResourceLogs`
  checks the application's namespace before the lookup, then the application, with
  `read`. `ActionFor` gives that action, and unary `GetResourceLogs` requires the
  same one, so a read-only role can follow the logs. The open then resolves the pod
  through the application's resource tree, with the resolver `GetResourceLogs` uses,
  so a pod outside the tree is `not_found` and its logs are not read. The audit
  interceptor records only mutating unary RPCs, so streams are not in the audit log.
- **Re-check every 5 minutes while a follow is open.** The handler re-authenticates
  the stored request headers and reads the application again on a ticker
  (`defaultFollowRecheckInterval`, 5 minutes). It then re-authorizes the application
  as it is now. The re-check does not re-resolve the pod against the resource tree;
  the pod is resolved once, when the stream opens. The ticker runs whether or not the
  pod writes, so a silent pod is covered. A failed check ends the stream with
  `unauthenticated` (the credential no longer authenticates), `permission_denied`
  (the caller lost read on the application's AppProject, or the AppProject no longer
  exists), `not_found` (the application was deleted or recreated under a new UID), or
  `unavailable` (another read failed; the UI retries that one). With an authorizer
  configured, a follow that arrives without the interceptor's re-authenticator is
  refused at open with `unauthenticated`. A follow therefore ends within one interval
  of any of these:
  - the caller's token expires. An OIDC ID token expires at its `exp` claim, and a
    self-signed token at its TTL. A token cannot be revoked early, because there is
    no revocation list, so expiry is the only way the token stops authenticating.
  - the Basic-auth password hash changes. It is a startup flag
    (`--auth-basic-password-hash`) with no reload, so a change takes an api-server
    restart, and a restart ends every follow.
  - the caller's AppProject role changes so that it no longer grants `read`.
  - the application moves to another AppProject, is deleted, or is recreated.
  The UI reconnects once at once after `unauthenticated`. Before that retry it
  recovers the session against the token the stream opened with. A token the app has
  already replaced is used as is, and a refresh runs only while that token is still
  current, so the new call carries a fresh token. If that refresh fails, the UI
  reconnects with backoff instead. If the session has no token, the follow ends. An
  `unauthenticated` that arrives within 60 seconds of the stream's open, after a
  retry, is final. A later one comes from the re-check, so the UI reconnects once
  more. `permission_denied`, `unimplemented` and `resource_exhausted` are always
  final. `invalid_argument` (a kind with no logs, such as a Service, or an invalid
  name) is final until the follow has shown a log line; after that, the UI
  reconnects. `not_found` is final when it arrives within 60 seconds of the open. The
  open resolves the pod through the resource tree, so that `not_found` means the
  application is gone or the resource is not in its tree. Otherwise it comes from the
  re-check, which means the application was deleted or recreated. The UI then
  reconnects, and that open ends a deleted application, or a resource outside its
  tree, with `not_found` at once. A recreated application streams once its tree lists
  the resource again. If the tree is still empty at that reopen, the `not_found` is
  final, and the user must reopen the tab.
  A reconnect replays the pod log from the start (the handler sets neither
  `TailLines` nor `SinceSeconds` on `PodLogOptions`), so the panel replaces its
  buffer with the replay instead of appending it.
- **Per-caller limit.** Each api-server process holds at most
  `--api-log-stream-limit` open `StreamResourceLogs` calls per principal subject.
  The binary default is 8, the minimum is 1. The chart's `apiServer.logStreamLimit`
  is unset (`null`) by default, which renders no flag, so the binary default
  applies. Setting it renders the flag on the split-mode api-server and on the
  monolith manager, which serves the API in either its Deployment or its sharded
  StatefulSet. Set it only with an image that knows the flag. N replicas allow
  up to N times the limit. The call past the limit on a process ends with
  `resource_exhausted`. A slot frees when that call ends. A follow on a silent pod
  holds its slot until its connection ends or a re-check fails. Envoy's 0s route
  does not end it, and Cloudflare's 125 s read timeout ends it only when the origin
  stays silent that long. There is no idle reaper yet.
  - A subject is the principal's `Subject`. Every Basic-auth caller with the same
    username shares one count, whether the request carries a Basic header or a token
    from basic login, because both have the configured username as their subject.
    Callers who share that login therefore share one limit.
  - Calls without a principal (auth disabled) share one count.
- **HTTP/1.1 replies wait for the request body.** Over HTTP/1.1, `net/http` reads up
  to 256 KiB of an unread request body before it closes the request. So the reply to
  a request whose body has not ended waits until the body ends or the connection
  closes. A declared body over 256 KiB gets its reply at once. This is `net/http`
  behaviour for every HTTP/1.1 request, unary or streaming. The API listener also
  serves h2c, and Envoy reaches the api-server over h2c (the Service declares
  `appProtocol: kubernetes.io/h2c`), so requests through Envoy are not affected.
- `SatelliteLink.Connect` (`/paprika.v1.SatelliteLink/Connect`, bidirectional) has
  no rule of its own and stays on `/`. Envoy's `RouteAction.timeout` (in
  `route_components.proto`) starts only when the client has finished sending its
  request, and a satellite never finishes its request, so the 15 s default does not
  start on an open link, whether or not the satellite sends. A `0s` rule would also
  disable the route's idle timeout (Envoy's default of 5 min when unset), which is
  the only Envoy-side reaper of a dead link, because the hub has no liveness check
  of its own. The satellite sends a report at its heartbeat (`needsReport`, default
  30 s, `--satellite-heartbeat-interval`), well inside that limit. Satellites reach
  the hub through `controlPlaneURL` (`internal/satellite/link.go`), and streaming is
  opt-in (`--satellite-stream-enabled`, off by default). The api-server Service sets
  `appProtocol: kubernetes.io/h2c`, which Envoy Gateway uses for HTTP/2 to the
  backend that bidi streaming needs. The chart has no BackendTrafficPolicy or
  EnvoyProxy. When `controlPlaneURL` goes through a proxy such as Cloudflare (E1),
  that proxy's read timeout also applies, so keep the heartbeat well under 125 s.
- Other streams on this route: none. `PaprikaService` has one server-streaming RPC
  (`StreamResourceLogs`), and `SatelliteLink` has one bidirectional RPC
  (`Connect`); `proto/paprika/insights/v1/checks.proto` defines no service. No gRPC
  reflection or health service is mounted. The observability gateway mux serves MCP,
  OAuth, consent and JSON `/api/*` routes, with no Connect RPC. The satellite report
  at `/api/satellite/report` is a pooled POST. The MCP endpoint is stateless with
  JSON responses.
- Follow-ups, all Go changes and none made here: a heartbeat frame for
  `StreamResourceLogs`, an app-level idle reaper for abandoned follows, and a
  `SatelliteLink` liveness check in the hub.
  Adding a streaming procedure to `handlerAuthorizedStreams` needs a handler that
  checks the request with the classifier's action, and a test for that check.

**What is coupled to what.**

- **Dashboard pool** is `min(2, --observability-query-concurrency)`. It serves
  `query_dashboard` and `render_dashboard`, which run nested data requests, and
  it does not follow the per-provider flag.
- **36 is not one provider's capacity.** The edge admits 36 data requests, but
  the budget holds 2 running and 8 waiting per provider. With one provider, 10
  are admitted and the rest get `resource_exhausted`. The budget holds all 36
  only when load spreads across at least four providers (4 x 10 = 40).
- **Listing shares a bulkhead.** Every Insights Observe query first lists
  providers, under one shared `catalog` bulkhead (2 running and 8 waiting, plus
  a global slot). So 36 simultaneous listings run 10 and refuse 26.
- **Provider listing** (`ListProviders`) runs under the `catalog` pseudo-provider's
  bulkhead, which is sized by the per-provider flag. Setting
  `--observability-query-provider-concurrency=1` therefore also runs listings one
  at a time.
- **Catalog pool** is the work pool's size by default. Each Insights provider
  query makes two REST requests (`observe_rest.go`): the catalog listing,
  `GET /observe/api/providers`, which is a catalog request, and the data call,
  `POST /observe/api/query` or `/observe/api/explore`, which is work. The MCP
  handshake and `list_observability_providers` calls that the Data sources status
  still makes are catalog requests (`isObservabilityCatalogEnvelope`). Keep the
  catalog pool large enough for listings while queries run.
- **Intake** is held only while a request body is read and classified, then
  released before the pool wait. It is not a cap on all in-flight requests. Its
  default is twice the work pool.
- **Work pool and its edge queue.** The work pool may be sized up to query
  concurrency + queue, beyond which the budget would refuse first. Its edge
  waiters equal the budget queue. A request that arrives while 4 are running and
  32 are waiting is refused at once, which is the edge's 37th. Intake's waiters
  cover all pool capacity, so intake does not refuse first. Each request still
  waits at most `--observability-http-admission-wait` (1 s) for a slot. The
  experiment behind this (the Insights-shaped burst) models only this HTTP edge,
  with a fixed 500 ms provider time and no execution budget, so it shows the edge
  admitting 36 queries in time. Real provider times and per-provider limits
  turn part of a burst into 429s, as the listing and per-provider notes above
  describe. With the queue at 0 the work
  pool fails fast, which matches the budget. Catalog and dashboard pools keep
  waiters equal to their size.

**Sizing a board.** Let N be the number of distinct queries on a dashboard,
R the refresh interval in seconds and T the mean provider time per query in
seconds (measure T on your provider). The board asks for about N / R queries per
second. One provider can serve about (provider concurrency) / T of those per
second, which is 2 / T at defaults, and all providers together about 4 / T.
Keep N / R comfortably below the capacity of the providers the board uses. Each
viewer can run 4 queries at once (hop 1), so several viewers multiply the demand
on the shared gateway. Duplicate queries on one dashboard run once
(`query_dashboard` executes distinct saved queries once), so N counts distinct
queries.

**Changing capacity.** Raise the budget first, then the pools, or set pools to 0
and let them follow. The gateway refuses these combinations at startup, naming
the flag to change:

- query concurrency between 1 and 1024; provider concurrency between 1 and query
  concurrency (0 means min(2, concurrency));
- queue between 0 and 65536; provider queue between 0 and the queue. With queue
  0, set the provider queue to 0 too, because its default of 8 would exceed it;
- queue wait above 0 and below the 30 s request timeout;
- admission wait between 0 and 5 s, and no longer than the queue wait;
- admission wait + 2 s + queue wait + 30 s at most 40 s, leaving 5 s before the
  45 s write timeout;
- queue wait and admission wait are either zero or at least 1 ms;
- work pool no larger than query concurrency + queue;
- dashboard pool no larger than query concurrency;
- every pool between 0 and 65536, where 0 follows its rule.

**Units in config files.** Flags, environment variables and the chart use
duration strings such as `5s`. A `--config` file uses the flag names as keys:

```yaml
observability-query-queue-wait: 5s
observability-http-admission-wait: 1s
```

A bare integer such as `5` is read as nanoseconds, so it is refused at startup
(below 1 ms) with a message that suggests a unit. In the chart, `httpAdmissionWait`
accepts `0`, `"0s"` or a unit-bearing string; `0` rejects at once.

The gateway logs the resolved budget and pools at startup, with the source of
each derived value (`Observability gateway capacity`). The chart renders these
values as `--observability-*` arguments on the gateway container
(`charts/chart/templates/observability-gateway/deployment.yaml`).

## The MCP surface

Fifteen provider tools, all read-only and requiring `paprika:observe`:

| Tool | Purpose |
|---|---|
| `list_observability_providers` | List `ObservabilityProvider` CRs (name, type, state) |
| `get_observability_provider` | One provider's descriptor (signals it supplies) |
| `query_logs` | LogQL query (loki/otlp connectors) |
| `query_metrics` | PromQL instant/range query (prometheus/otlp) |
| `query_traces` | TraceQL search or `trace_id` fetch (tempo/otlp) |
| `query_records` | Bounded typed rows from Pyroscope, OpenCost, read-only PostgreSQL, Uptime, or custom application connectors |
| `list_metric_names` | Enumerate a metrics provider's metric names (`prefix`/`limit` filters) |
| `list_metric_series` | Bounded metric series/label sets in a time range; supports approximate cardinality inspection |
| `list_label_names` | Label names — globally or on one `metric` (prometheus/loki/tempo tags) |
| `list_label_values` | One `label`'s values, optionally constrained to a `metric` |
| `get_metric_metadata` | One metric's type/help/unit (prometheus `/api/v1/metadata`) |
| `list_trace_services` | Service names a tempo provider has spans for |
| `list_provider_types` | The provider-type catalog (library view) |
| `describe_provider_type` | One type's config schema + onboarding walkthrough |
| `validate_provider` | Offline syntax validation of prospective provider configuration |

Metric, label and trace-service exploration accepts optional RFC 3339 `start`
and `end` bounds. Series enumeration defaults to the trailing thirty minutes;
explicit windows are limited to 31 days. A bounded series sample is not a
global active-series count. Insights consumes the supported Prometheus/Tempo
tools through this MCP endpoint using the signed-in user's delegated access.

Insights also uses `query_records` for profiling, cost allocation, SQL, and
application record dashboards. Record providers can project numeric columns
through `query_metrics`; inventories do not become historical series unless the
source supplies timestamps. See the
[dashboard examples guide](dashboard-repository-examples.md) and the
[Pyroscope](pyroscope-provider.md), [OpenCost](opencost-provider.md),
[PostgreSQL](postgresql-provider.md), and [Uptime](uptime-provider.md) adapter
contracts.

When Insights is configured, the same MCP endpoint additionally exposes:

| Tool | Required scope | Purpose |
|---|---|---|
| `list_insights_providers` | `paprika:observe` | Discover provider IDs (`providerId`) and `providerRef` (`<ns>/<name>`) mappings used in saved UI documents |
| `get_insights_schema` | `paprika:observe` | Discover canonical `dashboard`, `widget`, `saved_query`, or `plugin` (all 30 built-in plugins) JSON Schema, examples, and rules |
| `list_starters`, `get_starter` | `paprika:observe` | List and inspect first-party starter bundles (`service-overview`, `slo-burn-rate`, `namespace-capacity`, `paprika-control-plane`) |
| `list_application_dashboards` | `paprika:observe` | Find saved dashboards whose `covers` rules match a Kubernetes application (`namespace`, `name`) with resolved variables |
| `list_saved_queries`, `get_saved_query` | `paprika:observe` | Read saved queries and their ETags. `list_saved_queries` takes `q`, which every word must match in a query's name, description, ID, tags, metadata, parameter names or query text |
| `list_dashboards`, `get_dashboard` | `paprika:observe` | Read shared dashboards and their ETags |
| `validate_dashboard` | `paprika:observe` | Dry-run schema/lint checks on a draft document or saved ID; with `execute: true` also runs each distinct widget query once without saving |
| `query_dashboard` | `paprika:observe` | Execute a saved dashboard over a shared `range` (`15m`..`30d`) or `start`/`end` with optional `variables` and `history_points`; returns authoritative `structuredContent` (including deep-linked `dashboard.uiUrl`), a grouped Markdown All-Signals Board, and the interactive `ui://paprika/dashboard` MCP App |
| `render_dashboard` (when renderer configured) | `paprika:observe` | Capture real Insights screenshots and DOM visual checks (`390`/`768`/`1512`/`2560`, `dark`/`light`, `focus_widget`, `checks_only`, plus optional `variables` and `range`/`start`/`end`) |
| `create_saved_query`, `create_dashboard` | `paprika:observe` + `paprika:insights:write` | Create a new shared document without replacing an existing ID |
| `update_saved_query`, `update_dashboard` | `paprika:observe` + `paprika:insights:write` | Update a document using the exact ETag from its latest read |
| `patch_saved_query`, `patch_dashboard` | `paprika:observe` + `paprika:insights:write` | Edit selected fields and dashboard widgets by ID (`widget_edits`), atomically against the current ETag |
| `list_dashboard_revisions`, `get_dashboard_revision` | `paprika:observe` | Read a dashboard's retained revisions, newest first, and the exact document of one |
| `restore_dashboard_revision` | `paprika:observe` + `paprika:insights:write` | Restore a revision as a new revision, against the current ETag |
| `convert_dashboard`, `plan_dashboards` | `paprika:observe` | Convert dashboards between YAML (`rows` shorthand) and JSON, and dry-run diff sources against the server |
| `apply_dashboards`, `release_dashboard` | `paprika:observe` + `paprika:insights:write` | Apply planned as-code dashboard batches with exact ETags (optional managed `source` + `prune`) and release managed ownership locks |

When Insights is configured, the gateway also serves the `ui://paprika/dashboard` MCP App resource (requiring `paprika:observe`) bound to `query_dashboard` so hosts supporting MCP Apps render an interactive multi-signal board directly in chat with live range switching, variable dropdowns, attention filters, and an Open-in-Paprika link.

All document tools also enforce the user's global `insights` read/write RBAC.
The authoring scope grants no fleet operations or provider configuration.
Existing `paprika:observe` tokens remain read-only, including on refresh;
authoring requires a fresh native OAuth grant that explicitly requests the new
scope. An omitted-scope authorization request retains the read-only default.
Create saved queries before dashboards that reference them, and preserve typed
parameters and bindings. A stale update returns a conflict: reread the document
and reconcile the intended edit instead of issuing a wildcard overwrite.

Start authoring with `get_insights_schema` (`kind`: `dashboard`, `widget`,
`saved_query`, or `plugin`). It returns the deployed Insights service's full JSON Schema,
examples and semantic-validation notes. For small changes, prefer
`patch_saved_query` or `patch_dashboard`: nested objects merge, `null` removes a
field, and arrays replace in full. Dashboard widgets use `widget_edits` with
`add`, `update` or `remove` operations addressed by stable widget ID. A batch is
validated and persisted once; any invalid edit or ETag conflict leaves the
document unchanged. See the [targeted authoring contract](../design/insights/targeted-authoring.md).

Each dashboard keeps its last 20 saved revisions. A dashboard write made through
MCP records the agent's `paprika:observe` principal (subject and display name,
never email) and an optional `message` of up to 200 characters, passed to
`create_dashboard`, `update_dashboard` or `patch_dashboard`. A restore is a new
revision: it needs the current ETag, and restoring the content already current
adds nothing. Restore does not bring back saved queries. Any saved query that
changed since the revision is listed in `driftedSavedQueries`, so the result
never looks like a full rollback. A revision that no longer passes the current
rules is refused with its findings and nothing is saved.

The tools use the same persistent Insights service as the UI. Open workspaces
refresh externally saved changes while protecting unsaved local drafts.
Provider credentials and the Insights service token never enter tool responses.
`query_dashboard` resolves the same saved-query bindings as the UI and executes
identical panel queries once. Its structured result contains latest readings,
range summaries, a bounded trace sample, document ETags and explicit
missing/error/truncation states. Under the 130 KiB result cap, optional detail
(breach intervals, breach objects, band series objects and sample detail) can be
omitted; the top-level `omitted` array names what was dropped, in order, and
`widget_ids` narrows the query to get it back. Attention counts, declared bands and
signals are never dropped, so a dashboard whose kept facts still exceed the cap is refused. History is opt-in; service overrides never
modify saved defaults. Data availability is not a service-health verdict.
See the [dashboard query contract](../design/insights/dashboard-query.md) for
limits, examples and interpretation.
See the [Observe plugin](../../plugins/paprika-observe/README.md) for connection
and authoring guidance.

The five exploration tools answer in the backend's own JSON envelope
(`{"status":"success","data":[...]}` for prometheus/loki, `{"tagNames":[...]}`
/ `{"tagValues":[...]}` for tempo) so a caller can explore a backend and then
query what it found without learning a gateway dialect. Exploration is an
optional connector capability (`connector.Explorer`) implemented per provider,
each mapping the generic kinds onto its own native discovery mechanism:

| Provider | metric_names | label_names | label_values | metric_metadata | trace_services |
|---|---|---|---|---|---|
| prometheus | `/api/v1/label/__name__/values` (+ prefix/limit) | global `/api/v1/labels`, or per-metric via `/api/v1/series` union | global or per-metric series union | `/api/v1/metadata` | — |
| loki | — | `/loki/api/v1/labels` | `/loki/api/v1/label/x/values` | — | — |
| tempo | — | `/api/search/tags` | `/api/search/tag/x/values` | — | `service.name` tag values |
| aws-cloudwatch-metrics | `ListMetrics` (optional `namespace` arg; paginated) | dimension-name union from ListMetrics | dimension-value union for a label | — (no metadata API) | — |
| aws-cloudwatch-logs | `DescribeMetricFilters` | — | — | — | — |
| aws-xray | — | — | — | — | `GetServiceGraph` (trailing 30 min) |
| aws-cloudtrail | — | static LookupAttributes catalog | — | — | — |
| gcp-cloudmonitoring | `metricDescriptors.list` (`starts_with` prefix filter) | descriptor `labels[].key` union | — (values not enumerable) | exact descriptor passthrough | — |
| gcp-cloudlogging | `logMetrics.list` | — | — | — | — |
| vultr-monitoring | static catalog (`account_bandwidth`, `instance_bandwidth_in/outgoing_bytes`) | static `instance_id/label/region/status` | live `GET /v2/instances` union | static type/help/unit per catalog metric | — |
| gcp-cloudtrace, otlp, mock* | — → `StateNotAvailable` | — | — | — | — |

\* mock implements every kind from a fixed synthetic catalog (e2e stays
hermetic). A provider type answering `StateNotAvailable` returns a fixed
sentence naming the missing capability — data, not an error. The optional
`namespace` argument is read by the CloudWatch metrics connector only.

Tool args take `provider` as `namespace/name`. `start`/`end` are RFC3339
(default: last 30 minutes); `limit` defaults vary by connector.

OAuth 2.1 + PKCE, RFC 7591 dynamic client registration, and RFC 9728/8414
discovery all work exactly like the fleet MCP surface, under `/observe/*`:

- `GET /.well-known...` — served at `/observe/.well-known/oauth-protected-resource`
  and `/observe/.well-known/oauth-authorization-server` (the 401 challenge's
  `resource_metadata` points there; the host-root well-knowns remain the
  console surface's).
- Consent: browsers are redirected through `/observe/consent` to the console's
  own consent page, `/mcp/consent/?surface=observe`, the same one the fleet
  surface uses. It offers **Look** (`paprika:observe`) and, where authoring is
  configured, **Look and change** (adds `paprika:insights:write`). It always
  starts on Look, also when the agent asks for more.
- One address: with `mcp.includeSignals: true` the API server also offers these
  tools at `/mcp`. It calls the gateway's `/observe/mcp` for each request with a
  30-second credential for the same person and groups, in the gateway's own
  audience, holding only the Observe scopes that agent was given. The gateway
  authorizes, budgets and rate-limits it like any other caller. An agent's own
  token is never passed on.
- Agent access: `GET /observe/agents` lists and `DELETE /observe/agents/{id}`
  ends the access people have given agents here. The console's **Connected
  agents** page uses both. See [Connected agents](connected-agents.md).

## Configuring providers

`ObservabilityProvider` is a namespaced CR (group
`observability.paprika.io`):

```yaml
apiVersion: observability.paprika.io/v1alpha1
kind: ObservabilityProvider
metadata:
  name: prometheus
  namespace: observability
spec:
  type: prometheus                     # prometheus | loki | tempo | otlp | pyroscope | opencost |
                                       # gcp-cloudlogging | gcp-cloudmonitoring | gcp-cloudtrace |
                                       # aws-cloudwatch-logs | aws-cloudwatch-metrics |
                                       # aws-xray | aws-cloudtrail | vultr-monitoring |
                                       # postgresql | uptime | mock
  config:
    endpoint: http://kube-prometheus-stack-prometheus.monitoring:9090
  # credentialsSecretRef:             # optional
  #   name: grafana-cloud-token       # namespace/key optional (default: CR ns, "credentials")
```

<Important title="Secret opt-in label required">
The referenced Secret must carry the label `observability.paprika.io/credentials=true`. Any unlabelled Secret is refused and reported as `NotConfigured`, preventing a provider manifest from reading arbitrary cluster Secrets.
</Important>

- `spec.config` is opaque per-connector JSON, validated at admission by the
  connector itself (webhook `rejectInlineCredentials` refuses literal
  token/password keys anywhere in the document; put credentials in a Secret).
- `spec.credentialsSecretRef` document: nil = no auth; otherwise the secret
  `data[key]` is sent as `Authorization: Bearer <value>`, or HTTP Basic when it
  contains `user:password`.
- The referenced Secret must be labelled
  `observability.paprika.io/credentials=true`. The gateway's service account
  can read far more than provider credentials, and whoever writes a provider
  chooses both the Secret and the endpoint it is sent to, so only Secrets
  opted in by label are ever read; any other reference reports
  `NotConfigured`. `CreateObservabilityProvider` labels the Secret it creates;
  label Secrets you create yourself:
  `kubectl label secret <name> -n <ns> observability.paprika.io/credentials=true`.
- A Secret in another namespace (`credentialsSecretRef.namespace`) is read only
  for a caller authorized for providers in that namespace. The status prober
  acts for no caller, so such a provider reports `NotConfigured` in status
  while authorized queries still work.
- `endpoint` (absolute http(s) URL) is the one universal config key; unknown
  keys fail validation (typo fail-fast). Optional keys:
  - `headers` — map of extra request headers (≤16 entries, ≤4 KiB combined):
    vendor tenancy like Loki/Grafana/Mimir `X-Scope-OrgID`. Operator-declared
    headers win `Authorization` collisions (documented + tested).
  - `insecureSkipTLS` — bool, for self-signed in-cluster backends only (never
    off-cluster; per-config client so verified/unverified TLS sessions never
    share connection pools).
  - `step` — prometheus-only minimum range-query step (Go duration, >0, ≤1h).
    It is a floor, not an override: a requested step finer than it is raised
    to it, and a request with no step uses the shared step policy for the span
    (about 300 points, never finer than 10s, at most 1h) with this as the
    floor. The provider summary publishes it as `minStepSeconds`; it is absent
    when unset.

### Connector specifics

| type | signals | query behavior |
|---|---|---|
| `prometheus` | metrics | PromQL; range (start+end) → `/api/v1/query_range` with computed step, instant otherwise |
| `loki` | logs | LogQL → `/loki/api/v1/query_range`; limit default 100, max 1000 |
| `tempo` | traces | `trace_id` → `/api/traces/<id>`; TraceQL → `/api/search` |
| `otlp` | logs, metrics, traces | Generic OTLP/HTTP retrieval proxy: `GET <endpoint>/v1/{logs,metrics,traces}` with `trace_id`/`start`/`end`/`limit` params when set |
| `pyroscope` | records | Bounded `/pyroscope/render` Flamebearer v1 profile query (`<= 24h`, `max-nodes` 16–4096, 4 MiB cap) decoded into validated `dataframe.Frame` stack rows with sample rate, build ID, symbol status, and truncation; probe = 5m `process_cpu` read. See [Pyroscope provider](pyroscope-provider.md) |
| `opencost` | records | Bounded `/allocation/compute` cost query (`1h`–`168h` window or JSON filter with `aggregate`, `currency`, `controlKey`, `canaryKey`, `includeIdle=true`) decoded into cohort/category `dataframe.Frame` rows keeping idle/unallocated spend separate; probe = `1h` read. See [OpenCost provider](opencost-provider.md) |
| `postgresql` | metrics, records | Single read-only `SELECT`/`WITH` in `BEGIN READ ONLY` with verified TLS, unprivileged reader-role check, positional bind parameters, and optional metric projection; probe = `SELECT 1 AS value`. See [PostgreSQL provider](postgresql-provider.md) |
| `uptime` | metrics, records | Organization-scoped Uptime Connect RPC reads (`overview`, `services`, `slo`, `reliability_insights`, etc.) with optional metric `projection`. See [Uptime provider](uptime-provider.md) |
| `vultr-monitoring` | metrics | Vultr v2 account and per-instance bandwidth metrics |
| `gcp-cloudlogging` | logs | Query = Cloud Logging [advanced filter](https://cloud.google.com/logging/docs/view/logging-query-language); empty → probe (`entries:list`, 1 entry) |
| `gcp-cloudmonitoring` | metrics | Query = [Monitoring filter](https://cloud.google.com/monitoring/api/v3/filters); window required (defaults to trailing hour); empty → probe (`metricDescriptors`, 1 row) |
| `gcp-cloudtrace` | traces | `trace_id` → one trace; Query = optional list filter; empty → probe (1 trace) |
| `aws-cloudwatch-logs` | logs | Query = CloudWatch [filter pattern](https://docs.aws.amazon.com/AmazonCloudWatch/latest/logs/FilterAndPatternSyntax.html) (empty = all events); config `logGroup` required; probe = 1 event |
| `aws-cloudwatch-metrics` | metrics | Query = metric name in config `namespace` (required); period derived from window (clamped 60–3600s, Average/Sum/Maximum); empty → probe (`ListMetrics`) |
| `aws-xray` | traces | `trace_id` → `BatchGetTraces`; Query = X-Ray [filter expression](https://docs.aws.amazon.com/xray/latest/devguide/xray-console-filters.html) (empty = all); probe = summaries, trailing 10 min |
| `aws-cloudtrail` | audit | Query = comma-separated `Key=Value` lookup attributes (e.g. `EventName=RunInstances,EventCategory=Activity`), empty = all; limit ≤ 50; probe = 1 event |
| `mock` | metrics, logs, traces | Synthetic in-process backend for load tests, demos and e2e — no network egress. Config knobs (all optional, bounded): `series`, `pointsPerSeries`, `labelsPerSeries`, `logEntries`, `traces`, `spansPerTrace` (payload shape), `latencyMs` (context-aware synthetic latency), `failEvery` (deterministic stable error subset — every Nth distinct query string), `seed` (deterministic generator seed; identical query + seed = identical data) |

### Perf testing with the mock connector

`hack/obsloadgen` drives the gateway's MCP surface with N concurrent clients
(one self-signed `paprika-observability` token each — distinct subjects so
the per-subject rate limiter binds no client but its own), and
`task perf:obs-*` wraps the loop for the kind perf stack:

```sh
task perf:obs-seed COUNT=50        # seed varied mock providers (idempotent)
task perf:obs-load SECS=60 CLIENTS=32 RPS=5
task perf:obs-profile SECS=30      # combined load + pprof capture
task perf:obs-metrics              # gateway /metrics + kubectl top
```

**Grafana Cloud** uses the same three native connectors with the Grafana Cloud
endpoint and an API token as `credentials`, e.g.:

```yaml
spec:
  type: prometheus
  config:
    endpoint: https://prometheus-prod-01-us-west1.grafana.net/api/prom
  credentialsSecretRef:
    name: grafana-cloud   # Secret labelled observability.paprika.io/credentials=true
```

### Cloud connectors (GCP and AWS)

The seven cloud connectors share the same CR shape; what changes is the
credential document and the config keys:

- **AWS** (`aws-cloudwatch-logs`, `aws-cloudwatch-metrics`, `aws-xray`,
  `aws-cloudtrail`) — `spec.credentialsSecretRef` holds the same snake_case
  JSON the EKS cluster provider accepts:
  `{"access_key_id": "...", "secret_access_key": "...", "session_token": "..."}`.
  Omit the ref entirely to use the ambient SDK chain (IRSA / IMDS /
  environment). Config keys: `region` (required), plus the connector's
  required selector (`logGroup` for logs, `namespace` for metrics), plus
  optional `endpoint` (VPC endpoints / in-cluster emulators — the SDK
  sends to it verbatim) and `insecureSkipTLS`.
- **GCP** (`gcp-cloudlogging`, `gcp-cloudmonitoring`, `gcp-cloudtrace`) —
  the secret holds a Google credential JSON restricted to `service_account`,
  `external_account` or `impersonated_service_account` (type-checked before
  loading, same as the GKE cluster provider); omit it for ambient identity
  (GKE Workload Identity / metadata server). Config keys: optional
  `projectId` (defaults to the credential's project), optional `endpoint`
  (private proxies / fakes — replaces the `*.googleapis.com` base),
  `insecureSkipTLS`.
  - Ambient identity is the gateway's own, so it is sent only to an `https`
    `*.googleapis.com` endpoint with TLS verification on. A provider with no
    credential Secret and any other `endpoint`, or `insecureSkipTLS`, reports
    `NotConfigured` and sends nothing; give such a provider its own
    credential Secret.
  - In `external_account` and `impersonated_service_account` documents,
    `token_url`, `token_info_url` and `service_account_impersonation_url` must
    be `https` `*.googleapis.com` URLs, `universe_domain` must be empty or
    `googleapis.com`, and `credential_source.executable` is refused. These
    fields decide where x/oauth2 posts subject and access tokens; it does not
    validate them itself.

Empty connector queries are used internally for small health reads. Prospective
`validate_provider` and the console's **Validate configuration** action only check
syntax and never send credentials or make backend requests. Establish connectivity
by querying an approved provider with explicit bounds.

E2E coverage runs in kind: LocalStack serves CloudWatch Logs + Metrics
(X-Ray and CloudTrail are license-gated there, so those two run against a
canned nginx responder), and a JWT-issuing nginx fake serves the GCP REST
shapes with a runtime-generated service-account key — see
`test/e2e/observabilitycloud_test.go`.

## Enabling the gateway

Check the installed release and source chart versions before upgrading the main
release. When the installed chart is newer, use the separate
[gateway-only Helm add-on](observability-addon.md) to preserve its controllers
and resources. Its render-only helper emits three resources and keeps public
routing disabled unless explicitly requested and approved.

```sh
helm upgrade paprika charts/chart/ \
  --namespace paprika-system \
  --values values.yaml \
  --set observabilityGateway.enabled=true --wait --timeout 5m
```

Preconditions enforced at render time (`helm template` fails otherwise):
`deploymentMode: split`, `auth.enabled`, a non-empty
`PAPRIKA_AUTH_TOKEN_SECRET` via `observabilityGateway.extraEnv(From)`, and
`mcp.publicURL`. A preconfigured OAuth client is optional for the gateway: leave
both `mcp.oauth.clientId` and `mcp.oauth.redirectUris` empty for dynamic
registration only, or provide both for an approved static client. Partial
configuration is rejected. Rendering and DCR-only startup configure no persistent
client; native OAuth sign-in and client-access approval are separate actions.
The shared `mcp` configuration fields do not require `mcp.enabled`: that switch
controls the independent fleet MCP surface and may remain disabled.
Public exposure reuses the api-server's Gateway/hostname:

```yaml
observabilityGateway:
  enabled: true
  ingress:
    enabled: true     # HTTPRoute: path prefix /observe → gateway Service
```

Verify:

```sh
curl -s https://paprika.example.com/.well-known/oauth-protected-resource/observe/mcp | jq .
# { "resource": "https://paprika.example.com/observe/mcp",
#   "authorization_servers": ["https://paprika.example.com/observe"],
#   "scopes_supported": ["paprika:observe", "paprika:insights:write"] }
# The authoring scope is present only when Insights is configured.
```

For providers signed by a CA outside the system trust bundle, configure
`observabilityGateway.additionalCACertificates` as a map of `.crt` or `.pem`
filenames to public PEM CA certificates (one certificate per file). The chart
creates a ConfigMap, mounts it read-only at
`/etc/paprika/additional-ca-certificates`, and includes its contents in the
gateway pod checksum so certificate updates roll out automatically. This is
gateway-wide trust for all its connectors; include only CAs approved for that
scope. Provider hostname verification remains enabled.

`SSL_CERT_DIR` includes `/etc/ssl/certs`, `/etc/pki/tls/certs`, and the added
directory. The default system certificate file is unchanged. Do not also set
`SSL_CERT_DIR` in `observabilityGateway.extraEnv`; the chart rejects ambiguous
configuration. Private keys and provider credentials belong in their existing
Secret references, never in this public certificate map. Omitting the map leaves
the gateway's default trust configuration unchanged.

## Autodiscovery from in-cluster Services

Backends running in the same cluster can register themselves without anyone
hand-writing provider YAML. The provider-discovery controller
(`internal/controller/observe`) watches Services carrying the opt-in
annotation and materializes each as an `ObservabilityProvider` CR in the
Service's namespace. It runs in the observability gateway pod itself (a
dedicated controller-runtime manager alongside the MCP server, single
replica with leader election off), so discovery works even where only the
observability microservice is installed; the pipeline manager also
registers the reconciler, and dual-running converges safely:

```yaml
metadata:
  annotations:
    observability.paprika.io/discover: "true"
```

Type and endpoint are inferred from the Service: the connector type comes
from the Service name (`prometheus`, `loki`, `tempo`, `otel` substrings — so
`prometheus-operated`, `loki-gateway`, `tempo-query-frontend`, and
`otel-collector` all just work), the port from each type's well-known port
names (`http-web`/`web`/`http`, `http-metrics`, `otlp-http`, …) falling back
to the first declared port, and the endpoint is
`http://<service>.<ns>.svc:<port>`. Inference overrides:

| Annotation | Effect |
|---|---|
| `observability.paprika.io/type` | explicit connector type (`prometheus`/`loki`/`tempo`/`otlp`) when the name matches nothing |
| `observability.paprika.io/port` | explicit port number (invalid values hard-reject the Service) |
| `observability.paprika.io/path` | base path appended to the endpoint (e.g. Prometheus behind `/prometheus`) |

Ownership rules keep the CR-as-system-of-record invariant:

- Discovered CRs are labeled `observability.paprika.io/discovered: service`
  and owned by the Service — deleting the Service or removing the
  annotation garbage-collects the provider.
- The controller converges type/endpoint drift on labeled CRs but **never
  touches a CR without the label** — dropping the label from a discovered
  provider hands it to the operator permanently, and an operator-written CR
  of the same name is never deleted or modified.
- Discovered providers have no credentials (in-cluster backends are usually
  unauthenticated); edit the CR to add `credentialsSecretRef` (to a labelled
  Secret) and it still converges endpoint changes around your edit.

Example — everything kube-prometheus-stack + loki + tempo need:

```sh
kubectl annotate svc prometheus-operated -n monitoring observability.paprika.io/discover=true
kubectl annotate svc loki-gateway -n monitoring observability.paprika.io/discover=true
kubectl annotate svc tempo-query-frontend -n tracing observability.paprika.io/discover=true
kubectl get observabilityproviders -A
```

## Provider status

The gateway is also the writer behind the provider board's STATE column: its
status prober re-runs the catalog's per-type health probe — the cheapest read
each backend accepts, the same probe the onboarding wizard's **Test
connection** runs — against every registered provider on
`--obs-provider-probe-interval` (chart `observabilityGateway.probeInterval`,
default `5m`; `0` disables status writes) and patches the verdict onto each
CR's `status`: `state` (`OK`/`NotConfigured`/`NotAvailable`/`Error`/
`Forbidden`), a fixed-sentence `reason` that never carries credential or
endpoint detail, `observedGeneration`, and a `Ready` condition mirroring the
state. The probe resolves credentials through the same path a query does, so
status shows what a query would experience right now; `kubectl get
observabilityproviders` and the console's provider board read the same
fields.

## Managing providers in the console

The dashboard's **Observability** page (`/dashboard/observability/`, listed
under *Sources* in the sidebar) has three parts:

- **Yours**: every `ObservabilityProvider` (name, type, signals,
  endpoint, state). A provider that was discovered says "found by itself".
  States map to the console's status tones.
- **Kinds**: every provider type the gateway can connect to
  (OSS + GCP + AWS), served from the gateway's catalog: vendor, category,
  signals, and a one-line summary per type. **Add a source** opens it.
- **What agents asked**: per-tool call/error counters maintained by the gateway's
  usage tracker and served from its authenticated `/observe/api/usage`
  endpoint. The api-server proxies it over `GetObservabilityUsage` (minting
  a short-lived `paprika-observability` token per call); when the gateway is
  not deployed the board renders the canonical "not configured" sentence
  instead of zeros.

Selecting **Set up** beside a kind opens its form. Its
**Validate configuration** action calls `ValidateObservabilityProvider` for offline
syntax checks and does not establish backend access. **Create provider** is a
separate administrative operation that creates the provider CR and, when explicitly
supplied through the secure administration flow, its credential Secret. Creation
requires the console's `write` action on `observabilityproviders` in the target
namespace. Workload identity avoids a static credential document.

The same data is available programmatically:
`PaprikaService.ListObservabilityProviderTypes`,
`GetObservabilityProviderType`, `ValidateObservabilityProvider`,
`CreateObservabilityProvider`, `ListObservabilityProviders`, and
`GetObservabilityUsage`. On the MCP surface, agents get `list_provider_types`,
`describe_provider_type`, and `validate_provider` alongside the query tools.

## Linking providers to Applications (future)

The v1 CRD is deliberately shaped for a follow-up binding CR
(`DataProviderBinding`-style scope precedence: application > namespace >
cluster) that will attach providers to Applications so the console view layer
and deployment pages can surface logs/metrics/traces per app. The gateway
itself is agnostic to that: tools already accept any `namespace/name` provider.

## Files

- `cmd/main_observability_gateway.go` — the `--mode=observability-gateway` runner
- `internal/observabilitygateway/` — backend (CR + credential resolution), MCP tools, catalog/validate HTTP handlers, consent page, `New(providerType)` connector registry
- `internal/observabilitygateway/connector/` — connector framework + registry
- `internal/observabilitygateway/connector/{prometheus,loki,tempo,otlp,pyroscope,opencost,postgresql,uptime,vultrmonitoring}/` — OSS, profiling, cost, SQL, and monitoring connectors
- `internal/observabilitygateway/connector/{awscommon,awscloudwatchlogs,awscloudwatchmetrics,awsxray,awscloudtrail}/` — AWS connectors (SDK v2, snake_case key JSON or ambient chain)
- `internal/observabilitygateway/connector/{gcpcommon,gcpcloudlogging,gcpcloudmonitoring,gcpcloudtrace}/` — GCP connectors (x/oauth2 service-account/external_account/impersonated JSON or ambient, hand-rolled REST)
- `internal/observabilitygateway/catalog/` — the provider-type library (metadata, config-field specs, onboarding steps, probes)
- `internal/api/mcp/` — the shared MCP server (route prefix / audience / scope generalization lives here)
- `api/observability/v1alpha1/` — the `ObservabilityProvider` CRD
- `internal/webhook/observability/v1alpha1/` — admission validation
- `charts/chart/templates/observability-gateway/` — Deployment/Service/HTTPRoute/HPA/VPA/PDB

## Dashboard and query integration

Paprika Insights consumes the same authorized provider backend as the MCP tools.
The gateway exposes `GET /observe/api/providers`, `POST /observe/api/query` and
`POST /observe/api/explore` for this integration. These routes require an
Observe-audience bearer token and `paprika:observe`, then enforce the caller's
namespace RBAC before reading providers or credential Secrets. HTTP and MCP
requests share the connector concurrency budget and bounded response limits.

The query route accepts a canonical `namespace/name` provider, signal, native
query, RFC3339 start/end, optional `stepSeconds`, limit and supported pagination
fields. Windows are bounded to 31 days; metrics steps must be at least one
second and produce at most 11,000 points. `query_metrics` accepts the equivalent
`step_seconds` argument. Native response JSON and explicit provider outcome
states are preserved. Exploration (`POST /observe/api/explore`) adds bounded
metric series, Prometheus `metric_metadata` (used automatically by Insights
Explore for unit and histogram compatibility), and Tempo tags, including
truncation indicators, for label cardinality and editor completion.

Insights advertises shared gateway providers across Prometheus, Tempo,
Grafana Pyroscope (`pyroscope`), OpenCost (`opencost`), read-only PostgreSQL,
Uptime, custom application record adapters, and Mock — maintaining stable IDs
from the full provider `namespace/name` and normalizing results for widgets and
workbenches. Insights also calls `POST /observe/api/query` with `signal: "logs"`
against authorized Loki providers for
[trace-to-log correlation](insights-workbenches.md#correlated-trace-to-log-inspection)
(`POST /api/insights/related-logs`). Its API proxy mints a 30-second token for
the authenticated human; it never queries as a shared service account. OAuth
authorization and refresh also retain exact group membership. See the
[Insights integration guide](../design/insights/README.md#shared-observability-mcp-providers).

<CardGrid cols="3">
<Card eyebrow="Profiles" badge="Flamebearer v1" title="Grafana Pyroscope" href="pyroscope-provider.md" cta="Configure Pyroscope">
Bounded CPU and memory stack frames for differential profiling in Insights.
</Card>
<Card eyebrow="FinOps" badge="1h–168h" title="OpenCost allocations" href="opencost-provider.md" cta="Configure OpenCost">
Interval Kubernetes spend by cohort with unallocated costs kept separate.
</Card>
<Card eyebrow="Workbenches" badge="Read-only" title="Insights investigation" href="insights-workbenches.md" cta="Open workbenches guide">
Trace-to-log correlation, rule dry-runs, synthetic journeys, and revision diffs.
</Card>
</CardGrid>

## Delegate reads for an application

Set these Helm values to enable app telemetry.

```yaml
observabilityGateway:
  appTelemetry:
    enabled: true
    issuer: app-platform-production
    publicKeys:
      key-2026-11: |
        -----BEGIN PUBLIC KEY-----
        PUBLIC_KEY_PEM_BODY
        -----END PUBLIC KEY-----
    metricsProvider: deephost/deephost-prometheus
    restrictDirectQueries: true
```

Use `namespace/name` for the Prometheus `metricsProvider` or for the Loki
`logsProvider`. Set `restrictDirectQueries: false` to allow general provider
discovery and direct queries under existing Paprika role grants. App grants
always enforce their tenant, app and signal. Keep any role grants on shared
providers limited to operators before allowing direct queries.

Outside Helm, set `PAPRIKA_APP_TELEMETRY` to a JSON object with the same fields
except `enabled`. The route is enabled when the JSON object is present, and
`restrictDirectQueries` defaults to `true`.

The trusted application console calls
`GET /observe/api/app-telemetry` with a signed bearer grant. It verifies the
user's membership and app ownership before granting access. The gateway
requires EdDSA, an accepted `kid`, the configured issuer, the exact HTTPS
endpoint as the sole audience, and a lifetime of at most one minute. Include
`sub`, `iat`, `exp`, and the `tenant`, `app`, and `signal` claims. The
canonical app label starts with the tenant label and a hyphen. The endpoint
takes its entire scope from the grant and accepts an empty request.

The gateway selects a fixed query for `metrics` or `logs`, and verifies the
tenant and app labels in the response. Metrics are one instant Prometheus
query over the previous 24 hours of DeepHost router traffic. Logs use a
15-minute Loki window with a maximum of 50 entries. Paprika sets Loki’s
`X-Scope-OrgID` to the tenant from the signed grant. The provider must attach
tenant and app labels from trusted metadata at ingestion. Keep provider and
collector configuration under operator control.
