# Dashboards as code

An Insights dashboard is one JSON document. You can keep it in a repository as
JSON or as YAML, check it without a server, and convert between the two with
the `paprika-insights` binary.

This guide covers what is built today: YAML and JSON sources, rows, `convert`
and `lint`. Comparing a set of files with a server and applying them, a
TypeScript package and a Terraform provider are designed in
`docs/superpowers/specs/2026-12-01-dashboards-as-code-design.md` and are not
built yet.

## What a source file holds

A `.json`, `.yaml` or `.yml` file holds one of:

- one dashboard;
- a bundle, which is the library file the console exports: an object with
  `kind: PaprikaDashboardLibrary`, `schemaVersion: 1`, a `dashboards` list and
  a `savedQueries` list;
- a list, each item a dashboard or a bundle;
- in YAML, several documents separated by `---`, each a dashboard or a bundle.

A directory is read recursively for those three extensions, in name order. Two
sources that define the same dashboard id, or the same saved query id, are an
error that names both files.

## YAML

The YAML reader accepts what the console's code panel accepts:

- YAML 1.2. `yes`, `no`, `on` and `off` are strings, and so is a date such as
  `2026-12-01`. Only `true` and `false` are booleans.
- A key may appear once in a mapping.
- These files are YAML 1.2. A YAML 1.1 tool, such as PyYAML, reads some plain
  words differently: `yes` and `on` as booleans, an unquoted date as a date, and
  the layout key `y` as `true`. Use a YAML 1.2 reader on them.
- Aliases (`*name`) are refused. Write the value again.
- A dashboard is at most 256 KiB.

A YAML dashboard has the same fields as the JSON one:

```yaml
schemaVersion: 1
id: checkout-health
title: Checkout health
timeRange: 6h
refreshInterval: 30
widgets:
  - id: request-rate
    title: Request rate
    type: stat
    providerId: prom-main
    query: sum(rate(http_requests_total{service="checkout"}[5m]))
    unit: req/s
    options:
      decimals: 1
      showSparkline: true
      sparklinePlacement: side
    layout: { x: 0, y: 0, w: 3, h: 2 }
```

## Rows

A source may give `rows` in place of a `layout` on each widget. A row places
its widgets, so there are no coordinates to work out:

```yaml
schemaVersion: 1
id: checkout-health
title: Checkout health
timeRange: 6h
refreshInterval: 30
rows:
  - h: 2
    widgets:
      - id: requests
        title: Request rate
        type: stat
        providerId: prom-main
        query: sum(rate(http_requests_total{service="checkout"}[5m]))
        unit: req/s
      - id: errors
        title: Error ratio
        type: stat
        providerId: prom-main
        query: sum(rate(http_requests_total{service="checkout",code=~"5.."}[5m])) / sum(rate(http_requests_total{service="checkout"}[5m])) * 100
        unit: "%"
  - widgets:
      - id: latency
        title: Latency
        type: timeseries
        span: 8
        providerId: prom-main
        query: histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="checkout"}[5m])))
        unit: s
      - id: by-route
        title: Requests by route
        type: bar
        span: 4
        providerId: prom-main
        query: sum by (route) (rate(http_requests_total{service="checkout"}[5m]))
        unit: req/s
```

Here the two stats take six columns each and two rows, and the second row starts
under them: the chart takes eight columns and the bars four, both four rows tall.

The rules:

- The grid has 12 columns. Rows run from the top down.
- A widget's `span` is the number of columns it takes, from 1 to 12. Widgets
  without `span` share the columns the spans leave. When the columns do not
  divide evenly, the leftmost widgets take one more.
- A widget's height is its own `h`, or else its row's `h`, or else 4. A row is
  as tall as its tallest widget.
- A widget in a row must not carry `layout`, and a dashboard has `rows` or
  `widgets`, not both.

Rows exist only in a source. Reading a source writes `layout` on every widget
and removes `rows`, `span` and `h`, so what is saved and what `convert` prints
is an ordinary dashboard.

## Convert

```sh
paprika-insights convert --to yaml dashboards/checkout.json
paprika-insights convert dashboards/checkout.yaml --to json --out checkout.json
cat checkout.yaml | paprika-insights convert --from yaml --to json -
```

- `--to` is `yaml` or `json`.
- `--from` is taken from the file's extension, and is required when the source
  is standard input (`-`).
- `--out` names a file to write. Without it the result goes to standard output.
  `convert` refuses to overwrite its own input.
- Flags may stand before or after the path.

Every dashboard is checked as a save would check it. If one has an error,
`convert` prints the findings to standard error, writes nothing and exits
with 1. Warnings are printed and do not stop it.

One dashboard prints as that dashboard. Anything more prints as a bundle.

The output keeps the order of the document's keys. YAML output never wraps a
line, and quotes a string only where YAML would otherwise read it as something
else.

## Lint

```sh
paprika-insights lint dashboards/
```

`lint` reads JSON and YAML sources, with or without rows, and reports the same
findings a save reports. It exits with 0 when no document has an error, 1 when
one does, and 2 when a path cannot be read.

## In the chart browser

**Insights → Chart types** shows every chart type with live examples. Beside
each example is its widget as JSON or as YAML, with a Copy button, ready to
paste into a source file.
