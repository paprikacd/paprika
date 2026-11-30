# Client-side series cache

The series store sits between a live dashboard and the query scheduler. A refresh asks the provider only for new samples.

## What it holds

For each resolved query (an identity), the store keeps one set of samples per series, keyed by grid time. The
identity ignores the time window, so a window that slides along the same series reuses the same samples. An identity
that was seen but holds nothing waits for its next call before it seeds.

## Which requests are eligible

A request goes through the store only when all of these hold:

- its kind is `metrics`, and it is not a trace request;
- its provider publishes a minimum step, and the request's step is at least that minimum;
- its step is a whole number of seconds;
- its window holds at least eight steps (`MIN_GRID_POINTS`).

Anything else passes straight through to the scheduler and is not stored.

## How a request is answered

The first request for an identity passes through unchanged. The next request seeds the store on the absolute step
grid. After that, a request asks the provider for two short pieces: the tail (samples the store does not hold yet) and
the head (the newest point, to match the last stored sample). The rest of the window comes from memory.

Only samples at least 300 s older than the request (`SETTLE_SECONDS`) count as settled and stay in the store. Newer
samples are fetched again on each request.

## Self-checks

The first merged answer for an identity is checked against a full request to the provider. After that, every 20th
merged answer is checked the same way. A check runs in the background and never delays or changes the answer that
was shown. If a check disagrees, the identity becomes unmergeable.

## Refusals

A response cannot be merged when it is truncated, repeats a series, or has timestamps that are off the grid. Each
refusal makes its identity unmergeable for the rest of the session: that identity passes every request through.
The store remembers up to 2000 unmergeable keys.

## Bounds

- The store holds at most 16 MB, estimated at 48 bytes per sample plus the key text. The least recently used identity
  is dropped first.
- At most 500 identities are held at once.

## Refresh and switches

A manual refresh rebuilds the scheduler and the store together, so the store is emptied and the next request asks for
the full range. Automatic refreshes keep the store.

Two switches turn the store off, and then every request passes straight through:

- the host option `cache={{ seriesStore: false }}` on the app;
- the URL parameter `?insightsCache=off`, read when the workspace starts.

Sample data (the example workspace) never uses the store, and neither do embeds.
