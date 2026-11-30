# Client cache measurements

Date: 2026-11-30

The script `ui/e2e/insights-cache-measure.mjs` opens the `local-gallery-service-pulse` dashboard in a headless browser once per time range (1h, 24h, 7d). It saves a copy of the dashboard with that range and a 15 second refresh, then records every `POST /api/insights/query` response: request count, body bytes, summed series points, requested steps (for each request `floor((end - start) / step) + 1` from its body, zero when there is no positive step), provider milliseconds and HTTP 429 refusals. It reports the first load on its own, then observes exactly six refresh ticks (6 × 15 s) that start once the first load settles and reports the mean per tick of requests, bytes, points, steps and provider milliseconds (one decimal place), with refusals as the total over that observation. The `--delay <ms>` option holds every query response for that many milliseconds before the page receives it, to model a slower provider. The script also reports the time from `page.reload()` to the first visible tile. The synthetic Prometheus holds limited history, so requested steps, not points returned, is the measure of provider work on long ranges.

Commands:

```
cd ui && PATH="$HOME/.nvm/versions/node/v26.13.1/bin:$PATH" node e2e/insights-cache-measure.mjs --url http://127.0.0.1:52004 --label baseline
cd ui && PATH="$HOME/.nvm/versions/node/v26.13.1/bin:$PATH" node e2e/insights-cache-measure.mjs --url http://127.0.0.1:52004 --label baseline-delay-400 --delay 400
```

## Baseline (bab0f250 and 464a7608)

The first run was recorded at commit `bab0f250`. The branch moved to `464a7608` before the delayed run, so the two runs are not on the same commit. The commit is printed on every line.

Raw output of the script, `--delay 0` (one JSON line per range):

```
{"label":"baseline","commit":"bab0f250","range":"1h","delay":0,"firstLoad":{"requests":10,"bytes":250701,"points":4329,"providerMs":573.379667,"steps":2650},"perTick":{"requests":8.7,"bytes":213731.2,"points":3687.8,"steps":2288.7,"providerMs":67.6,"refusals":0},"reloadFirstDataMs":972}
{"label":"baseline","commit":"bab0f250","range":"24h","delay":0,"firstLoad":{"requests":10,"bytes":110962,"points":1581,"providerMs":118.790709,"steps":2890},"perTick":{"requests":8.7,"bytes":94339,"points":1342.8,"steps":2504.7,"providerMs":54.2,"refusals":0},"reloadFirstDataMs":883}
{"label":"baseline","commit":"bab0f250","range":"7d","delay":0,"firstLoad":{"requests":10,"bytes":59524,"points":558,"providerMs":66.470917,"steps":3370},"perTick":{"requests":8.7,"bytes":50156.7,"points":469.3,"steps":2920.7,"providerMs":64.7,"refusals":0},"reloadFirstDataMs":196}
```

Raw output of the script, `--delay 400` (one JSON line per range):

```
{"label":"baseline-delay-400","commit":"464a7608","range":"1h","delay":400,"firstLoad":{"requests":10,"bytes":250708,"points":4329,"providerMs":82.723751,"steps":2650},"perTick":{"requests":9,"bytes":217877.3,"points":3768.2,"steps":2369,"providerMs":74.9,"refusals":0},"reloadFirstDataMs":866}
{"label":"baseline-delay-400","commit":"464a7608","range":"24h","delay":400,"firstLoad":{"requests":10,"bytes":111162,"points":1585,"providerMs":67.350332,"steps":2890},"perTick":{"requests":9,"bytes":96691.2,"points":1383,"steps":2601,"providerMs":76,"refusals":0},"reloadFirstDataMs":865}
{"label":"baseline-delay-400","commit":"464a7608","range":"7d","delay":400,"firstLoad":{"requests":10,"bytes":59434,"points":558,"providerMs":110.276794,"steps":3370},"perTick":{"requests":9,"bytes":50771,"points":473.7,"steps":3033,"providerMs":82.3,"refusals":0},"reloadFirstDataMs":868}
```

| Label | Range | Delay ms | First load requests | First load points | First load steps | Per tick requests | Per tick bytes | Per tick points | Per tick steps | Per tick provider ms | Per tick 429s | Reload to first data ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| baseline | 1h | 0 | 10 | 4329 | 2650 | 8.7 | 213731.2 | 3687.8 | 2288.7 | 67.6 | 0 | 972 |
| baseline | 24h | 0 | 10 | 1581 | 2890 | 8.7 | 94339 | 1342.8 | 2504.7 | 54.2 | 0 | 883 |
| baseline | 7d | 0 | 10 | 558 | 3370 | 8.7 | 50156.7 | 469.3 | 2920.7 | 64.7 | 0 | 196 |
| baseline-delay-400 | 1h | 400 | 10 | 4329 | 2650 | 9 | 217877.3 | 3768.2 | 2369 | 74.9 | 0 | 866 |
| baseline-delay-400 | 24h | 400 | 10 | 1585 | 2890 | 9 | 96691.2 | 1383 | 2601 | 76 | 0 | 865 |
| baseline-delay-400 | 7d | 400 | 10 | 558 | 3370 | 9 | 50771 | 473.7 | 3033 | 82.3 | 0 | 868 |
