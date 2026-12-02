# Shorted web traffic and caching

The [private web dashboard](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-web-tier) covers `shorted.com.au` and `www.shorted.com.au`. The collector groups Cloudflare edge responses to end-user requests by HTTP status class and CDN cache outcome. It filters Early Hints probes. API-host traffic is outside this view. Cloudflare can sample these aggregates.

Each observation covers one UTC quarter hour. The collector waits five minutes after the quarter ends and polls every two minutes. A 2xx response counts as successful. Redirects, client errors and server errors have separate series. Cache-hit shares use all frontend requests or response bytes in that same quarter as their denominator. An empty denominator leaves the percentage undefined.

The private Prometheus service retains up to seven days on pod-local storage. At startup the collector imports the previous 24 hours from Cloudflare. Replacing the pod loses any older history. The service accepts reads from the Observe gateway. The collector reads the existing zone analytics token from the `shorted-cloudflare-analytics` Secret in `shorted-jobs`. It needs no Google identity or billing credential.

From this directory, run `PYTHONPATH=../shorted-cloud-usage python3 -B -m unittest -v test_web` and `kubectl kustomize .`. Server-dry-run the manifest using the HA kubeconfig, confirm the context and namespace, and install the NetworkPolicy before the Deployment on a new installation. After rollout, run `query_dashboard` for `shorted-web-tier` and compare the request total, status classes and cache-hit shares with Cloudflare for the same completed quarter.
