"""Paprika's high-density showcases: four dashboards that paprika-charts added to show its chart work at once.

The Global & Regional Atlas (maps with borders, zoom and a locked view), Platform Command (a six-stat strip, density
heatmap, objectives, gauges in tables, waterfall traces, a monitor grid and a service flow), the FinOps & Kubernetes
Mesh (placement, spend maps, label themes and advisory cards) and the Signal Lab (the spikes, ramps, surges, steps,
oscillations and bimodal bursts of example-shapes.ts, with sparkline tables and click-and-drag zoom).

Most widgets read the Storefront's and the Kubernetes explorer's fixtures; this module adds the records behind the maps,
the FinOps tables and the Signal Lab, and the Signal Lab's shaped series. The tables at the end hold those figures as
paprika-charts wrote them, sparklines as their values. Every figure is invented. generate.py appends the entry this
module builds, after the fixtures of every other entry.

Against paprika-charts' hand-written entry, two things differ on purpose: the sample bundle carries no schemaVersion or
exportedAt (a library bundle has neither, and the round trip in catalog.contract.test.ts drops them), and the Go lint's
warnings are resolved: a stat that compares with an earlier window shows the activity icon instead of an arrow, and a
reference line that looked like a status colour takes the default reference colour instead of its hex.
"""
import json
from datetime import datetime, timedelta, timezone
from sample_kit import METRICS, TRACES, RECORDS, series, records

ID = 'paprika-showcase'
BOARD = {'atlas': 'example-paprika-atlas-command', 'ops': 'example-paprika-platform-command', 'finops': 'example-paprika-finops-mesh', 'lab': 'example-paprika-signal-lab'}
PROVIDER = {'metrics': METRICS, 'traces': TRACES, 'records': RECORDS}

def sparkline(values, minutes):
    """The JSON a sparkline cell reads: the values, one every so many minutes from 1 November 2026."""
    first = datetime(2026, 11, 1, tzinfo=timezone.utc)
    return json.dumps([{'timestamp': (first + timedelta(minutes=minutes * index)).strftime('%Y-%m-%dT%H:%M:%S.000Z'), 'value': value} for index, value in enumerate(values)], separators=(',', ':'))

def table(columns, rows, minutes=60):
    """Records whose sparkline columns (trend, sparkline) are given as lists of values."""
    spark = [index for index, column in enumerate(columns) if column[0] in ('trend', 'sparkline')]
    return records(columns, [[sparkline(value, minutes) if index in spark else value for index, value in enumerate(row)] for row in rows])

def shaped(rows): return [series(name, labels, base, **shape) for name, labels, base, shape in rows]

def fixtures():
    out = []
    for key, columns, rows, minutes in [('atlas_global_pops', GLOBAL_POPS_COLUMNS, GLOBAL_POPS, 60), ('atlas_us_pops', US_POPS_COLUMNS, US_POPS, 60),
            ('atlas_eu_origins', EU_ORIGINS_COLUMNS, EU_ORIGINS, 60), ('atlas_au_pops', AU_POPS_COLUMNS, AU_POPS, 60), ('atlas_na_spend', NA_SPEND_COLUMNS, NA_SPEND, 60),
            ('finops_treemap', FINOPS_DOMAINS_COLUMNS, FINOPS_DOMAINS, 60), ('finops_spend_table', FINOPS_SPEND_COLUMNS, FINOPS_SPEND, 60), ('finops_cards', FINOPS_ADVICE_COLUMNS, FINOPS_ADVICE, 60)]:
        out.append({'id': ID + '-' + key.replace('_', '-'), 'metric': 'paprika_example_' + key, 'records': table(columns, rows, minutes)})
    for key, rows in [('spikes', LAB_SPIKES), ('growth', LAB_GROWTH), ('dynamics', LAB_DYNAMICS), ('directional', LAB_DIRECTIONAL)]:
        out.append({'id': 'paprika-signal-lab-' + key, 'metric': 'paprika_example_signal_lab_' + key, 'series': shaped(rows)})
    for key, columns, rows in [('anatomy_table', LAB_ANATOMY_COLUMNS, LAB_ANATOMY), ('api_matrix', LAB_ROUTES_COLUMNS, LAB_ROUTES)]:
        out.append({'id': 'paprika-signal-lab-' + key.replace('_', '-'), 'metric': 'paprika_example_signal_lab_' + key, 'records': table(columns, rows, 30)})
    return out

def fixture_query(metric, **filters): return json.dumps({'fixture': metric, **({'filters': filters} if filters else {})}, separators=(',', ':'))

def widget(key, title, query, layout, type='timeseries', unit='', decimals=0, options=None, plugin=None, kind='metrics', config=None, description=None, drilldowns=None):
    x, y, w, h = layout
    item = {'id': key, 'title': title, **({'description': description} if description else {}), 'type': 'plugin' if plugin else type,
        **({'pluginId': plugin, 'dataKind': kind} if plugin else {}), 'providerId': PROVIDER[kind], 'query': query, 'unit': unit,
        **({'config': config or {}} if plugin else {}), 'options': {'showTooltip': True, 'decimals': decimals, **(options or {})},
        **({'drilldowns': drilldowns} if drilldowns else {}), 'layout': {'x': x, 'y': y, 'w': w, 'h': h}}
    return item

def stat(key, title, query, layout, icon, good, unit='', decimals=0, first=False, label_right=False, thresholds=None, opens=None):
    """A compact stat: a background sparkline, a change against the previous window, the first in the accent tone."""
    options = {'showSparkline': True, 'sparklinePlacement': 'background', 'statTone': 'accent' if first else 'subtle-fill',
        **({'statLabelPosition': 'top-right'} if label_right else {}), 'statIcon': icon, 'compare': {'window': 'previous', 'good': good},
        **({'thresholds': thresholds} if thresholds else {})}
    return widget(key, title, query, layout, type='stat', unit=unit, decimals=decimals, options=options, drilldowns=[opens] if opens else None)

def opens(key, title, board): return {'id': key, 'title': title, 'dashboardId': board, 'carryTimeRange': True}

def statuses(*bands): return [{'value': value, 'status': status} for value, status in bands]
def badge(column, **statuses_): return {'column': column, 'display': 'status-badge', 'mappings': [{'value': value, 'status': status} for value, status in statuses_.items()]}
def bar(column, *bands): return {'column': column, 'display': 'bar', 'min': 0, 'max': 100, 'unit': '%', 'thresholds': statuses(*bands)}
SPARKLINE_TABLE = {'recordSparklineStyle': 'smooth-area', 'recordStatusStyle': 'pill', 'cellSize': 'compact'}
MAP_POINTS = {'latitude': 'latitude', 'longitude': 'longitude', 'label': 'label', 'value': 'value', 'status': 'status'}
def map_view(style, region, zoom=6, states=False, locked=False):
    return {'mapStyle': style, 'mapRegion': region, 'mapZoomEnabled': not locked, **({} if locked else {'mapMaxZoom': zoom, 'mapInitialZoom': 1}),
        'mapShowCountryBorders': True, 'mapShowStateBorders': states, 'mapShowLabels': True}
def hexmap(value): return {'mode': 'map', 'latitude': 'latitude', 'longitude': 'longitude', 'label': 'label', 'value': value, 'aggregation': 'sum', 'radius': 14, 'maxRecords': 500}
DIRECTIONAL = {'directionLabel': 'direction', 'outboundValue': 'outbound', 'symmetricAxis': True, 'maxSeries': 2, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}
STACKED = {'display': 'area', 'maxSeries': 4, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}
FLOW = {'source': 'source', 'target': 'target', 'value': 'value', 'status': 'status'}
STOREFRONT = 'paprika_example_storefront_'

def atlas():
    traffic = STOREFRONT + 'edge_traffic'
    return ('Global & Regional Atlas · Edge Command', 'High-density cartographic command center showcasing configurable zoom & pan, real vector country & state borders, locked regional views, and live edge telemetry.',
        'Showcase/Geo & Maps', 30, [{'name': 'region', 'label': 'Edge Region', 'options': ['global', 'North America', 'Europe', 'Asia-Pacific', 'Oceania'], 'defaultValue': 'global'},
            {'name': 'tier', 'label': 'Traffic Tier', 'options': ['all', 'edge-waf', 'origin-shield', 'api-gateway'], 'defaultValue': 'all'}], [
        stat('atlas-kpi-inbound', 'Global Ingress', traffic + '{direction="inbound"}', (0, 0, 3, 2), 'activity', 'up', 'Mb/s', first=True, opens=opens('dd-platform-cmd', 'Open Platform Command', BOARD['ops'])),
        stat('atlas-kpi-outbound', 'Global Egress', traffic + '{direction="outbound"}', (3, 0, 3, 2), 'activity', 'up', 'Mb/s'),
        stat('atlas-kpi-blocked', 'WAF Blocked', STOREFRONT + 'edge_summary{stat="blocked"}', (6, 0, 3, 2), 'shield', 'down', 'req/s'),
        stat('atlas-kpi-connections', 'Active Edge PoPs', STOREFRONT + 'edge_summary{stat="connections"}', (9, 0, 3, 2), 'network', 'up',
            opens=opens('dd-storefront-edge', 'Edge & traffic detail', 'example-paprika-storefront-edge')),
        widget('atlas-map-global', 'Global Edge PoP Mesh · Interactive Zoom & Country Borders', fixture_query('paprika_example_atlas_global_pops'), (0, 2, 7, 6), unit='ms', plugin='connection-map', kind='records',
            config={**MAP_POINTS, 'display': 'density', 'showLocations': False, 'maxPoints': 200}, options=map_view('radar', 'global', zoom=8),
            description='Drag to pan, double-click or use +/- controls to inspect 36 global PoPs with vector country borders and zoom-aware labels.'),
        widget('atlas-map-us', 'United States Backbone · State Borders & Interactive Zoom', fixture_query('paprika_example_atlas_us_pops'), (7, 2, 5, 6), unit='ms', plugin='connection-map', kind='records',
            config={**MAP_POINTS, 'display': 'markers', 'showLocations': False, 'maxPoints': 100}, options=map_view('editorial', 'us', states=True),
            description='Focused on US PoPs with crisp vector state borders, two-letter state codes, and 6x interactive zoom.'),
        widget('atlas-hex-europe', 'Europe Request Density · Topo Hexmap & Country Borders', fixture_query('paprika_example_atlas_eu_origins'), (0, 8, 6, 6), unit='req/s', plugin='geo-heatmap', kind='records',
            config=hexmap('requests'), options={**map_view('topo', 'europe'), 'colorRamp': 'plasma'},
            description='Hex-binned traffic density across 34 European metros with topographic relief, country borders, and interactive zoom.'),
        widget('atlas-map-au-locked', 'Australia Regional PoPs · Locked Viewport & State Borders', fixture_query('paprika_example_atlas_au_pops'), (6, 8, 6, 6), unit='ms', plugin='connection-map', kind='records',
            config={**MAP_POINTS, 'display': 'markers', 'showLocations': False, 'maxPoints': 100}, options=map_view('editorial', 'au', states=True, locked=True),
            description='Demonstrates configurable map lock (mapZoomEnabled: false) with Australian state borders and labels.'),
        widget('atlas-pop-table', 'Global PoP Latency & Saturation Matrix', fixture_query('paprika_example_atlas_global_pops'), (0, 14, 7, 5), plugin='record-table', kind='records',
            config={'columns': ['label', 'region', 'value', 'load', 'trend', 'status'], 'pageSize': 8, 'density': 'compact', 'cellStyles': [
                bar('load', (0, 'ok'), (70, 'warning'), (82, 'critical')), {'column': 'trend', 'display': 'sparkline'}, badge('status', Healthy='ok', Elevated='warning', Degraded='critical')]},
            options={'recordGaugeMode': 'lcd', **SPARKLINE_TABLE}),
        widget('atlas-directional-traffic', 'Ingress vs Egress Bandwidth · SLA Thresholds', traffic, (7, 14, 5, 5), unit='Mb/s', plugin='directional-traffic', config=DIRECTIONAL,
            options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22, 'referenceLines': [{'value': 900, 'label': 'Burst cap'}]}),
        widget('atlas-request-pipeline', 'Global Request Routing Topology', fixture_query(STOREFRONT + 'request_path'), (0, 19, 8, 5), unit='req/s', plugin='pipeline-topology', kind='records',
            config=FLOW, options={'pipelineStyle': 'flow'}),
        widget('atlas-region-share', 'Regional Traffic Share', STOREFRONT + 'region_rate', (8, 19, 4, 5), unit='req/s', plugin='pie', options={'palette': 'ocean', 'pieHoverRaise': True, 'pieCallout': True}),
    ])

def ops():
    service = '{service={{service}}}'
    # The objective's query is the one paprika-charts wrote: its 5m, 1h and 30d windows (lint: slo.query-stale, info).
    scope = STOREFRONT + 'requests{service=~"checkout|payments|catalog|search|cart"'
    total, bad = scope + '}', scope + ',class="5xx"}'
    relabel = lambda expression, part, window: 'label_replace(label_replace(%s, "slo_part", "%s", "", ""), "slo_window", "%s", "", "")' % (expression, part, window)
    windows = []
    for window in ['5m', '1h', '30d']:
        all_ = 'sum by (service)(increase(%s[%s]))' % (total, window)
        windows += [relabel(all_, 'total', window), relabel('(sum by (service)(increase(%s[%s])) or (0 * %s))' % (bad, window, all_), 'bad', window)]
    return ('Platform Command · High-Density Ops', 'Ultra-dense SRE operations center combining a 6-KPI telemetry strip, latency heatmaps, custom SLO burn budgets, LCD gauge tables, waterfall traces, monitor grids, and service flow topology.',
        'Showcase/Operations', 15, [{'name': 'service', 'label': 'Service', 'options': ['checkout', 'payments', 'catalog', 'search', 'cart'], 'defaultValue': 'checkout'},
            {'name': 'env', 'label': 'Environment', 'options': ['prod', 'staging'], 'defaultValue': 'prod'}], [
        stat('ops-kpi-rps', 'Request Rate', STOREFRONT + 'request_rate' + service, (0, 0, 2, 2), 'activity', 'up', 'req/s', first=True, label_right=True, opens=opens('dd-atlas', 'Open Global Atlas', BOARD['atlas'])),
        stat('ops-kpi-err', '5xx Error Rate', STOREFRONT + 'error_ratio' + service, (2, 0, 2, 2), 'shield', 'down', '%', 2, label_right=True, thresholds=statuses((0, 'ok'), (.5, 'warning'), (1.5, 'critical'))),
        stat('ops-kpi-p95', 'p95 Latency', STOREFRONT + 'latency{service={{service}},quantile="p95"}', (4, 0, 2, 2), 'target', 'down', 'ms', label_right=True, thresholds=statuses((0, 'ok'), (180, 'warning'), (300, 'critical'))),
        stat('ops-kpi-cpu', 'CPU Saturation', STOREFRONT + 'cpu_saturation' + service, (6, 0, 2, 2), 'activity', 'down', '%', 1, label_right=True),
        stat('ops-kpi-replicas', 'Ready Replicas', STOREFRONT + 'replicas' + service, (8, 0, 2, 2), 'network', 'up', label_right=True, opens=opens('dd-finops', 'Inspect K8s & FinOps', BOARD['finops'])),
        stat('ops-kpi-queue', 'Work Queue', STOREFRONT + 'work_queue' + service, (10, 0, 2, 2), 'pie', 'down', 'jobs', label_right=True),
        widget('ops-traffic-stacked', 'Traffic by Response Class · Area Stack', STOREFRONT + 'requests' + service, (0, 2, 6, 4), unit='req/s', plugin='stacked-timeseries', config=STACKED,
            options={'palette': 'paprika', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .24, 'legendStats': True}),
        widget('ops-latency-heatmap', 'Latency Distribution · Viridis Density Heatmap', STOREFRONT + 'latency_bucket' + service, (6, 2, 6, 4), unit='req/s', plugin='distribution-heatmap',
            config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'req/s', 'colorScale': 'linear', 'maxBuckets': 9, 'maxColumns': 72}, options={'colorRamp': 'viridis'}),
        widget('ops-slo-summary', '30-Day Availability SLO & Burn Windows', ' or '.join(windows), (0, 6, 6, 4), unit='%', decimals=2, plugin='slo-summary',
            config={'objective': 99.9, 'period': '30d', 'total': total, 'bad': bad, 'burnAlerts': 'page', 'groupBy': 'service', 'maxRows': 5},
            options={'sloColors': {'ok': '#059669', 'warning': '#d97706', 'critical': '#e11d48', 'track': '#e5e7eb'}}),
        widget('ops-endpoint-table', 'Endpoint Latency · Inline LCD Bar Gauges', STOREFRONT + 'endpoint_latency' + service, (6, 6, 6, 4), type='table', unit='ms', decimals=1,
            options={'tableDisplay': 'lcd-gauge', 'cellSize': 'compact', 'thresholds': statuses((0, 'ok'), (140, 'warning'), (240, 'critical'))}),
        widget('ops-latency-percentiles', 'Latency Percentiles with SLA Threshold Lines', STOREFRONT + 'latency' + service, (0, 10, 7, 4), unit='ms',
            options={'palette': 'ember', 'display': 'line', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': True, 'lineWidth': 2,
                'referenceLines': [{'value': 180, 'label': 'p95 budget'}, {'value': 300, 'label': 'SLA breach'}]}),
        widget('ops-endpoint-share', 'Endpoint Call Distribution · Raised Callouts', STOREFRONT + 'endpoint_rate' + service, (7, 10, 5, 4), unit='req/s', plugin='pie',
            options={'palette': 'paprika', 'pieHoverRaise': True, 'pieCallout': True}),
        widget('ops-waterfall-traces', 'Slow Distributed Traces · Waterfall Timeline', '{ resource.paprika.fixture = "' + STOREFRONT + 'traces" && resource.service.name = {{service}} }', (0, 14, 8, 5),
            type='traces', unit='ms', decimals=1, kind='traces', options={'traceView': 'waterfall', 'traceColorMode': 'duration'}),
        widget('ops-incident-calendar', 'Incident Thermal Calendar', fixture_query(STOREFRONT + 'incident_history', kind='incident'), (8, 14, 4, 5), unit='min', plugin='incident-calendar', kind='records',
            config={'date': 'started', 'value': 'duration', 'label': 'title', 'status': 'severity', 'aggregation': 'sum', 'months': 2}, options={'colorRamp': 'thermal'}),
        widget('ops-monitor-grid', 'Fleet Synthetic Monitor Matrix (180 Checks)', STOREFRONT + 'monitor_up', (0, 19, 12, 3), plugin='status-grid', config={'maxSeries': 180},
            options={'cellSize': 'compact', 'maxFields': 3, 'thresholds': [{'value': 0, 'status': 'critical', 'label': 'Down'}, {'value': 1, 'status': 'ok', 'label': 'Healthy'}]}),
        widget('ops-service-flow', 'Live Service Dependency Flow', fixture_query(STOREFRONT + 'request_path'), (0, 22, 12, 5), unit='req/s', plugin='pipeline-topology', kind='records',
            config=FLOW, options={'pipelineStyle': 'flow'}),
    ])

def finops():
    summary = 'paprika_example_kubernetes_cluster_summary'
    return ('FinOps & Kubernetes Mesh · Capacity & Spend', 'High-density cluster capacity, North American regional cloud spend hexmap with state/province borders, workload placement, resource comparison themes, and actionable FinOps cards.',
        'Showcase/Kubernetes & FinOps', 60, [{'name': 'namespace', 'label': 'Namespace', 'defaultValue': 'payments',
            'source': {'type': 'labelValues', 'providerId': METRICS, 'label': 'namespace', 'selector': 'paprika_example_kubernetes_pod_ready', 'limit': 100}}], [
        stat('finops-kpi-nodes', 'Nodes Not Ready', summary + '{stat="nodes-not-ready"}', (0, 0, 3, 2), 'shield', 'down', first=True,
            opens=opens('dd-k8s-cluster', 'Open K8s Cluster Explorer', 'example-paprika-kubernetes-cluster')),
        stat('finops-kpi-pods', 'Nodes Ready', summary + '{stat="pods-running"}', (3, 0, 3, 2), 'network', 'up'),
        stat('finops-kpi-cpu', 'Pods Pending', summary + '{stat="pods-pending"}', (6, 0, 3, 2), 'activity', 'down', decimals=1),
        stat('finops-kpi-mem', 'CPU Reserved', summary + '{stat="cpu-reserved"}', (9, 0, 3, 2), 'pie', 'down', '%', 1, opens=opens('dd-ops-cmd', 'Open Platform Command', BOARD['ops'])),
        widget('finops-k8s-placement', 'Workload Placement · Grouped by Availability Zone (Memory)', 'paprika_example_kubernetes_placement', (0, 2, 6, 6), unit='GiB', decimals=2, plugin='kubernetes-placement',
            config={'resource': 'memory', 'groupBy': 'zone', 'colorBy': 'namespace', 'maxNodes': 8}, options={'palette': 'ocean'}),
        widget('finops-na-spend-map', 'North America Cloud Spend · State & Province Borders', fixture_query('paprika_example_atlas_na_spend'), (6, 2, 6, 6), unit='USD', plugin='geo-heatmap', kind='records',
            config=hexmap('spend'), options={**map_view('editorial', 'north-america', states=True), 'colorRamp': 'emerald'},
            description='Interactive zoomable hexmap covering US states & Canadian provinces with country + sub-national borders.'),
        widget('finops-fleet-bars', 'Fleet CPU vs Memory Efficiency · Badge Pills Theme', 'paprika_example_kubernetes_workload_fleet', (0, 8, 7, 6), decimals=2, plugin='kubernetes-resource-bars',
            config={'groupLabel': 'service', 'labelTheme': 'badge-pills', 'maxGroups': 8, 'showLimits': True, 'showValues': True}, options={'resourceLabelTheme': 'badge-pills'}),
        widget('finops-cost-treemap', 'Monthly Cloud Spend by Domain · Emerald Ramp', fixture_query('paprika_example_finops_treemap'), (7, 8, 5, 6), unit='USD', plugin='record-treemap', kind='records',
            config={'label': 'workload', 'group': 'domain', 'value': 'monthly_usd', 'colorField': 'efficiency', 'colorMin': 50, 'colorMax': 95}, options={'colorRamp': 'emerald', 'treemapSizeBy': 'value'}),
        widget('finops-spend-table', 'Workload Cost & Utilization · Inline Gradient Bar Gauges', fixture_query('paprika_example_finops_spend_table'), (0, 14, 7, 6), plugin='record-table', kind='records',
            config={'columns': ['service', 'region', 'monthly_usd', 'utilization', 'trend', 'status'], 'pageSize': 10, 'density': 'compact', 'cellStyles': [
                bar('utilization', (0, 'critical'), (55, 'warning'), (75, 'ok')), {'column': 'trend', 'display': 'sparkline'}, badge('status', Optimal='ok', Review='warning', Overprovisioned='critical')]},
            options={'recordGaugeMode': 'gradient', **SPARKLINE_TABLE}),
        widget('finops-advisory-cards', 'Savings Recommendations · Featured Advisory Cards', fixture_query('paprika_example_finops_cards'), (7, 14, 5, 6), unit='USD', plugin='record-list', kind='records',
            config={'title': 'title', 'subtitle': 'subtitle', 'body': 'detail', 'metric': 'savings', 'status': 'status', 'emoji': 'emoji'},
            options={'recordCardStyle': 'featured', 'recordCardMedia': 'emoji', 'palette': 'forest'}),
        widget('finops-throttle-matrix', 'Namespace CPU Throttling · Thermal Matrix', 'paprika_example_kubernetes_cpu_throttling{namespace={{namespace}}}', (0, 20, 12, 4), unit='%', decimals=1,
            plugin='kubernetes-throttle-matrix', config={'groupLabel': 'pod', 'rows': 6, 'ceiling': 50}, options={'colorRamp': 'thermal', 'cellSize': 'compact'}),
    ])

def lab():
    lab_ = 'paprika_example_signal_lab_'
    return ('Signal Patterns & Brush Zoom Lab', 'Interactive telemetry showcase with burst spikes, linear ramps, exponential surges, step-changes, autoscaler oscillations, rich multi-pattern sparkline tables, and click-and-drag chart zoom.',
        'Showcase/Signals & Tables', 0, [{'name': 'pattern', 'label': 'Signal Focus', 'options': ['all', 'spikes', 'exponential', 'linear', 'oscillating'], 'defaultValue': 'all'}], [
        stat('lab-kpi-spikes', 'Peak Spike Rate', lab_ + 'spikes{route="/checkout"}', (0, 0, 3, 2), 'activity', 'up', 'req/s', first=True, label_right=True, opens=opens('dd-ops', 'Open Platform Command', BOARD['ops'])),
        stat('lab-kpi-exp', 'Exponential Surge', lab_ + 'growth{series="exponential-surge"}', (3, 0, 3, 2), 'activity', 'down', 'req/s', label_right=True,
            thresholds=statuses((0, 'ok'), (450, 'warning'), (750, 'critical'))),
        stat('lab-kpi-linear', 'Linear Ramp Load', lab_ + 'growth{series="linear-ramp"}', (6, 0, 3, 2), 'target', 'up', 'req/s', label_right=True),
        stat('lab-kpi-osc', 'Oscillation Band', lab_ + 'dynamics{series="autoscaler-osc"}', (9, 0, 3, 2), 'network', 'down', 'req/s', label_right=True, opens=opens('dd-atlas', 'Open Global Atlas', BOARD['atlas'])),
        widget('lab-ts-spikes', 'Request Spikes & Burst Decay · Click & Drag to Zoom', lab_ + 'spikes', (0, 2, 6, 5), unit='req/s',
            options={'palette': 'paprika', 'display': 'area', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': True, 'fillOpacity': .16, 'lineWidth': 2,
                'referenceLines': [{'value': 1600, 'label': 'Autoscale trigger'}, {'value': 2600, 'label': 'Burst ceiling'}]},
            description='Drag horizontally across any spike to zoom in on high-frequency burst decay & noise; click Reset zoom to restore.'),
        widget('lab-ts-growth', 'Exponential Runaway vs Linear Ramp vs Step-Change · Drag to Zoom', lab_ + 'growth', (6, 2, 6, 5), unit='req/s',
            options={'palette': 'vivid', 'display': 'line', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': True, 'lineWidth': 2.2,
                'referenceLines': [{'value': 650, 'label': 'Soft limit', 'color': '#0e7490'}]},
            description='Compare exponential growth, noisy linear ramp, and damped canary step shifts — click and drag to inspect any slice.'),
        widget('lab-anatomy-table', 'Signal Pattern Anatomy · 14 Noisy Waveforms, LCD Gauges & Severity', fixture_query(lab_ + 'anatomy_table'), (0, 7, 12, 6), decimals=1, plugin='record-table', kind='records',
            config={'columns': ['pattern', 'domain', 'sparkline', 'baseline', 'peak', 'noise_pct', 'saturation', 'status'], 'pageSize': 14, 'density': 'compact', 'cellStyles': [
                {'column': 'sparkline', 'display': 'sparkline'}, bar('saturation', (0, 'ok'), (65, 'warning'), (82, 'critical')),
                badge('status', Healthy='ok', Elevated='info', Warning='warning', Critical='critical')]},
            options={'recordGaugeMode': 'lcd', **SPARKLINE_TABLE},
            description='Every row pairs a distinct mathematical waveform sparkline (spikes, linear, exponential, bimodal, sawtooth, oscillation) with inline LCD load gauges.'),
        widget('lab-stacked-dynamics', 'Autoscaler Oscillation, Bimodal Bursts & Heap Sawtooth · Drag to Zoom', lab_ + 'dynamics', (0, 13, 7, 5), unit='req/s', plugin='stacked-timeseries', config=STACKED,
            options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .28},
            description='Stacked area view of harmonic oscillation, bimodal bursts, and GC sawtooth waves — drag directly across the plot to zoom.'),
        widget('lab-directional-mix', 'Spike Ingress vs Exponential Egress · Drag to Zoom', lab_ + 'directional', (7, 13, 5, 5), unit='Mb/s', plugin='directional-traffic', config=DIRECTIONAL,
            options={'palette': 'ember', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22, 'referenceLines': [{'value': 1100, 'label': 'Ingress cap'}]}),
        widget('lab-api-matrix', 'API Route Telemetry Matrix · 16 Endpoints with Gradient Gauges & Risk Segments', fixture_query(lab_ + 'api_matrix'), (0, 18, 8, 6), plugin='record-table', kind='records',
            config={'columns': ['route', 'service', 'shape', 'trend', 'rps', 'p99', 'load', 'anomaly', 'status'], 'pageSize': 10, 'density': 'compact', 'cellStyles': [
                {'column': 'trend', 'display': 'sparkline'}, bar('load', (0, 'ok'), (65, 'warning'), (82, 'critical')),
                {'column': 'anomaly', 'display': 'bar-segments', 'min': 0, 'max': 100, 'segments': 5, 'barColorMode': 'value', 'thresholds': statuses((0, 'ok'), (45, 'warning'), (75, 'critical'))},
                badge('status', Healthy='ok', Warning='warning', Critical='critical')]},
            options={'recordGaugeMode': 'gradient', **SPARKLINE_TABLE},
            description='Full-width operational demo table pairing live sparklines, inline gradient capacity bars, 5-segment anomaly meters, and state badges.'),
        widget('lab-live-summary-table', 'Live Signal Peak & Spread · Inline LCD Metric Table', lab_ + 'growth', (8, 18, 4, 6), type='table', unit='req/s',
            options={'tableDisplay': 'lcd-gauge', 'cellSize': 'compact', 'thresholds': statuses((0, 'ok'), (400, 'warning'), (700, 'critical'))}),
    ])

def build():
    """The library entry and its fixtures. The widgets write their queries; there are no saved queries and no coverage."""
    dashboards = [{'schemaVersion': 1, 'id': BOARD[name], 'title': title, 'description': description, 'folder': folder, 'timeRange': '6h', 'refreshInterval': refresh, 'variables': variables, 'widgets': widgets}
        for name, (title, description, folder, refresh, variables, widgets) in [('atlas', atlas()), ('ops', ops()), ('finops', finops()), ('lab', lab())]]
    entry = {'id': ID, 'title': 'Paprika High-Density Showcases', 'project': 'paprika',
        'description': 'Four high-density command dashboards highlighting configurable map zoom/pan, real country & state borders, signal waveforms with noise (spikes, linear, exponential, bimodal), click-and-drag chart zoom, inline LCD/gradient gauges, waterfall traces, and Kubernetes/FinOps telemetry.',
        'source': {'revision': 'showcase-v1', 'paths': ['dashboards/showcase']},
        'sample': {'dashboards': dashboards, 'savedQueries': []},
        'liveStatus': 'unavailable',
        'providers': [{'id': METRICS, 'name': 'Sample metrics', 'type': 'prometheus', 'capabilities': ['metrics']}, {'id': TRACES, 'name': 'Sample traces', 'type': 'tempo', 'capabilities': ['traces']},
            {'id': RECORDS, 'name': 'Sample application records', 'type': 'shorted', 'capabilities': ['records']}],
        'coverage': [], 'limitations': []}
    return entry, fixtures()

# --- Figures ------------------------------------------------------------------------------------------------------------
# PoPs, metros and clusters: name, area, latitude, longitude and readings; a trend is hourly, a Signal Lab waveform half-hourly.

GLOBAL_POPS_COLUMNS = [('label', 'PoP', 'string'), ('region', 'Region', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('value', 'p95 Latency', 'number', 'ms'), ('rps', 'Traffic', 'number', 'req/s'), ('load', 'Saturation', 'number', '%'), ('trend', '1h Trend', 'string'), ('status', 'Status', 'string')]
GLOBAL_POPS = [
    ("IAD-01 Ashburn", "North America", 39.04, -77.49, 14, 18420, 62, [12, 13, 14, 15, 14, 13, 14], "Healthy"),
    ("SJC-02 San Jose", "North America", 37.34, -121.89, 16, 15210, 58, [14, 15, 16, 17, 16, 15, 16], "Healthy"),
    ("ORD-01 Chicago", "North America", 41.88, -87.63, 19, 11850, 51, [17, 18, 19, 20, 19, 18, 19], "Healthy"),
    ("DFW-02 Dallas", "North America", 32.78, -96.8, 22, 10430, 54, [20, 21, 22, 23, 22, 21, 22], "Healthy"),
    ("SEA-01 Seattle", "North America", 47.61, -122.33, 15, 8920, 44, [13, 14, 15, 15, 14, 15, 15], "Healthy"),
    ("YYZ-01 Toronto", "North America", 43.65, -79.38, 21, 7640, 48, [19, 20, 21, 22, 21, 20, 21], "Healthy"),
    ("YVR-01 Vancouver", "North America", 49.28, -123.12, 18, 5120, 39, [16, 17, 18, 19, 18, 17, 18], "Healthy"),
    ("MEX-01 Mexico City", "North America", 19.43, -99.13, 44, 6280, 71, [38, 41, 43, 46, 45, 43, 44], "Elevated"),
    ("LHR-01 London", "Europe", 51.51, -0.13, 13, 19650, 66, [11, 12, 13, 14, 13, 12, 13], "Healthy"),
    ("FRA-02 Frankfurt", "Europe", 50.11, 8.68, 15, 17320, 69, [13, 14, 15, 16, 15, 14, 15], "Healthy"),
    ("AMS-01 Amsterdam", "Europe", 52.37, 4.9, 14, 14880, 61, [12, 13, 14, 15, 14, 13, 14], "Healthy"),
    ("CDG-01 Paris", "Europe", 48.86, 2.35, 17, 12940, 57, [15, 16, 17, 18, 17, 16, 17], "Healthy"),
    ("DUB-01 Dublin", "Europe", 53.35, -6.26, 18, 9410, 49, [16, 17, 18, 18, 17, 18, 18], "Healthy"),
    ("MAD-01 Madrid", "Europe", 40.42, -3.7, 24, 8130, 53, [22, 23, 24, 25, 24, 23, 24], "Healthy"),
    ("ARN-01 Stockholm", "Europe", 59.33, 18.07, 19, 6420, 42, [17, 18, 19, 20, 19, 18, 19], "Healthy"),
    ("WAW-01 Warsaw", "Europe", 52.23, 21.01, 29, 5890, 64, [24, 26, 28, 30, 29, 28, 29], "Healthy"),
    ("MXP-01 Milan", "Europe", 45.46, 9.19, 23, 7250, 56, [21, 22, 23, 24, 23, 22, 23], "Healthy"),
    ("ZRH-01 Zurich", "Europe", 47.37, 8.54, 16, 6180, 45, [14, 15, 16, 17, 16, 15, 16], "Healthy"),
    ("NRT-01 Tokyo", "Asia-Pacific", 35.68, 139.69, 17, 16540, 68, [15, 16, 17, 18, 17, 16, 17], "Healthy"),
    ("SIN-01 Singapore", "Asia-Pacific", 1.35, 103.82, 21, 14920, 74, [18, 19, 20, 22, 21, 20, 21], "Elevated"),
    ("ICN-01 Seoul", "Asia-Pacific", 37.57, 126.98, 19, 11240, 59, [17, 18, 19, 20, 19, 18, 19], "Healthy"),
    ("HKG-01 Hong Kong", "Asia-Pacific", 22.32, 114.17, 25, 9870, 63, [22, 23, 24, 26, 25, 24, 25], "Healthy"),
    ("BOM-01 Mumbai", "Asia-Pacific", 19.08, 72.88, 52, 12410, 86, [41, 44, 48, 55, 53, 51, 52], "Degraded"),
    ("BLR-01 Bengaluru", "Asia-Pacific", 12.97, 77.59, 39, 9320, 76, [33, 35, 37, 40, 39, 38, 39], "Elevated"),
    ("SYD-01 Sydney", "Oceania", -33.87, 151.21, 16, 8740, 52, [14, 15, 16, 17, 16, 15, 16], "Healthy"),
    ("MEL-01 Melbourne", "Oceania", -37.81, 144.96, 18, 6810, 47, [16, 17, 18, 19, 18, 17, 18], "Healthy"),
    ("AKL-01 Auckland", "Oceania", -36.85, 174.76, 26, 3940, 41, [23, 24, 25, 27, 26, 25, 26], "Healthy"),
    ("GRU-01 Sao Paulo", "South America", -23.55, -46.63, 48, 8620, 82, [39, 42, 45, 51, 49, 47, 48], "Degraded"),
    ("SCL-01 Santiago", "South America", -33.45, -70.67, 34, 4210, 55, [30, 32, 33, 35, 34, 33, 34], "Healthy"),
    ("BOG-01 Bogota", "South America", 4.71, -74.07, 41, 3890, 68, [36, 38, 40, 43, 42, 40, 41], "Elevated"),
    ("EZE-01 Buenos Aires", "South America", -34.6, -58.38, 38, 4510, 61, [34, 36, 37, 39, 38, 37, 38], "Elevated"),
    ("JNB-01 Johannesburg", "Africa", -26.2, 28.05, 46, 4820, 73, [40, 42, 44, 48, 47, 45, 46], "Elevated"),
    ("CPT-01 Cape Town", "Africa", -33.92, 18.42, 42, 3410, 58, [37, 39, 41, 43, 42, 41, 42], "Elevated"),
    ("LOS-01 Lagos", "Africa", 6.52, 3.38, 58, 3960, 84, [49, 52, 56, 61, 59, 57, 58], "Degraded"),
    ("DXB-01 Dubai", "Middle East", 25.2, 55.27, 31, 7840, 65, [28, 29, 30, 32, 31, 30, 31], "Healthy"),
    ("TLV-01 Tel Aviv", "Middle East", 32.09, 34.78, 28, 5120, 53, [25, 26, 27, 29, 28, 27, 28], "Healthy"),
]
US_POPS_COLUMNS = [('label', 'US PoP', 'string'), ('state', 'State', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('value', 'p95 Latency', 'number', 'ms'), ('status', 'Status', 'string')]
US_POPS = [
    ("Ashburn IAD-01", "VA", 39.04, -77.49, 11, "Healthy"),
    ("Newark EWR-01", "NJ", 40.73, -74.17, 12, "Healthy"),
    ("New York LGA-02", "NY", 40.71, -74.01, 13, "Healthy"),
    ("Boston BOS-01", "MA", 42.36, -71.06, 14, "Healthy"),
    ("Philadelphia PHL-01", "PA", 39.95, -75.17, 15, "Healthy"),
    ("Baltimore BWI-01", "MD", 39.29, -76.61, 14, "Healthy"),
    ("Charlotte CLT-01", "NC", 35.23, -80.84, 17, "Healthy"),
    ("Atlanta ATL-01", "GA", 33.75, -84.39, 18, "Healthy"),
    ("Miami MIA-01", "FL", 25.76, -80.19, 24, "Elevated"),
    ("Tampa TPA-01", "FL", 27.95, -82.46, 21, "Healthy"),
    ("Nashville BNA-01", "TN", 36.16, -86.78, 19, "Healthy"),
    ("Columbus CMH-01", "OH", 39.96, -83, 16, "Healthy"),
    ("Detroit DTW-01", "MI", 42.33, -83.05, 18, "Healthy"),
    ("Chicago ORD-01", "IL", 41.88, -87.63, 15, "Healthy"),
    ("Minneapolis MSP-01", "MN", 44.98, -93.27, 20, "Healthy"),
    ("Kansas City MCI-01", "MO", 39.1, -94.58, 22, "Healthy"),
    ("New Orleans MSY-01", "LA", 29.95, -90.07, 27, "Elevated"),
    ("Dallas DFW-01", "TX", 32.78, -96.8, 17, "Healthy"),
    ("Houston IAH-01", "TX", 29.76, -95.37, 23, "Elevated"),
    ("Austin AUS-01", "TX", 30.27, -97.74, 18, "Healthy"),
    ("Denver DEN-01", "CO", 39.74, -104.99, 19, "Healthy"),
    ("Salt Lake SLC-01", "UT", 40.76, -111.89, 20, "Healthy"),
    ("Phoenix PHX-01", "AZ", 33.45, -112.07, 26, "Elevated"),
    ("Las Vegas LAS-01", "NV", 36.17, -115.14, 21, "Healthy"),
    ("Los Angeles LAX-01", "CA", 34.05, -118.24, 14, "Healthy"),
    ("San Jose SJC-01", "CA", 37.34, -121.89, 12, "Healthy"),
    ("Portland PDX-01", "OR", 45.52, -122.68, 15, "Healthy"),
    ("Seattle SEA-01", "WA", 47.61, -122.33, 13, "Healthy"),
]
EU_ORIGINS_COLUMNS = [('label', 'Metro', 'string'), ('country', 'Country', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('requests', 'Requests/s', 'number', 'req/s')]
EU_ORIGINS = [
    ("London", "UK", 51.51, -0.13, 19400),
    ("Manchester", "UK", 53.48, -2.24, 6800),
    ("Edinburgh", "UK", 55.95, -3.19, 4100),
    ("Dublin", "IE", 53.35, -6.26, 7400),
    ("Paris", "FR", 48.86, 2.35, 16200),
    ("Lyon", "FR", 45.76, 4.84, 5200),
    ("Marseille", "FR", 43.3, 5.37, 4600),
    ("Amsterdam", "NL", 52.37, 4.9, 14800),
    ("Rotterdam", "NL", 51.92, 4.48, 6900),
    ("Brussels", "BE", 50.85, 4.35, 7300),
    ("Frankfurt", "DE", 50.11, 8.68, 18900),
    ("Berlin", "DE", 52.52, 13.41, 13600),
    ("Munich", "DE", 48.14, 11.58, 11200),
    ("Hamburg", "DE", 53.55, 9.99, 8400),
    ("Zurich", "CH", 47.37, 8.54, 8900),
    ("Geneva", "CH", 46.2, 6.14, 4800),
    ("Vienna", "AT", 48.21, 16.37, 6700),
    ("Prague", "CZ", 50.08, 14.44, 6100),
    ("Warsaw", "PL", 52.23, 21.01, 9400),
    ("Krakow", "PL", 50.06, 19.94, 5100),
    ("Stockholm", "SE", 59.33, 18.07, 8600),
    ("Gothenburg", "SE", 57.71, 11.97, 3900),
    ("Oslo", "NO", 59.91, 10.75, 5800),
    ("Copenhagen", "DK", 55.68, 12.57, 7100),
    ("Helsinki", "FI", 60.17, 24.94, 5400),
    ("Madrid", "ES", 40.42, -3.7, 11800),
    ("Barcelona", "ES", 41.39, 2.17, 9900),
    ("Lisbon", "PT", 38.72, -9.14, 5600),
    ("Milan", "IT", 45.46, 9.19, 12400),
    ("Rome", "IT", 41.9, 12.5, 8800),
    ("Bologna", "IT", 44.49, 11.34, 4900),
    ("Budapest", "HU", 47.5, 19.04, 5300),
    ("Bucharest", "RO", 44.43, 26.1, 4700),
    ("Athens", "GR", 37.98, 23.73, 4200),
]
AU_POPS_COLUMNS = [('label', 'AU PoP', 'string'), ('state', 'State', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('value', 'p95 Latency', 'number', 'ms'), ('status', 'Status', 'string')]
AU_POPS = [
    ("Sydney SYD-01", "NSW", -33.87, 151.21, 11, "Healthy"),
    ("Sydney SYD-02", "NSW", -33.92, 151.18, 13, "Healthy"),
    ("Newcastle NTL-01", "NSW", -32.93, 151.78, 16, "Healthy"),
    ("Canberra CBR-01", "ACT", -35.28, 149.13, 14, "Healthy"),
    ("Melbourne MEL-01", "VIC", -37.81, 144.96, 12, "Healthy"),
    ("Geelong AVV-01", "VIC", -38.15, 144.36, 15, "Healthy"),
    ("Brisbane BNE-01", "QLD", -27.47, 153.03, 15, "Healthy"),
    ("Gold Coast OOL-01", "QLD", -28, 153.43, 17, "Healthy"),
    ("Townsville TSV-01", "QLD", -19.26, 146.82, 26, "Elevated"),
    ("Cairns CNS-01", "QLD", -16.92, 145.77, 29, "Elevated"),
    ("Adelaide ADL-01", "SA", -34.93, 138.6, 18, "Healthy"),
    ("Perth PER-01", "WA", -31.95, 115.86, 22, "Healthy"),
    ("Bunbury BBY-01", "WA", -33.33, 115.64, 25, "Elevated"),
    ("Hobart HBA-01", "TAS", -42.88, 147.33, 21, "Healthy"),
    ("Launceston LST-01", "TAS", -41.44, 147.14, 20, "Healthy"),
    ("Darwin DRW-01", "NT", -12.46, 130.84, 34, "Degraded"),
]
NA_SPEND_COLUMNS = [('label', 'Cluster', 'string'), ('region', 'Region', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('spend', 'Monthly Spend', 'number', 'USD')]
NA_SPEND = [
    ("us-east-1a Ashburn", "VA", 39.04, -77.49, 48200),
    ("us-east-1b Ashburn", "VA", 38.92, -77.22, 41600),
    ("us-east-2a Columbus", "OH", 39.96, -83, 29400),
    ("us-west-2a Boardman", "OR", 45.84, -119.7, 36800),
    ("us-west-1a San Jose", "CA", 37.34, -121.89, 32100),
    ("us-central-1a Council Bluffs", "IA", 41.26, -95.86, 27500),
    ("us-south-1a Dallas", "TX", 32.78, -96.8, 24900),
    ("us-east-4a Moncks Corner", "SC", 33.2, -80.01, 18400),
    ("us-west-3a Salt Lake", "UT", 40.76, -111.89, 15200),
    ("us-west-4a Las Vegas", "NV", 36.17, -115.14, 14800),
    ("us-east-5a Boston", "MA", 42.36, -71.06, 19600),
    ("us-midwest-1 Chicago", "IL", 41.88, -87.63, 23100),
    ("us-south-2 Atlanta", "GA", 33.75, -84.39, 17900),
    ("us-west-5 Los Angeles", "CA", 34.05, -118.24, 21800),
    ("us-west-6 Seattle", "WA", 47.61, -122.33, 25400),
    ("us-south-3 Miami", "FL", 25.76, -80.19, 13400),
    ("us-mountain-1 Denver", "CO", 39.74, -104.99, 16100),
    ("us-southwest-1 Phoenix", "AZ", 33.45, -112.07, 14200),
    ("ca-central-1 Montreal", "QC", 45.5, -73.57, 22400),
    ("ca-central-2 Toronto", "ON", 43.65, -79.38, 26800),
    ("ca-west-1 Calgary", "AB", 51.05, -114.07, 14900),
    ("ca-west-2 Vancouver", "BC", 49.28, -123.12, 16500),
    ("mx-central-1 Queretaro", "MX", 20.59, -100.39, 11800),
]
FINOPS_DOMAINS_COLUMNS = [('workload', 'Workload', 'string'), ('domain', 'Domain', 'string'), ('monthly_usd', 'Monthly Spend', 'number', 'USD'), ('efficiency', 'Efficiency', 'number', '%')]
FINOPS_DOMAINS = [
    ("checkout-api", "Core Commerce", 38400, 88),
    ("payments-ledger", "Core Commerce", 31200, 91),
    ("search-indexer", "Discovery", 42900, 64),
    ("recommendation-gpu", "ML & Inference", 56800, 72),
    ("embedding-workers", "ML & Inference", 28500, 58),
    ("edge-waf-envoy", "Edge & Ingress", 24600, 84),
    ("cdn-origin-shield", "Edge & Ingress", 19800, 89),
    ("postgres-primary", "Data Platform", 44200, 81),
    ("clickhouse-analytics", "Data Platform", 36100, 67),
    ("kafka-event-bus", "Data Platform", 29300, 79),
    ("otel-collector", "Observability", 18700, 62),
    ("tempo-trace-store", "Observability", 14900, 74),
]
FINOPS_SPEND_COLUMNS = [('service', 'Workload', 'string'), ('region', 'Region', 'string'), ('monthly_usd', 'Monthly Cost', 'number', 'USD'), ('utilization', 'CPU/Mem Util', 'number', '%'), ('trend', '14d Burn', 'string'), ('rightsize', 'Headroom', 'number', '%'), ('status', 'Posture', 'string')]
FINOPS_SPEND = [
    ("recommendation-gpu", "us-east-1", 56800, 72, [48, 50, 52, 54, 55, 56, 57], 28, "Review"),
    ("postgres-primary", "us-east-1", 44200, 84, [42, 43, 43, 44, 44, 44, 44], 16, "Optimal"),
    ("search-indexer", "us-west-2", 42900, 46, [36, 38, 40, 41, 42, 43, 43], 54, "Overprovisioned"),
    ("checkout-api", "us-east-1", 38400, 81, [35, 36, 37, 37, 38, 38, 38], 19, "Optimal"),
    ("clickhouse-analytics", "ca-central-1", 36100, 58, [30, 31, 33, 34, 35, 36, 36], 42, "Review"),
    ("payments-ledger", "us-east-1", 31200, 89, [30, 30, 31, 31, 31, 31, 31], 11, "Optimal"),
    ("kafka-event-bus", "us-east-2", 29300, 76, [27, 28, 28, 29, 29, 29, 29], 24, "Optimal"),
    ("embedding-workers", "us-west-2", 28500, 39, [22, 24, 25, 26, 27, 28, 29], 61, "Overprovisioned"),
    ("edge-waf-envoy", "global", 24600, 83, [23, 23, 24, 24, 24, 25, 25], 17, "Optimal"),
    ("otel-collector", "us-east-2", 18700, 49, [16, 17, 17, 18, 18, 19, 19], 51, "Review"),
]
FINOPS_ADVICE_COLUMNS = [('title', 'Recommendation', 'string'), ('subtitle', 'Target', 'string'), ('detail', 'Summary', 'string'), ('savings', 'Est. Savings/mo', 'number', 'USD'), ('emoji', 'Icon', 'string'), ('status', 'Priority', 'string')]
FINOPS_ADVICE = [
    ("Right-size search-indexer memory requests", "us-west-2 · 24 pods", "P99 RSS peaked at 46% of 16Gi limit over 14d; step down to 10Gi saves 144GiB.", 9400, "⚡", "Warning"),
    ("Migrate embedding-workers to Spot GPU pool", "us-west-2 · ml-batch", "Queue is checkpoint-resumable; 65% spot blend cuts compute burn immediately.", 8150, "🎯", "Critical"),
    ("Enable ClickHouse cold-tier S3 compaction", "ca-central-1 · analytics", "Partitions older than 14 days account for 61% of GP3 NVMe volume spend.", 5620, "🧊", "Warning"),
    ("Consolidate otel-collector tail-sampling tier", "us-east-2 · observability", "Drop duplicate healthcheck spans before ingestion to trim trace storage 38%.", 4180, "📉", "Info"),
    ("Commit 1-yr Savings Plan for checkout-api", "us-east-1 · prod-core", "Baseline floor held steady at 92 vCPU for 90d; lock 31% compute discount.", 3890, "🛡️", "Ok"),
]
LAB_SPIKES = [  # name, labels, base, shape
    ("POST /checkout · bursts", {'route': '/checkout', 'pattern': 'spikes'}, 420, {'profile': 'spikes', 'amount': 5.4, 'jitter': 0.11, 'period': 1800}),
    ("GET /search · flash spikes", {'route': '/search', 'pattern': 'spikes'}, 290, {'profile': 'spikes', 'amount': 4.1, 'jitter': 0.14, 'period': 2400}),
    ("POST /webhooks · retry spikes", {'route': '/webhooks', 'pattern': 'spikes'}, 165, {'profile': 'spikes', 'amount': 6.2, 'jitter': 0.12, 'period': 1500}),
]
LAB_GROWTH = [  # name, labels, base, shape
    ("Exponential retry cascade", {'series': 'exponential-surge', 'pattern': 'exponential'}, 95, {'profile': 'exponential', 'amount': 8.6, 'jitter': 0.11, 'period': 18000}),
    ("Linear traffic ramp", {'series': 'linear-ramp', 'pattern': 'linear'}, 140, {'profile': 'linear', 'amount': 4.2, 'jitter': 0.09, 'period': 18000}),
    ("Canary step-change", {'series': 'canary-step', 'pattern': 'step'}, 220, {'profile': 'step', 'jitter': 0.05, 'period': 3600}),
]
LAB_DYNAMICS = [  # name, labels, base, shape
    ("Autoscaler oscillation", {'series': 'autoscaler-osc', 'pattern': 'oscillating'}, 340, {'profile': 'oscillating', 'amount': 0.56, 'jitter': 0.08, 'period': 1500}),
    ("Bimodal cache miss burst", {'series': 'bimodal-miss', 'pattern': 'bimodal'}, 180, {'profile': 'bimodal', 'amount': 2.3, 'jitter': 0.15, 'period': 900}),
    ("Heap sawtooth cycle", {'series': 'heap-sawtooth', 'pattern': 'sawtooth'}, 210, {'profile': 'sawtooth', 'amount': 1.6, 'jitter': 0.06, 'period': 2400}),
]
LAB_DIRECTIONAL = [  # name, labels, base, shape
    ("Inbound spike ingress", {'direction': 'inbound', 'pattern': 'spikes'}, 310, {'profile': 'spikes', 'amount': 3.6, 'jitter': 0.1, 'period': 1800}),
    ("Outbound exponential egress", {'direction': 'outbound', 'pattern': 'exponential'}, 145, {'profile': 'exponential', 'amount': 5.4, 'jitter': 0.09, 'period': 18000}),
]
LAB_ANATOMY_COLUMNS = [('pattern', 'Signal Pattern', 'string'), ('domain', 'Telemetry Family', 'string'), ('sparkline', 'Waveform (with Noise)', 'string'), ('baseline', 'Baseline', 'number', 'req/s'), ('peak', 'Peak', 'number', 'req/s'), ('noise_pct', 'Noise σ', 'number', '%'), ('saturation', 'Peak Load', 'number', '%'), ('status', 'Severity', 'string')]
LAB_ANATOMY = [
    ("Request Spikes (Asymmetric)", "Edge Ingress", [17.42, 19.87, 16.59, 24.85, 27.63, 22.81, 25.35, 98.44, 65.75, 41.9, 19.62, 18.81, 25.29, 17.29, 16.08, 25.03, 16.03, 21.48, 100.23, 62.73, 40.41, 17.24, 20.22, 23.98, 97.53, 69.22, 22.9, 27.2], 420, 3180, 11.4, 88, "Critical"),
    ("Exponential Runaway Surge", "Retry Queue", [7.09, 8.04, 11, 12.04, 6.1, 12.55, 7.86, 11.64, 15.23, 10.21, 11.45, 18.53, 20.47, 23.37, 20.94, 21.58, 32.41, 34.2, 39.07, 35.59, 43.61, 52.62, 49.56, 58.41, 65.51, 80, 84.01, 94.07], 95, 2940, 10.2, 96, "Critical"),
    ("Linear Traffic Ramp", "Organic Growth", [17.31, 11.36, 26.64, 19.26, 20.23, 27.4, 25.33, 32.71, 37.42, 36.62, 39.12, 42.47, 45.06, 53.08, 52.76, 63.12, 61.54, 64.7, 69.91, 69.28, 69.66, 68.63, 78.39, 72.84, 76.02, 88.07, 83.89, 95.87], 140, 860, 8.9, 68, "Warning"),
    ("Canary Step-Change + Ringing", "Release Rollout", [25.81, 20.79, 22.55, 21.8, 23.35, 22.18, 24.59, 25.54, 22.97, 24.63, 74.24, 68.1, 62.29, 62.15, 62.36, 60.17, 61.22, 62.04, 60.34, 91.27, 86.09, 86.18, 84.28, 84.77, 86.07, 83.81, 85.68, 82.54], 220, 740, 5.1, 74, "Warning"),
    ("Autoscaler Harmonic Hunt", "HPA Controller", [49.13, 67.8, 86.38, 74.56, 62.3, 38.97, 21.21, 16.85, 26.12, 49.19, 73.83, 85.26, 76.97, 64.88, 39.03, 20.72, 14.93, 27.51, 50.87, 73.86, 79.39, 79.4, 57.92, 33.76, 19.57, 20.51, 27.63, 54.94], 340, 690, 7.6, 61, "Elevated"),
    ("Bimodal Cache Miss Bursts", "Redis Tier", [28.57, 27.23, 23.34, 17.92, 74.13, 86.71, 74.9, 84.55, 14.25, 17.59, 23.51, 24.82, 70.78, 80.34, 77.35, 83.15, 28.34, 16.59, 26.77, 16.56, 76.33, 74.12, 71.39, 78.42, 13.03, 23.68, 24.42, 26.29], 180, 910, 14.8, 79, "Warning"),
    ("Memory Leak Sawtooth (GC)", "JVM Heap", [22.71, 32.57, 45.27, 54.84, 64.19, 74.47, 88.33, 17.09, 33.19, 42.4, 55.8, 65.95, 79.15, 85.07, 19.5, 29.06, 43.67, 54.58, 62.87, 76.52, 88.94, 22.09, 29.33, 41.71, 56.81, 65.58, 79.65, 86.08], 210, 640, 4.2, 72, "Warning"),
    ("DDoS Volumetric Pulse", "WAF Shield", [10.33, 12.1, 9.98, 9.01, 13.32, 7.99, 8.16, 14.89, 12.66, 11.27, 13.28, 93.24, 100.56, 95.43, 99.12, 97.41, 9.5, 16.45, 10.74, 13.66, 14.68, 74.48, 72.56, 77.5, 9.81, 11.92, 7.52, 14.88], 510, 8420, 16.5, 94, "Critical"),
    ("Exponential Backoff Decay", "Dead-Letter Drain", [94.06, 82.94, 78.3, 66.86, 64.9, 56.46, 53.7, 51.88, 41.51, 37.79, 37.31, 33.43, 35.52, 33.27, 28.18, 28.15, 26.49, 19.83, 21.87, 17.77, 14.29, 14.43, 19.6, 18.29, 17.41, 13.43, 15.21, 9.49], 640, 1820, 6.8, 42, "Healthy"),
    ("Logarithmic Cache Warmup", "CDN Edge", [10.02, 22.19, 26.06, 31.98, 37.28, 41.5, 49.61, 56.23, 52.4, 59.94, 61.61, 65.13, 69.85, 67.85, 70.59, 71.39, 72.8, 78.99, 78.68, 75.85, 82, 80.67, 85.19, 82.8, 89.12, 88.45, 90.21, 89.93], 280, 940, 4.9, 54, "Healthy"),
    ("Cold-Start Burst Clusters", "Serverless Pool", [16.26, 20.15, 76.87, 21.75, 12.66, 14.14, 10.57, 20.08, 9.02, 10.96, 18.88, 13.03, 10.92, 85.95, 22.44, 14.18, 9.33, 21.74, 11.89, 11.59, 21.23, 10.43, 79.35, 18.13, 18.78, 19.78, 14.11, 17.85], 85, 590, 12.1, 58, "Elevated"),
    ("Nightly Batch Bell Wave", "ETL Pipeline", [11.93, 10.87, 17.51, 20.3, 15.49, 18.82, 26.26, 33.44, 44.47, 51.96, 62.48, 73.55, 80.26, 84.28, 86.42, 91, 83.58, 74.48, 60.79, 48.09, 44.03, 35.79, 26.24, 24.7, 17.29, 15.26, 15.46, 15.68], 190, 1240, 5.4, 65, "Healthy"),
    ("DB Lock Contention Chops", "Postgres Primary", [89.29, 35.44, 32.83, 24.89, 30.71, 85.42, 24.04, 40.22, 28.51, 36.07, 92.18, 31.51, 32.81, 29.41, 42.06, 87.22, 34.63, 46.54, 46.48, 38.51, 100.22, 38.25, 36.21, 42.19, 37.62, 96.31, 46.51, 49.96], 310, 1480, 13.7, 83, "Critical"),
    ("Steady Healthy Baseline", "Health Probe", [49.62, 44.35, 51.69, 45.54, 49.09, 45.2, 52.11, 52.11, 51.18, 43.94, 46.37, 45.65, 44.29, 45.26, 45.73, 45.63, 47.81, 51.83, 45.37, 50.81, 48.94, 49.63, 45.09, 50.48, 52, 50.95, 43.81, 45.63], 500, 545, 2.8, 31, "Healthy"),
]
LAB_ROUTES_COLUMNS = [('route', 'API Endpoint', 'string'), ('service', 'Service', 'string'), ('shape', 'Traffic Shape', 'string'), ('trend', 'Live Sparkline', 'string'), ('rps', 'Throughput', 'number', 'req/s'), ('p99', 'p99 Latency', 'number', 'ms'), ('load', 'Capacity', 'number', '%'), ('anomaly', 'Anomaly Score', 'number', '%'), ('status', 'State', 'string')]
LAB_ROUTES = [
    ("POST /v2/checkout/confirm", "checkout", "Spikes + Noise", [29.98, 30.88, 29.25, 29.34, 26.99, 30.52, 28.14, 18.04, 30.12, 101.2, 23.11, 21.08, 30.34, 25.87, 30.91, 23.18, 27.01, 26.03, 23.05, 24.3, 23.99, 99.01, 28.16, 28.71, 26.62, 22.89, 19.3, 18.56], 1840, 342, 86, 88, "Critical"),
    ("POST /v2/payments/authorize", "payments", "Exponential Surge", [8.85, 13.42, 17.88, 11.33, 18.35, 18.41, 14.1, 17.47, 15.21, 20.63, 22.66, 21.31, 20.21, 26.57, 30.27, 31.54, 34.85, 36.83, 42.1, 37.42, 50.25, 51.54, 52.18, 65.01, 71.01, 77.65, 88.67, 98.75], 1420, 418, 92, 94, "Critical"),
    ("GET /v2/search/autocomplete", "search", "Linear Ramp", [18.87, 24.08, 23.05, 26.86, 33.37, 25.48, 33.69, 36.53, 37.81, 37.24, 40.74, 51.68, 46.03, 46.12, 51.49, 51.76, 59.54, 66.09, 65.67, 65.89, 73.37, 66.41, 74.88, 74.96, 73.38, 84.84, 88.26, 81.05], 3120, 128, 71, 56, "Warning"),
    ("POST /v2/webhooks/dispatch", "webhooks", "Retry Bursts", [19.99, 25.08, 83.49, 21.05, 25.59, 24.6, 27.04, 20.47, 83.31, 21.34, 17.33, 18.02, 23.43, 16.57, 93.97, 16.29, 24.67, 14.39, 27.02, 20.98, 81.36, 16.45, 21.26, 12.74, 25.38, 13.75, 91.79, 22.87], 980, 276, 78, 76, "Warning"),
    ("GET /v2/catalog/products", "catalog", "Autoscaler Wave", [44.6, 63.23, 74.62, 81.99, 65.18, 55.56, 39.2, 21.75, 21.43, 24.49, 32.62, 50.65, 64.99, 73.39, 76.43, 62.92, 52.58, 33.77, 22.1, 13.08, 28.63, 40.54, 55.68, 73.09, 80.25, 71.3, 59.73, 52.26], 4290, 64, 54, 34, "Healthy"),
    ("POST /v2/cart/items", "cart", "Step-Change", [27.57, 32.3, 32.33, 25.62, 29, 31.77, 28.88, 28.86, 27.2, 33.2, 26.68, 26.69, 28.58, 68.82, 72.53, 74.1, 72.09, 67.78, 67.91, 71.82, 72.84, 69.28, 68.22, 75.48, 74.92, 75.21, 68.68, 70.23], 1650, 96, 63, 48, "Warning"),
    ("GET /v2/recommendations/feed", "ml-rank", "Bimodal Bursts", [19.47, 25.76, 23.33, 24.81, 21.59, 75.13, 68.79, 69.16, 74.45, 71.36, 31.04, 16.78, 24.35, 24.87, 28.13, 81.77, 69.39, 76.18, 78.98, 77.77, 27.18, 27.7, 30.28, 23.92, 19.97, 74.98, 67.22, 69.36], 2180, 215, 76, 68, "Warning"),
    ("POST /v2/auth/token", "auth", "Flash Spikes", [27.8, 30.18, 31, 33.43, 29.11, 90.45, 29.83, 32.32, 33.79, 26.76, 29.23, 27.4, 34.29, 26.7, 93.63, 30.62, 29.74, 25.67, 28.77, 26.8, 30.15, 25.9, 32.73, 32.56, 29.88, 95.86, 34.18, 25.14], 2740, 52, 49, 41, "Healthy"),
    ("GET /v2/inventory/stock", "inventory", "Sawtooth GC", [25.08, 33.3, 37.4, 50.29, 60.66, 64.6, 78.95, 85.04, 25.89, 29.36, 40.66, 48.47, 60.86, 69.93, 78.21, 85.86, 22.13, 32.45, 42.88, 45.57, 56.37, 63.9, 75.12, 87.11, 21.18, 27.06, 35.86, 47.23], 1530, 144, 67, 52, "Warning"),
    ("POST /v2/orders/refund", "payments", "Bell Wave", [13.17, 13.9, 19.8, 15.05, 15.87, 16.25, 23.39, 26.72, 30.47, 40.8, 51.18, 60.18, 69.95, 78.5, 86.7, 82.48, 80.88, 74.58, 63.25, 52.67, 43.76, 37.19, 25.35, 20.1, 19.25, 16.17, 13.8, 17.65], 420, 189, 44, 29, "Healthy"),
    ("GET /v2/shipping/rates", "logistics", "Noisy Linear", [17.03, 22.21, 23.8, 28.26, 30.1, 33.08, 28.91, 32.43, 40.33, 40.02, 49.72, 41.92, 47.2, 45.09, 49.98, 48.35, 57.44, 54.61, 59.64, 64.73, 74.03, 67.19, 67.53, 78.2, 77.51, 69.66, 76.38, 82.66], 1190, 162, 62, 46, "Warning"),
    ("POST /v2/coupons/validate", "promos", "Volumetric Pulse", [23.8, 13.1, 21.11, 16.1, 23.75, 13.78, 20.26, 14.23, 13.88, 14.51, 22, 23.62, 15.22, 19.87, 23.15, 100.19, 97.73, 93.12, 91.11, 93.24, 21.64, 23.15, 20.51, 20.55, 23.18, 14.37, 23.51, 12.25], 2360, 294, 84, 82, "Critical"),
    ("GET /v2/users/profile", "identity", "Steady Baseline", [44.85, 47.05, 45.58, 42.12, 43.03, 42.74, 44.13, 47.25, 43.59, 47.33, 46.69, 47.89, 45.44, 45.28, 45.21, 45.91, 43.98, 43.52, 47.87, 49.25, 49.87, 45.63, 48.88, 44.84, 42.61, 47.25, 45.03, 46.19], 3680, 31, 36, 14, "Healthy"),
    ("POST /v2/events/ingest", "telemetry", "Exponential Growth", [14.72, 16.5, 13.2, 19.04, 16.22, 14.51, 16.86, 16.57, 17.28, 20.14, 25.7, 26.07, 26.27, 24.92, 32.76, 27.01, 31.08, 39.69, 37.98, 42.47, 52.56, 50.67, 60.41, 60.91, 66.04, 74.36, 79.9, 95.94], 5420, 88, 79, 73, "Warning"),
    ("GET /v2/pricing/quotes", "pricing", "Log Warmup", [18.25, 22.42, 34.58, 36.21, 40.32, 43.39, 48.78, 51.85, 52.03, 61.37, 63.47, 65.01, 69.33, 68.27, 67.5, 72.57, 70.85, 77.63, 75.17, 74.54, 82.14, 77.45, 79.35, 82.28, 86.66, 83.88, 84.76, 88.85], 1940, 74, 52, 26, "Healthy"),
    ("GET /healthz/ready", "ingress", "Flat Low Noise", [51.43, 51.25, 48.29, 47.61, 51.51, 49.06, 52.44, 49.78, 49.24, 49.58, 50.63, 48.05, 50.42, 48.23, 52.18, 47.71, 49.65, 50.23, 47.84, 51.69, 47.87, 48.92, 52.35, 50.12, 51.77, 52.06, 48.74, 50.76], 890, 8, 18, 6, "Healthy"),
]
