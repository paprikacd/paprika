# Client cache measurements

Date: 2026-11-30

The script `ui/e2e/insights-cache-measure.mjs` opens the `local-gallery-service-pulse` dashboard in a headless browser once per time range (1h, 24h, 7d). It saves a copy of the dashboard with that range and a 15 second refresh, then records every `POST /api/insights/query` response: request count, body bytes, summed series points, rows, requested steps (for each request `floor((end - start) / step) + 1` from its body, zero when there is no positive step), provider milliseconds and HTTP 429 refusals. Bytes are decoded body sizes as Playwright returns them, not transfer sizes on the wire. After the first load settles, the script groups the requests into refresh bursts (a request starting 5 s or more after the previous one begins a new burst; a burst is complete 5 s after its last request started) and averages the first six complete bursts. Per-tick values are the sum over those bursts divided by six, rounded to one decimal place; 429s are the total over those bursts. The script reports the number of bursts averaged and fails if fewer than six complete bursts appear within eight refresh intervals, or if any counted request has no response. The `--delay <ms>` option holds every query response for that many milliseconds before the page receives it, to model a slower provider. The `--build <text>` option names the served UI build in each output line, since the page does not report one. The script reloads the page `--reloads` times (default 5) and reports the median reload time as `reloadFirstDataMs`, with every sample in `reloadSamplesMs`. The synthetic Prometheus holds limited history, so requested steps, not points returned, is the measure of provider work on long ranges. Metric steps (`metricSteps`, `metricRequests`) count only metrics range queries, which are the requests the client cache can shorten; traces and records requests are counted in `steps` but are never cached. The `--warmup <n>` option skips the first `n` complete refresh bursts after settle and does not average them; it is for the client cache, whose first refreshes seed it and check it once, so those bursts are larger than the steady cost. The skipped bursts are still printed in `warmupSteps` and `warmupRequests`, and the counted ones in `burstSteps` and `burstRequests`. The default is 0, which is what the recorded baseline below used. With `--delay`, the script intercepts requests, which turns the browser's HTTP cache off, so reloads in delayed runs refetch the UI bundle; delayed runs are therefore compared only with other delayed runs. A reload is timed from calling `reload()` (which resolves at the navigation commit) to the first tile that shows data.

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

## After the series store (build 6350b0de)

Recorded 2026-11-30 against the same gallery stack, with the UI export rebuilt at commit `6350b0de`. Both runs use `--warmup 3`, so the three refreshes after the first load are observed but not counted: with the store on, the first seeds it on the grid and the second runs its one-off self-check, each at about the cost of a refresh today (see the warm-up arrays). The six refreshes after that are averaged. `switched-off` is the same build opened with `?insightsCache=off`, which is the like-for-like reference; it matches the baseline above.

Commands, run from `ui/` with the pinned Node first on PATH:

```
node e2e/insights-cache-measure.mjs --url http://127.0.0.1:52004 --label series-store --build 6350b0de --warmup 3
node e2e/insights-cache-measure.mjs --url http://127.0.0.1:52004 --label switched-off --build 6350b0de --warmup 3 --query insightsCache=off
```

Raw output, store on:

```
{"label":"series-store","build":"6350b0de","range":"1h","delay":0,"bursts":6,"warmup":3,"warmupSteps":[2658,2823,902],"warmupRequests":[18,26,18],"burstSteps":[903,903,903,903,903,903],"burstRequests":[18,18,18,18,18,18],"warmupMetricSteps":[1936,2101,180],"burstMetricSteps":[181,181,181,181,181,181],"firstLoad":{"requests":10,"bytes":250791,"points":4338,"providerMs":63.014541,"steps":2650,"metricRequests":8,"metricSteps":1928,"rows":0},"perTick":{"requests":18,"bytes":61030.7,"points":407,"steps":903,"metricRequests":16,"metricSteps":181,"providerMs":92.3,"rows":0,"refusals":0},"reloadFirstDataMs":130,"reloadSamplesMs":[866,135,128,123,130]}
{"label":"series-store","build":"6350b0de","range":"24h","delay":0,"bursts":6,"warmup":3,"warmupSteps":[2898,2914,610],"warmupRequests":[18,26,18],"burstSteps":[610,610,610,610,610,610],"burstRequests":[18,18,18,18,18,18],"warmupMetricSteps":[2320,2336,32],"burstMetricSteps":[32,32,32,32,32,32],"firstLoad":{"requests":10,"bytes":119789,"points":1751,"providerMs":65.10429400000001,"steps":2890,"metricRequests":8,"metricSteps":2312,"rows":1},"perTick":{"requests":18,"bytes":44118,"points":72,"steps":610,"metricRequests":16,"metricSteps":32,"providerMs":97.5,"rows":1,"refusals":0},"reloadFirstDataMs":123,"reloadSamplesMs":[866,123,121,122,130]}
{"label":"series-store","build":"6350b0de","range":"7d","delay":0,"bursts":6,"warmup":3,"warmupSteps":[3378,3378,690],"warmupRequests":[18,18,10],"burstSteps":[690,690,690,690,690,690],"burstRequests":[10,10,10,10,10,10],"warmupMetricSteps":[2704,2704,16],"burstMetricSteps":[16,16,16,16,16,16],"firstLoad":{"requests":10,"bytes":61153,"points":592,"providerMs":75.646085,"steps":3370,"metricRequests":8,"metricSteps":2696,"rows":2},"perTick":{"requests":10,"bytes":31682.2,"points":36,"steps":690,"metricRequests":8,"metricSteps":16,"providerMs":58.3,"rows":2,"refusals":0},"reloadFirstDataMs":131,"reloadSamplesMs":[856,131,128,122,133]}
```

Raw output, switched off:

```
{"label":"switched-off","build":"6350b0de","range":"1h","delay":0,"bursts":6,"warmup":3,"warmupSteps":[2650,2650,2650],"warmupRequests":[10,10,10],"burstSteps":[2650,2650,2650,2650,2650,2650],"burstRequests":[10,10,10,10,10,10],"warmupMetricSteps":[1928,1928,1928],"burstMetricSteps":[1928,1928,1928,1928,1928,1928],"firstLoad":{"requests":10,"bytes":250826,"points":4338,"providerMs":74.25921,"steps":2650,"metricRequests":8,"metricSteps":1928,"rows":0},"perTick":{"requests":10,"bytes":250764,"points":4338,"steps":2650,"metricRequests":8,"metricSteps":1928,"providerMs":92,"rows":0,"refusals":0},"reloadFirstDataMs":121,"reloadSamplesMs":[858,122,116,119,121]}
{"label":"switched-off","build":"6350b0de","range":"24h","delay":0,"bursts":6,"warmup":3,"warmupSteps":[2890,2890,2890],"warmupRequests":[10,10,10],"burstSteps":[2890,2890,2890,2890,2890,2890],"burstRequests":[10,10,10,10,10,10],"warmupMetricSteps":[2312,2312,2312],"burstMetricSteps":[2312,2312,2312,2312,2312,2312],"firstLoad":{"requests":10,"bytes":121528,"points":1785,"providerMs":63.970667999999996,"steps":2890,"metricRequests":8,"metricSteps":2312,"rows":1},"perTick":{"requests":10,"bytes":121415.2,"points":1784,"steps":2890,"metricRequests":8,"metricSteps":2312,"providerMs":70.6,"rows":1,"refusals":0},"reloadFirstDataMs":127,"reloadSamplesMs":[859,127,131,123,123]}
{"label":"switched-off","build":"6350b0de","range":"7d","delay":0,"bursts":6,"warmup":3,"warmupSteps":[3370,3370,3370],"warmupRequests":[10,10,10],"burstSteps":[3370,3370,3370,3370,3370,3370],"burstRequests":[10,10,10,10,10,10],"warmupMetricSteps":[2696,2696,2696],"burstMetricSteps":[2696,2696,2696,2696,2696,2696],"firstLoad":{"requests":10,"bytes":61255,"points":592,"providerMs":57.615542000000005,"steps":3370,"metricRequests":8,"metricSteps":2696,"rows":2},"perTick":{"requests":10,"bytes":61193.5,"points":592,"steps":3370,"metricRequests":8,"metricSteps":2696,"providerMs":87.7,"rows":2,"refusals":0},"reloadFirstDataMs":121,"reloadSamplesMs":[860,120,130,121,117]}
```

Per refresh, switched off against store on (means of six counted refreshes):

| Range | Metric steps off | Metric steps on | Change | Points off | Points on | Change | Bytes off | Bytes on | Change | Requests off | Requests on | 429s on | Reload ms off | Reload ms on |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| 1h | 1928 | 181 | -90.6% | 4338 | 407 | -90.6% | 250764 | 61030.7 | -75.7% | 10 | 18 | 0 | 121 | 130 |
| 24h | 2312 | 32 | -98.6% | 1784 | 72 | -96.0% | 121415.2 | 44118 | -63.7% | 10 | 18 | 0 | 127 | 123 |
| 7d | 2696 | 16 | -99.4% | 592 | 36 | -93.9% | 61193.5 | 31682.2 | -48.2% | 10 | 10 | 0 | 121 | 131 |

Metric steps per refresh with the store on, warm-up then counted:

- 1h: warm-up [1936, 2101, 180], counted [181, 181, 181, 181, 181, 181]; requests per counted refresh [18, 18, 18, 18, 18, 18]
- 24h: warm-up [2320, 2336, 32], counted [32, 32, 32, 32, 32, 32]; requests per counted refresh [18, 18, 18, 18, 18, 18]
- 7d: warm-up [2704, 2704, 16], counted [16, 16, 16, 16, 16, 16]; requests per counted refresh [10, 10, 10, 10, 10, 10]

Reading the numbers:

- Requested metric steps are the measure of provider work. They fall by about 91% on the 1h board and by 99% on the 24h and 7d boards. The 1h board keeps more because its step is 15 s, so the 300 s of provisional samples it reads again each refresh is 20 samples a query.
- Requests per refresh rise from 10 to 18 on the 1h and 24h boards: each of the eight metric queries becomes a tail request and a head request. On the 7d board a grid sample is provisional only for the first 300 s after each 1800 s grid line, so most refreshes send only the head and the count stays at 10. No request was refused.
- Two of the ten requests are a trace search and a records query. The store never touches them, which is why total bytes fall less than metric steps.
- Provider time per refresh is 60 to 100 ms in every run. This stack is local and synthetic, so it does not show a time saving; requested steps is the comparable figure.
- Reload to first data is unchanged, as expected: the series store does not survive a reload.

## After snapshots (commit 95dea27b)

The gallery stack is anonymous, and snapshots are saved only for a signed-in identity, so the reload gain is measured in the signed-in browser check instead of with the script above. `ui/e2e/insights-series-cache.e2e.mjs` runs the app against the reference environment with a query resolver it controls.

Command, run from `ui/` with the pinned Node first on PATH:

```
node e2e/run-insights.mjs e2e/insights-series-cache.e2e.mjs
```

Output on 2026-11-30:

```
PASS series store: 7 ticks, spans after tick 3: 300,300,300,300,300,300,300,300; stat 972
PASS snapshot paint: chart visible 2733 ms before the first answer; databases paprika-insights
chart box stale: {"x":229,"y":275.59375,"width":817,"height":186}
chart box live:  {"x":229,"y":275.59375,"width":817,"height":186}
PASS stale presentation: as-of label, pending attention, headers fit at 1512, 1024, 768 and 390
PASS switch off: spans 86400,86400; no database; URL keeps the switch
```

Reading the output:

- With each query answer held for 3 s, a reloaded time series was on screen 2.7 s before its first query answered. Without a snapshot the tile shows a placeholder for those 3 s.
- The chart's box is the same while it shows the saved result and after the live result lands, so the hand-off moves nothing.
- With ten-minute-old snapshots the tiles carry "as of HH:MM" and are not counted by the attention strip until live results settle. The check saves a screenshot at each of the four widths under `ui/artifacts/insights/series-cache/`.
- With `insightsCache=off` every request spans the full 24 hours and no snapshot database is created.
