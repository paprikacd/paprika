# Shorted cache utilisation

The [web dashboard](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-web-tier) combines native CDN request and byte hit rates with two independent Cloudflare measurements for the apex website. Each sample describes one completed UTC quarter hour. Allow five minutes for Cloudflare ingestion and up to two minutes for polling.

Workers Analytics Engine supplies sampling-weighted document decisions for the eight state maps and ownership connections. Hits include the local document cache and shared KV. Eligible requests include hits, cold misses, unpublished documents and cache failures. Coverage uses all document decisions, including bypasses. Secondary storage errors never count as extra visitors. A quarter with zero eligible traffic has no eligible hit rate. History starts with the first observed Worker event.

Cloudflare zone analytics counts visitor GETs and upstream responses separately, for the nine map routes and public stock-chart data paths. Origin counts include both direct and Worker fetches with an upstream status. Cache API lookups are excluded. A visitor can cause multiple origin trips. These are operational counts and may be sampled independently of the Worker events. They do not measure invoices or all Cloud Run calls.

The collector uses the existing read-only Cloudflare analytics Secret and its own pod-local Prometheus on existing cluster capacity. The web traffic collector keeps its own data independently. Startup seeds the previous 24 hours, and the running pod retains up to seven days. Replacing this pod rebuilds the most recent day. The two sources poll independently.

Run `PYTHONPATH=../shorted-web-traffic:../shorted-cloud-usage python3 -B -m unittest -v test_cache` here. Render with `kubectl kustomize .` and server dry-run using the documented HA kubeconfig. Install the NetworkPolicy before the workload. Compare the dashboard with Cloudflare for the identical completed quarter after rollout.
