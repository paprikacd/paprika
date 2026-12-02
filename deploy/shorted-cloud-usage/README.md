# Shorted cloud cost and consumption

[Open the private dashboard](https://paprika.benebsworth.com/dashboard/insights/?dashboard=shorted-cloud-usage). The production project is `rosy-clover-477102-t5`. The Cloudflare scope is the `shorted.com.au` zone and, when Account Analytics Read is available, the `shorted-edge-cache` Worker.

## Sources and periods

* Google Cloud Billing exports net cost by UTC usage date and service. The authorized view filters the project before returning figures and adds attached credits to each charge. The dashboard uses AUD and excludes today. Late usage and corrections can change prior dates. This scope omits charges that Google attributes only to the billing account. The data refreshes every six hours.
* Cloud Monitoring sums allocated vCPU-seconds, GiB-seconds, billable instance-seconds, outbound bytes and service requests per workload. The collector reads the most recent complete UTC hour after five minutes of ingestion time. Polls every ten minutes repeat the same window until the next one is eligible. Missing job activity has no series. These are allocations and usage quantities.
* Zone Analytics groups eyeball requests and response bytes by CDN cache status. HIT share includes all eyeball requests or bytes in the denominator. Traffic internal to a Worker and its application cache can have different hit rates. An empty denominator leaves the percentage undefined. Cloudflare can sample these aggregates.
* A zone-only CI token can publish hour snapshots to `shorted_observe.edge_hourly` from the Shorted repository's **Shorted edge consumption** workflow. The table expires partitions after three days. The dashboard reads only the matching completed hour. A missing or late publication fails the source read. The optional local Secret allows direct zone access and, with Account Analytics Read on the Shorted account, Worker invocations and errors. Account-wide invoices cannot be attributed to a zone from these counts.

## Identity and deployment

The KSA `shorted-jobs/shorted-cloud-usage` exchanges its projected, audience-bound token with Google's Security Token Service. The project role contains only `monitoring.timeSeries.list` and `bigquery.jobs.create`. Data Viewer applies to two aggregate objects. The production billing export grants the aggregate view access. The CI publisher has only `bigquery.tables.updateData` on the edge table through its main-branch federated identity. The reader caps bytes billed per query. Provider credentials and upstream records are never returned by the scrape endpoint.

To install, review `setup_google.py` and run `python3 setup_google.py --apply` under a Shorted operator login. It preserves existing dataset grants and fails if the billing view's definition differs. IAM propagation can take a few minutes after creating a custom role. For direct Cloudflare reads, mount a read-only zone token as key `token` in Secret `shorted-cloudflare-analytics` in `shorted-jobs`. Keep credentials in the secret store.

Use a fresh virtual environment and install `requirements.txt` with pip's `--require-hashes --only-binary=:all: --no-deps`. Run `python -B -m unittest -v`, render with `kubectl kustomize .` and server-dry-run the result. Use the HA kubeconfig and confirm the intended context and namespace immediately before applying. On a new installation apply the network policy first. The private Prometheus service accepts only the Observe gateway on port 9090 and retains up to seven days on pod-local storage. Replacing the pod resets chart history. Cloud Billing date breakdowns are reconstructed from the export. Reapply the prior reviewed manifest for rollback.

The source dashboard file targets the deployed Observe provider ID. Validate it with execution and save it through Paprika Observe. Check the source-read panel and query it again after a complete scrape interval. The public Paprika URL requires the workspace's normal Insights access.
