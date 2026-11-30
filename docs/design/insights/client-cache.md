# Client-side series cache

The series store sits between a live dashboard and the query scheduler. A refresh asks the provider only for new samples.

## What it holds

For each resolved query (an identity), the store keeps the samples of each series, keyed by grid time. The identity
ignores the time window, so a sliding window reuses the same samples.

## Which requests go through

Tile queries, a stat's earlier-window query, baselines, the previous-period query, zoom refine and the editor preview.
Never tooltips, variable option loaders, Explore, traces, records, embeds or sample data.

A request is eligible only when all of these hold: its kind is `metrics` and it is not a trace request; its provider
publishes a minimum step and the request's step is at least that; its step is a whole number of seconds; its window
holds at least eight steps (`MIN_GRID_POINTS`).

## How a request is answered

A first request that lies exactly on the grid, and a first background request, seed the store at once. Any other first
request passes through unchanged, and the next request seeds on the grid. After that, a request asks the provider for
two short pieces: the tail (samples the store does not hold yet) and the head (the newest point, to match the last
stored sample). The rest of the window comes from memory.

A sample is settled when the fetch that returned it was sent at least 300 s after the sample's time
(`SETTLE_SECONDS`). Only settled samples stay in the store. Newer samples are fetched again on each request.

## Self-checks

The first merged answer for an identity is checked against a full request to the provider. After that, every 20th
merged answer is checked the same way. A check runs in the background and never delays or changes the answer shown.
If a check disagrees, the identity becomes unmergeable.

## Refusals

A response cannot be merged when it is truncated, repeats a series, or has timestamps off the grid. Each refusal makes
its identity unmergeable for the rest of the session, and that identity then passes every request through. The store
remembers up to 2000 unmergeable keys.

## Bounds

- The store holds at most 16 MB, estimated at 48 bytes per sample plus the key text. The least recently used identity
  is dropped first.
- At most 500 identities are held at once.

## Refresh and switches

A manual refresh rebuilds the scheduler and the store together, so the store is emptied and the next request asks for
the full range. Automatic refreshes keep the store.

Two switches turn the store off, and every request then passes straight through:

- the host option `cache={{ seriesStore: false }}` on the app;
- the URL parameter `?insightsCache=off`. The workspace reads it once when it mounts, and the app keeps it in every
  address it writes, so a reload stays switched off.
