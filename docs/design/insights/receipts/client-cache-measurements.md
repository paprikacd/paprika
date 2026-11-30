# Client cache measurements

Date: 2026-11-30

The script `ui/e2e/insights-cache-measure.mjs` opens the `local-gallery-service-pulse` dashboard in a headless browser once per time range (1h, 24h, 7d). It saves a copy of the dashboard with that range and a 15 second refresh, then records every `POST /api/insights/query` response: request count, body bytes, summed series points, rows, requested steps (for each request `floor((end - start) / step) + 1` from its body, zero when there is no positive step), provider milliseconds and HTTP 429 refusals. Bytes are decoded body sizes as Playwright returns them, not transfer sizes on the wire. After the first load settles, the script groups the requests into refresh bursts (a request starting 5 s or more after the previous one begins a new burst; a burst is complete 5 s after its last request started) and averages the first six complete bursts. Per-tick values are the sum over those bursts divided by six, rounded to one decimal place; 429s are the total over those bursts. The script reports the number of bursts averaged and fails if fewer than six complete bursts appear within eight refresh intervals, or if any counted request has no response. The `--delay <ms>` option holds every query response for that many milliseconds before the page receives it, to model a slower provider. The `--build <text>` option names the served UI build in each output line, since the page does not report one. The script reloads the page `--reloads` times (default 5) and reports the median time from `page.reload()` to the first visible tile as `reloadFirstDataMs`, with every sample in `reloadSamplesMs`. The synthetic Prometheus holds limited history, so requested steps, not points returned, is the measure of provider work on long ranges. Metric steps (`metricSteps`, `metricRequests`) count only metrics range queries, which are the requests the client cache can shorten; traces and records requests are counted in `steps` but are never cached. The `--warmup <n>` option skips the first `n` complete refresh bursts after settle and does not average them; it is for the client cache, whose first refreshes seed it and check it once, so those bursts are larger than the steady cost. The skipped bursts are still printed in `warmupSteps` and `warmupRequests`, and the counted ones in `burstSteps` and `burstRequests`. The default is 0, which is what the recorded baseline below used. With `--delay`, the script intercepts requests, which turns the browser's HTTP cache off, so reloads in delayed runs refetch the UI bundle; delayed runs are therefore compared only with other delayed runs. Reloads are timed from the navigation commit to the first tile that shows data.

Commands (run with the pinned Node first on PATH):

```
cd ui && node e2e/insights-cache-measure.mjs --url http://127.0.0.1:52004 --label baseline --build 0c502bfa
cd ui && node e2e/insights-cache-measure.mjs --url http://127.0.0.1:52004 --label baseline-delay-400 --build 0c502bfa --delay 400
```

## Baseline (build 0c502bfa, origin/master)

Both runs measured the UI build served by the gallery stack, which is the product code of `origin/master` at `0c502bfa`. Later branch commits are not in the served build, so both runs are comparable with each other.

Raw output of the script, `--delay 0` (one JSON line per range):

```
{"label":"baseline","build":"0c502bfa","range":"1h","delay":0,"bursts":6,"firstLoad":{"requests":10,"bytes":250581,"points":4329,"providerMs":56.713209,"steps":2650,"rows":1},"perTick":{"requests":10,"bytes":250587.3,"points":4329,"steps":2650,"providerMs":68.5,"rows":1,"refusals":0},"reloadFirstDataMs":140,"reloadSamplesMs":[288,138,125,140,147]}
{"label":"baseline","build":"0c502bfa","range":"24h","delay":0,"bursts":6,"firstLoad":{"requests":10,"bytes":113562,"points":1629,"providerMs":88.79770800000001,"steps":2890,"rows":1},"perTick":{"requests":10,"bytes":113694,"points":1631.5,"steps":2890,"providerMs":78.2,"rows":1,"refusals":0},"reloadFirstDataMs":130,"reloadSamplesMs":[172,122,130,130,127]}
{"label":"baseline","build":"0c502bfa","range":"7d","delay":0,"bursts":6,"firstLoad":{"requests":10,"bytes":60351,"points":575,"providerMs":73.980875,"steps":3370,"rows":2},"perTick":{"requests":10,"bytes":60330,"points":575,"steps":3370,"providerMs":79.5,"rows":2,"refusals":0},"reloadFirstDataMs":128,"reloadSamplesMs":[149,128,133,115,114]}
```

Raw output of the script, `--delay 400` (one JSON line per range):

```
{"label":"baseline-delay-400","build":"0c502bfa","range":"1h","delay":400,"bursts":6,"firstLoad":{"requests":10,"bytes":250578,"points":4329,"providerMs":77.508625,"steps":2650,"rows":1},"perTick":{"requests":10,"bytes":250519.5,"points":4327.5,"steps":2650,"providerMs":86.1,"rows":1,"refusals":0},"reloadFirstDataMs":1318,"reloadSamplesMs":[1336,1320,1318,1315,1309]}
{"label":"baseline-delay-400","build":"0c502bfa","range":"24h","delay":400,"bursts":6,"firstLoad":{"requests":10,"bytes":114618,"points":1649,"providerMs":78.939666,"steps":2890,"rows":1},"perTick":{"requests":10,"bytes":114574.7,"points":1650.3,"steps":2890,"providerMs":78.7,"rows":1,"refusals":0},"reloadFirstDataMs":1308,"reloadSamplesMs":[1331,1306,1305,1321,1308]}
{"label":"baseline-delay-400","build":"0c502bfa","range":"7d","delay":400,"bursts":6,"firstLoad":{"requests":10,"bytes":60312,"points":575,"providerMs":93.40204200000001,"steps":3370,"rows":2},"perTick":{"requests":10,"bytes":60348.3,"points":575,"steps":3370,"providerMs":80.9,"rows":2,"refusals":0},"reloadFirstDataMs":1320,"reloadSamplesMs":[1338,1316,1320,1315,1321]}
```

| Label | Build | Range | Delay ms | Bursts | First load requests | First load points | First load steps | Per tick requests | Per tick bytes | Per tick points | Per tick steps | Per tick provider ms | Per tick 429s | Reload median ms |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| baseline | 0c502bfa | 1h | 0 | 6 | 10 | 4329 | 2650 | 10 | 250587.3 | 4329 | 2650 | 68.5 | 0 | 140 |
| baseline | 0c502bfa | 24h | 0 | 6 | 10 | 1629 | 2890 | 10 | 113694 | 1631.5 | 2890 | 78.2 | 0 | 130 |
| baseline | 0c502bfa | 7d | 0 | 6 | 10 | 575 | 3370 | 10 | 60330 | 575 | 3370 | 79.5 | 0 | 128 |
| baseline-delay-400 | 0c502bfa | 1h | 400 | 6 | 10 | 4329 | 2650 | 10 | 250519.5 | 4327.5 | 2650 | 86.1 | 0 | 1318 |
| baseline-delay-400 | 0c502bfa | 24h | 400 | 6 | 10 | 1649 | 2890 | 10 | 114574.7 | 1650.3 | 2890 | 78.7 | 0 | 1308 |
| baseline-delay-400 | 0c502bfa | 7d | 400 | 6 | 10 | 575 | 3370 | 10 | 60348.3 | 575 | 3370 | 80.9 | 0 | 1320 |
