# Run all of Paprika with mock data

One command starts the whole of Paprika on one machine, with no cluster, account or live telemetry:

```sh
hack/local-stack.sh
```

`task local:up` runs the same script. It needs Go, Node and npm. Open <http://127.0.0.1:3100> when it says that the stack is ready.

The script does only what is still missing, so a second start takes seconds:

1. It installs the console's locked packages with `npm ci`. It downloads no browser.
2. It builds the console into `ui/out`, and builds it again when a file under `ui/` has changed.
3. It gets a Kubernetes API server and etcd. It uses `KUBEBUILDER_ASSETS` or `bin/k8s/<version>/` when either has them. Otherwise it builds both from source, at the versions pinned in `hack/local-dev/apiserver`, into `bin/k8s/`. That takes a few minutes, once.
4. It starts `hack/local-dev`. Arguments go there, for example `--listen 127.0.0.1:3200`.

`hack/local-stack.sh --prepare` stops before the last step.

## What is real and what is made up

The API server, the Kubernetes API, Insights, the alert evaluator, the stream and both MCP servers are the real ones. The applications, clusters, pods and runs are seeded, and Prometheus, Loki, Tempo and Pyroscope are answered by a mock that follows a simulated incident on `checkout-api`. Everything lives in the state directory (`/tmp/paprika-local`, or `--state-dir`) and is wiped at the next start.

There is no sign-in: whoever opens the console is the local operator. The stack listens on this machine only.

## Check the console without a browser

With the stack running:

```sh
task local:check                    # or: cd ui && node e2e/walk-console.mjs
task local:check -- --phone
task local:check -- --theme dark
```

It loads the compiled console page by page, follows its links, presses each tab, and exits non-zero when a page has a failed request, a thrown error, a value such as `NaN` or `undefined`, a control without a name, or no main heading. It runs the real bundle against the real API, but it has no layout, pointer or motion. Colour, spacing, overlap and hover still need a browser: `npm run test:e2e` and the suites in [Local dashboard design loop](local-dashboard-polish.md).
