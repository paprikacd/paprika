# Shorted operations in Paprika

[Platform health](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-platform-health) covers the Shorted jobs inventory, Cloud Run executions and cluster-managed schedules, the enrichment backlog, API response classes and latency. The Kubernetes schedule selector filters concurrent executions, sampled container working set and CPU usage. Short jobs can finish between scrapes. CPU rates require two samples from the same container. The job inventory includes retired jobs. The API, market data, web and reporter probes run from Omega every 30 seconds. The reporter response also supplies the Job check-ins signal. It is down while a Kubernetes Job update awaits retry. An older reporter leaves this signal absent. The public API probe checks the Cloudflare Worker header and the origin response body. These are endpoint checks from one region. Native Cloudflare account analytics are outside their scope. The pod chart distinguishes time waiting for worker assignment from startup on a worker and the Running phase.

[Users and paying customers](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-customers) reads Firebase's account summary and the Shorted web app's Stripe subscription read every 15 minutes. A paid customer is a distinct Stripe customer with an active subscription on a recognized paid price. This measures plan status, not cash received. A customer can appear in more than one billing group. A failed, malformed or truncated source read suppresses its counts. The collection panel reports the outcome independently. Customer and account counts use different identities.

## Access and retention

The collector lives in the existing Shorted workload namespace. Only its container mounts the internal service credential that Shorted already uses for its server-to-server API. This upstream credential can authorize other internal actions. The collector has two fixed authenticated actions on the production web origin, refuses redirects, verifies HTTPS, bounds response size and drops individual records before publication. It has no request interface for selecting upstream actions. The probes run without credentials. The pod receives no Kubernetes API token. Its dependency installer uses hash-locked wheels and has no credential mount.

Prometheus scrapes a loopback listener and keeps only the four declared metric families. Only the Paprika Observe gateway may reach its ClusterIP through the ingress NetworkPolicy. Existing Paprika namespace provider permissions govern access. Keep the collector's code, ConfigMap and Deployment writable only by trusted Shorted workload publishers.

The isolated Prometheus instance keeps up to seven days of history on pod-local storage. Replacing the pod clears this history. The source counts repopulate on startup. API traffic, job inventory and database backlog use their own existing sources.

## Apply and verify

1. Run `bash deploy/shorted-observe/check.sh`. The unit and scrape tests use local fixtures.
2. Apply `enrichment_queue.sql` as a migration to Shorted's production PostgreSQL database once. It creates a private aggregate view for the existing `paprika_shorted_reader`. The view uses its owner's rights to return only the two backlog buckets with their oldest timestamp. Raw jobs stay protected by the source permissions.
3. Render `kubectl kustomize deploy/shorted-observe`. Use the HA kubeconfig and confirm the context and `shorted-jobs` namespace. Server-dry-run the rendered artifact. For a first install, apply the NetworkPolicy before the Deployment and Service. Check rollout readiness, provider state and all five probe values.
4. The two JSON documents in `dashboards/` contain the deployed provider and saved-query IDs. Import via the Paprika Observe authoring procedure. On a subsequent change read the latest ETag, validate with execution, apply the intended edit, read it back, query both dashboards and render desktop and mobile. An installation in another workspace needs its own provider and saved-query IDs.

The collector is an independent add-on. Its Kustomize ConfigMap name includes a content hash. Reapplying the previous reviewed manifest restores the previous workload configuration.
