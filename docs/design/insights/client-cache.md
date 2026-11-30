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
(`SETTLE_SECONDS`). Provisional samples are stored too, and the next refresh replaces them. When the response carries the
server's time (its `Date` header), samples settle by the server's clock, less the age of a cached answer, so a wrong
browser clock cannot settle a sample early. Without it the browser's time at dispatch is used.

## Self-checks

The first merged answer for an identity is checked against a full request to the provider. After that, every 20th
merged answer is checked the same way. A check runs in the background and never delays or changes the answer shown.
If a check disagrees, the identity becomes unmergeable.

If a self-check has not finished after five merged answers, the store stops merging that query and passes each request
through unchanged until the check runs. If the head request of a refresh fails, the tail that succeeded is kept and
the original request is sent once in full.

## Refusals

A response cannot be merged when it is truncated, repeats a series, or has timestamps off the grid. Each refusal makes
its identity unmergeable for the rest of the session, and that identity then passes every request through. The store
remembers up to 2000 unmergeable keys.

The query inspector shows what the cache holds and refused: queries held, samples, queries not merged and failed
self-checks.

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

## Saved snapshots

- **What is saved.** Each widget's last successful, complete result: the series it answered and the window it showed.
  A partial, truncated or failed result is never saved, and diagnostics are left out.
- **Where.** IndexedDB database `paprika-insights` in this browser, with two object stores: the records, and a small index of each record's age and size. Nothing is sent to the service.
- **For whom.** The signed-in identity (`snapshotOwner`, supplied by the console page and stable across token renewals and
  reloads). Without an owner nothing is saved: anonymous sessions and sample data. Records are removed on sign-out.
- **Bounds.** A record is dropped after 24 h. A result over 1 MB is not saved. The saved results of one principal
  stay under 32 MB, with the oldest dropped first; the limit is enforced when the store opens (the prune) and on each write once the index has loaded. A widget is written at most once per 30 s; a later result waits
  for the next write. Pending writes are flushed when the page is hidden and when the workspace unmounts.
- **How it is shown.** A tile paints its saved result at once, dimmed (60% opacity), with an "as of HH:MM" label in the
  dashboard's time zone. The label overlays the end of the title's first line and takes no layout space, so the header
  keeps its height in every state. A result settled in this page session is stale when it is older than 90 s and no newer
  result has arrived. A restored result is always shown with its age, whatever that age.
- **Attention.** A restored result is kept out of attention until a live result settles, whatever its age: it is pending,
  and its breach words wait for a live result too. A tile reloading a result it settled in this page session keeps
  its last verdict and its breach words. A stat's comparison and a baseline are not drawn from any stale reading, restored
  or not. A stale tile draws no "No samples since" band over time it has not loaded.
- **Preload.** Opening the workspace or a dashboard loads that dashboard's records in parallel with the document read,
  for at most 100 ms before the tiles paint without them.
- **Switching it off.** `cache={{ snapshots: false }}` on the app, or `?insightsCache=off` (the same switch as the series
  store). Sample data and embeds never use snapshots.
