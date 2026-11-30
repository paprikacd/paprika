# Client cache measurements

Date: 2026-11-30

The script `ui/e2e/insights-cache-measure.mjs` opens the `local-gallery-service-pulse` dashboard in a headless browser once per time range (1h, 24h, 7d). It saves a copy of the dashboard with that range and a 15 second refresh, then records every `POST /api/insights/query` response: request count, body bytes, summed series points, provider milliseconds and HTTP 429 refusals. It reports the first load on its own, then the median per 15 second refresh window over six windows that start once the first load settles, and the time from `page.reload()` to the first visible tile.

Command:

```
cd ui && PATH="$HOME/.nvm/versions/node/v26.13.1/bin:$PATH" node e2e/insights-cache-measure.mjs --url http://127.0.0.1:52004 --label baseline
```

## Baseline (b7372b48)

Raw output of the script (one JSON line per range):

```
{"label":"baseline","commit":"b7372b48","range":"1h","firstLoad":{"requests":10,"bytes":250591,"points":4329,"providerMs":157.591872},"perTick":{"requests":10,"bytes":250648,"points":4329,"providerMs":72.587293,"refusals":0},"reloadFirstDataMs":887}
{"label":"baseline","commit":"b7372b48","range":"24h","firstLoad":{"requests":10,"bytes":109265,"points":1547,"providerMs":86.883123},"perTick":{"requests":10,"bytes":109234,"points":1545.5,"providerMs":70.9264175,"refusals":0},"reloadFirstDataMs":889}
{"label":"baseline","commit":"b7372b48","range":"7d","firstLoad":{"requests":10,"bytes":59429,"points":558,"providerMs":66.988709},"perTick":{"requests":10,"bytes":59414,"points":558,"providerMs":67.90831299999999,"refusals":0},"reloadFirstDataMs":887}
```

| Range | First load requests | First load points | Per tick requests | Per tick bytes | Per tick points | Per tick provider ms | Per tick 429s | Reload to first data ms |
|---|---|---|---|---|---|---|---|---|
| 1h | 10 | 4329 | 10 | 250648 | 4329 | 72.587293 | 0 | 887 |
| 24h | 10 | 1547 | 10 | 109234 | 1545.5 | 70.9264175 | 0 | 889 |
| 7d | 10 | 558 | 10 | 59414 | 558 | 67.90831299999999 | 0 | 887 |
