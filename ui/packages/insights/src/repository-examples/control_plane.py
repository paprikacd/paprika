"""Paprika Control Plane & GitOps Delivery sample dashboard.

Models Paprika's own operational telemetry (reconcile throughput and outcomes, controller liveness,
stale applications, out-of-sync resources, exhausted retries, GitOps promotion pipeline topology,
reconcile SLO burn, application drift table, controller & satellite health timeline, Insights query
latency distribution, release reconciliation waterfall traces, and control-plane container resources).
All figures are synthetic fixtures so the demo runs offline without live cluster connections.
"""
import json
from datetime import datetime, timedelta, timezone
from sample_kit import METRICS, TRACES, RECORDS, series, records, objective_query, template

ID = 'paprika-control-plane'
BOARD_ID = 'example-paprika-control-plane'
PROVIDER = {'metrics': METRICS, 'traces': TRACES, 'records': RECORDS}
GIB = 2**30


def sparkline(values, minutes=30):
    first = datetime(2026, 11, 1, tzinfo=timezone.utc)
    return json.dumps(
        [{'timestamp': (first + timedelta(minutes=minutes * i)).strftime('%Y-%m-%dT%H:%M:%S.000Z'), 'value': v} for i, v in enumerate(values)],
        separators=(',', ':'),
    )


def table(columns, rows, minutes=30):
    spark = [idx for idx, col in enumerate(columns) if col[0] in ('trend', 'sparkline')]
    return records(columns, [[sparkline(val, minutes) if idx in spark else val for idx, val in enumerate(row)] for row in rows])


def fixture_query(metric, **filters):
    return template({'fixture': metric, **({'filters': filters} if filters else {})})


def widget(key, title, query, layout, type='timeseries', unit='', decimals=0, options=None, plugin=None, kind='metrics', config=None, description=None, drilldowns=None):
    x, y, w, h = layout
    item = {
        'id': key,
        'title': title,
        **({'description': description} if description else {}),
        'type': 'plugin' if plugin else type,
        **({'pluginId': plugin, 'dataKind': kind} if plugin else {}),
        'providerId': PROVIDER[kind],
        'query': query,
        'unit': unit,
        **({'config': config or {}} if plugin else {}),
        'options': {'showTooltip': True, 'decimals': decimals, **(options or {})},
        **({'drilldowns': drilldowns} if drilldowns else {}),
        'layout': {'x': x, 'y': y, 'w': w, 'h': h},
    }
    return item


def stat(key, title, query, layout, icon, good, unit='', decimals=0, first=False, thresholds=None):
    options = {
        'showSparkline': True,
        'sparklinePlacement': 'side',
        'statTone': 'accent' if first else 'subtle-fill',
        'statIcon': icon,
        'compare': {'window': 'previous', 'good': good},
        **({'thresholds': thresholds} if thresholds else {}),
    }
    return widget(key, title, query, layout, type='stat', unit=unit, decimals=decimals, options=options)


def statuses(*bands):
    return [{'value': value, 'status': status} for value, status in bands]


def badge(column, **mapping):
    return {'column': column, 'display': 'status-badge', 'mappings': [{'value': k, 'status': v} for k, v in mapping.items()]}


def bar(column, high, unit, *bands):
    return {'column': column, 'display': 'bar', 'min': 0, 'max': high, 'unit': unit, 'thresholds': statuses(*bands)}


CONTROLLERS = ['application', 'release', 'stage', 'cluster']

# Control-plane summary stats
CP_SUMMARY = [
    series('Stale applications', {'stat': 'stale'}, 1, profile='walk', amount=.4, integer=True, min=0),
    series('Out-of-sync resources', {'stat': 'out_of_sync'}, 3, profile='walk', amount=.35, integer=True, min=0),
    series('Retries exhausted', {'stat': 'exhausted'}, 0, profile='walk', amount=.1, integer=True, min=0),
    series('Reconcile throughput', {'stat': 'reconcile_rate'}, 42.6, profile='traffic', amount=.22, night=.55),
]

# Reconcile outcomes (stacked area)
CP_OUTCOMES = [
    series('success', {'result': 'success'}, 39.4, profile='traffic', amount=.22, night=.55),
    series('requeue', {'result': 'requeue'}, 2.4, profile='traffic', amount=.28, night=.5),
    series('conflict', {'result': 'conflict'}, 0.6, profile='errors', amount=.45),
    series('error', {'result': 'error'}, 0.18, profile='errors', amount=.6),
]

# Controller reconcile SLO series (matches objective_query over controller label)
CP_SLO_SERIES = []
for _ctrl, _rate, _err_pct in [('application', 22.0, 0.05), ('release', 11.5, 0.09), ('stage', 5.2, 0.04), ('cluster', 3.9, 0.03)]:
    CP_SLO_SERIES.append(series(_ctrl + ' ok', {'controller': _ctrl, 'outcome': 'success'}, _rate * (1 - _err_pct / 100), profile='traffic', amount=.2, night=.55))
    CP_SLO_SERIES.append(series(_ctrl + ' error', {'controller': _ctrl, 'outcome': 'error'}, _rate * _err_pct / 100, profile='errors', amount=.45))

# Controller liveness (seconds since last successful reconcile)
CP_LIVENESS = [
    series('application-controller', {'controller': 'application'}, 12.4, profile='sawtooth', period=1800, amount=.35, min=2),
    series('release-controller', {'controller': 'release'}, 18.2, profile='sawtooth', period=2400, amount=.4, min=3),
    series('stage-controller', {'controller': 'stage'}, 24.6, profile='sawtooth', period=3000, amount=.35, min=4),
    series('cluster-controller', {'controller': 'cluster'}, 31.0, profile='sawtooth', period=3600, amount=.3, min=5),
]

# Control-plane & satellite health timeline (1 = Healthy, 0.5 = Degraded, 0 = Down)
CP_COMPONENTS_HEALTH = [
    series('controller-manager', {'component': 'controller-manager'}, 1, profile='outage', scenario='cp-manager', amount=.08, dip=.5, hold=1),
    series('api-server', {'component': 'api-server'}, 1, profile='outage', scenario='cp-api', amount=.06, dip=.5, hold=1),
    series('repo-server', {'component': 'repo-server'}, 1, profile='outage', scenario='cp-repo', amount=.12, dip=.5, hold=2),
    series('observability-gateway', {'component': 'observability-gateway'}, 1, profile='outage', scenario='cp-obs', amount=.08, dip=.5, hold=1),
    series('insights', {'component': 'insights'}, 1, profile='outage', scenario='cp-insights', amount=.05, dip=.5, hold=1),
    series('satellite-delta-gke', {'component': 'satellite-delta-gke'}, 1, profile='outage', scenario='cp-sat', amount=.18, dip=.5, hold=2),
]

# Insights & Observe query latency cumulative histogram buckets (ms)
CP_LATENCY_BUCKETS = []
for _bound in [10, 25, 50, 100, 250, 500, 1000, None]:
    _label = '+Inf' if _bound is None else str(_bound)
    CP_LATENCY_BUCKETS.append(
        series(
            '<= ' + _label + ' ms' if _bound else 'All queries',
            {'le': _label},
            68.0,
            profile='histogram',
            median=44,
            spread=.52,
            group='cp/insights-latency',
            **({'le': _bound} if _bound else {}),
        )
    )

# Control-plane container resources (kubernetes-resource-bars contract)
CP_CONTAINERS = [
    ('manager', (0.42, 0.50, 1.00), (0.31, 0.50, 1.00)),
    ('api-server', (0.36, 0.50, 1.00), (0.24, 0.25, 0.50)),
    ('repo-server', (0.58, 0.50, 1.50), (0.46, 0.50, 1.00)),
    ('observability-gateway', (0.29, 0.25, 0.75), (0.21, 0.25, 0.50)),
    ('insights', (0.22, 0.25, 0.50), (0.19, 0.25, 0.50)),
    ('dashboard-renderer', (0.48, 0.50, 1.50), (0.64, 0.75, 1.50)),
]
CP_CONTAINER_SERIES = []
for _container, (_cu, _cr, _cl), (_mu, _mr, _ml) in CP_CONTAINERS:
    CP_CONTAINER_SERIES.extend([
        series(_container, {'container': _container, 'signal': 'cpu-usage'}, _cu, profile='saturation', amount=.14, max=_cl),
        series(_container, {'container': _container, 'signal': 'cpu-request'}, _cr),
        series(_container, {'container': _container, 'signal': 'cpu-limit'}, _cl),
        series(_container, {'container': _container, 'signal': 'memory-usage'}, int(_mu * GIB), profile='sawtooth', amount=.06, period=3600, max=int(_ml * GIB)),
        series(_container, {'container': _container, 'signal': 'memory-request'}, int(_mr * GIB)),
        series(_container, {'container': _container, 'signal': 'memory-limit'}, int(_ml * GIB)),
    ])

# GitOps promotion flow topology (records with magic tooltip columns)
CP_PIPELINE_COLS = [
    ('source', 'Source', 'string'),
    ('target', 'Target', 'string'),
    ('value', 'Reconciles/h', 'number', '/h'),
    ('status', 'State', 'string'),
    ('latency_ms', 'p95 Latency', 'number', 'ms'),
    ('error_pct', 'Error Rate', 'number', '%'),
    ('trend', 'Throughput Trend', 'string'),
]
CP_PIPELINE_ROWS = [
    ('Git Upstream', 'Repo Server', 184, 'Healthy', 142.0, 0.08, [140, 148, 152, 160, 168, 174, 170, 178, 182, 180, 185, 184]),
    ('Repo Server', 'Controller Manager', 184, 'Healthy', 38.5, 0.04, [140, 148, 152, 160, 168, 174, 170, 178, 182, 180, 185, 184]),
    ('Controller Manager', 'Dev Stage', 96, 'Healthy', 86.2, 0.12, [74, 78, 82, 84, 88, 92, 90, 94, 95, 93, 97, 96]),
    ('Dev Stage', 'Staging Stage', 54, 'Healthy', 128.4, 0.18, [41, 44, 46, 48, 50, 52, 51, 53, 55, 52, 54, 54]),
    ('Staging Stage', 'Canary Gate', 34, 'Elevated', 214.0, 0.42, [26, 27, 29, 30, 31, 32, 31, 33, 34, 33, 35, 34]),
    ('Canary Gate', 'Production Fleet', 28, 'Healthy', 94.6, 0.05, [21, 22, 24, 24, 25, 26, 26, 27, 28, 27, 28, 28]),
    ('Controller Manager', 'Satellite Clusters', 62, 'Healthy', 112.8, 0.11, [48, 50, 52, 54, 56, 58, 57, 59, 61, 60, 62, 62]),
]

# Applications drift & promotion table
CP_APPS_COLS = [
    ('application', 'Application', 'string'),
    ('namespace', 'Namespace', 'string'),
    ('cluster', 'Cluster', 'string'),
    ('phase', 'Phase', 'string'),
    ('out_of_sync', 'Out of Sync', 'number'),
    ('reconcile_lag_s', 'Reconcile Lag', 'number', 's'),
    ('trend', 'Lag Trend', 'string'),
]
CP_APPS_ROWS = [
    ('billing-ledger', 'payments', 'omega-vke', 'Degraded', 2, 184, [18, 22, 26, 44, 78, 112, 134, 152, 168, 174, 180, 184]),
    ('checkout-api', 'checkout', 'omega-vke', 'Progressing', 1, 64, [12, 14, 16, 18, 28, 42, 51, 58, 62, 66, 65, 64]),
    ('edge-gateway', 'edge-ingress', 'delta-gke', 'Healthy', 0, 9, [8, 9, 9, 10, 9, 8, 9, 10, 9, 8, 9, 9]),
    ('deephost-router', 'paprika-e2e', 'omega-vke', 'Healthy', 0, 11, [10, 11, 12, 11, 10, 11, 12, 11, 10, 11, 11, 11]),
    ('payments-worker', 'payments', 'delta-gke', 'Healthy', 0, 14, [13, 14, 15, 14, 13, 14, 15, 14, 14, 13, 14, 14]),
    ('search-indexer', 'checkout', 'staging-eks', 'Healthy', 0, 19, [16, 18, 17, 19, 20, 18, 19, 21, 19, 18, 19, 19]),
    ('observability-stack', 'paprika-e2e', 'omega-vke', 'Healthy', 0, 12, [11, 12, 11, 13, 12, 11, 12, 12, 11, 12, 12, 12]),
    ('webhook-relay', 'edge-ingress', 'staging-eks', 'Healthy', 0, 15, [14, 15, 16, 15, 14, 15, 16, 15, 14, 15, 15, 15]),
]

# Release reconciliation traces (waterfall)
CP_TRACES = [
    {'traceId': 'cp01a8f34e291001', 'service': 'controller-manager', 'operation': 'ReleaseReconciler.Promote billing-ledger', 'durationMs': 418.6, 'status': 'error', 'offsetSeconds': 42},
    {'traceId': 'cp01a8f34e291002', 'service': 'repo-server', 'operation': 'GitSource.CheckoutTree checkout-api@96abd76', 'durationMs': 164.2, 'status': 'ok', 'offsetSeconds': 118},
    {'traceId': 'cp01a8f34e291003', 'service': 'controller-manager', 'operation': 'ScalableDiffEngine.Diff edge-gateway', 'durationMs': 82.4, 'status': 'ok', 'offsetSeconds': 205},
    {'traceId': 'cp01a8f34e291004', 'service': 'observability-gateway', 'operation': 'MCP query_dashboard paprika-control-plane', 'durationMs': 129.8, 'status': 'ok', 'offsetSeconds': 312},
    {'traceId': 'cp01a8f34e291005', 'service': 'kube-apiserver', 'operation': 'ServerSideApply Release/deephost-router', 'durationMs': 96.5, 'status': 'ok', 'offsetSeconds': 440},
]


def fixtures():
    return [
        {'id': ID + '-summary', 'metric': 'paprika_example_cp_summary', 'series': CP_SUMMARY},
        {'id': ID + '-outcomes', 'metric': 'paprika_example_cp_reconcile_outcomes', 'series': CP_OUTCOMES},
        {'id': ID + '-slo', 'metric': 'paprika_example_cp_reconcile_slo', 'series': CP_SLO_SERIES},
        {'id': ID + '-liveness', 'metric': 'paprika_example_cp_liveness', 'series': CP_LIVENESS},
        {'id': ID + '-health', 'metric': 'paprika_example_cp_component_health', 'series': CP_COMPONENTS_HEALTH},
        {'id': ID + '-latency-buckets', 'metric': 'paprika_example_cp_insights_latency_bucket', 'series': CP_LATENCY_BUCKETS},
        {'id': ID + '-containers', 'metric': 'paprika_example_cp_container_resources', 'series': CP_CONTAINER_SERIES},
        {'id': ID + '-pipeline', 'metric': 'paprika_example_cp_pipeline', 'records': table(CP_PIPELINE_COLS, CP_PIPELINE_ROWS)},
        {'id': ID + '-apps', 'metric': 'paprika_example_cp_apps', 'records': table(CP_APPS_COLS, CP_APPS_ROWS), 'allFilterValues': {'cluster': 'all', 'namespace': 'all'}},
        {'id': ID + '-traces', 'metric': 'paprika_example_cp_traces', 'traces': CP_TRACES},
    ]


def build():
    scope = 'paprika_example_cp_reconcile_slo{controller=~"application|release|stage|cluster"'
    slo_cfg = {
        'objective': 99.9,
        'period': '30d',
        'total': scope + '}',
        'bad': scope + ',outcome="error"}',
        'burnAlerts': 'page',
        'groupBy': 'controller',
        'maxRows': 4,
    }
    widgets = [
        stat('cp-stale-apps', 'Stale Applications', 'paprika_example_cp_summary{stat="stale"}', (0, 0, 3, 2), 'activity', 'down', '', 0,
             thresholds=statuses((0, 'ok'), (1, 'warning'), (5, 'critical'))),
        stat('cp-out-of-sync', 'Out-of-Sync Resources', 'paprika_example_cp_summary{stat="out_of_sync"}', (3, 0, 3, 2), 'target', 'down', '', 0,
             thresholds=statuses((0, 'ok'), (1, 'warning'), (10, 'critical'))),
        stat('cp-retries-exhausted', 'Retries Exhausted', 'paprika_example_cp_summary{stat="exhausted"}', (6, 0, 3, 2), 'shield', 'down', '', 0,
             thresholds=statuses((0, 'ok'), (1, 'critical'))),
        stat('cp-reconcile-rate', 'Reconciles / sec', 'paprika_example_cp_summary{stat="reconcile_rate"}', (9, 0, 3, 2), 'activity', 'up', '/s', 1, first=True),
        widget('cp-reconcile-outcomes', 'Controller Reconciles by Outcome', 'paprika_example_cp_reconcile_outcomes', (0, 2, 6, 4), unit='/s', decimals=1,
               plugin='stacked-timeseries', config={'display': 'area', 'maxSeries': 4, 'maxPoints': 180, 'legendDisplay': 'compact', 'legendPosition': 'bottom'},
               options={'palette': 'paprika', 'showLegend': True, 'showGrid': True,
                        'seriesColors': [{'label': 'result', 'value': 'success', 'role': 'success'}, {'label': 'result', 'value': 'requeue', 'role': 'traffic'},
                                         {'label': 'result', 'value': 'conflict', 'role': 'client-error'}, {'label': 'result', 'value': 'error', 'role': 'server-error'}]}),
        widget('cp-controller-liveness', 'Controller Liveness (Seconds Since Last Reconcile)', 'paprika_example_cp_liveness', (6, 2, 6, 4), unit='s', decimals=1,
               options={'palette': 'ocean', 'showLegend': True, 'showGrid': True, 'min': 0,
                        'referenceLines': [{'value': 300, 'label': '5m freshness budget'}],
                        'thresholds': statuses((0, 'ok'), (300, 'warning'))}),
        widget('cp-delivery-pipeline', 'GitOps Promotion & Reconciliation Flow', fixture_query('paprika_example_cp_pipeline'), (0, 6, 7, 5), unit='/h', decimals=0,
               plugin='pipeline-topology', kind='records', config={'source': 'source', 'target': 'target', 'value': 'value', 'status': 'status'},
               options={'pipelineStyle': 'flow'},
               description='End-to-end GitOps pipeline from upstream Git and Repo Server through Dev, Staging, Canary Gate, and multi-cluster satellites.'),
        widget('cp-reconcile-slo', '30-Day Controller Reconcile SLOs', objective_query(slo_cfg), (7, 6, 5, 5), unit='%', decimals=2,
               plugin='slo-summary', kind='metrics', config=slo_cfg),
        widget('cp-app-drift-table', 'Application Drift & Reconcile Lag', fixture_query('paprika_example_cp_apps', cluster='@@cluster@@', namespace='@@namespace@@'), (0, 11, 7, 5),
               plugin='record-table', kind='records',
               config={
                   'columns': ['application', 'namespace', 'cluster', 'phase', 'out_of_sync', 'reconcile_lag_s', 'trend'],
                   'density': 'compact',
                   'pageSize': 8,
                   'showSearch': True,
                   'showRowNumbers': True,
                   'rank': {'status': 'phase', 'value': 'reconcile_lag_s', 'order': 'descending', 'limit': 10, 'rail': True},
                   'cellStyles': [
                       badge('phase', Healthy='ok', Progressing='info', Degraded='critical'),
                       bar('reconcile_lag_s', 240, 's', (0, 'ok'), (60, 'warning'), (150, 'critical')),
                       {'column': 'trend', 'display': 'sparkline'},
                   ],
               },
               options={'recordSparklineStyle': 'smooth-area', 'recordStatusStyle': 'pill', 'cellSize': 'compact'}),
        widget('cp-component-health', 'Control-Plane & Satellite Health Timeline', 'paprika_example_cp_component_health', (7, 11, 5, 5),
               plugin='status-history', kind='metrics', config={'labelField': 'component', 'maxSeries': 6, 'maxPoints': 96, 'showTimeAxis': True, 'segmented': True},
               options={'thresholds': statuses((0, 'critical'), (0.5, 'warning'), (1, 'ok'))}),
        widget('cp-insights-latency', 'Insights & Observe Query Latency Distribution', 'paprika_example_cp_insights_latency_bucket', (0, 16, 6, 4), unit='q/s', decimals=1,
               plugin='distribution-heatmap', kind='metrics', config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'q/s', 'colorScale': 'logarithmic'},
               options={'colorRamp': 'paprika', 'showLegend': True}),
        widget('cp-release-traces', 'Recent Release & Gateway Reconciliation Traces', '{ resource.paprika.fixture = "paprika_example_cp_traces" }', (6, 16, 6, 4),
               type='traces', unit='ms', decimals=1, kind='traces',
               options={'traceView': 'waterfall', 'traceColorMode': 'service', 'traceIconMode': 'icons',
                        'traceIcons': [{'match': 'controller-manager', 'kind': 'icon', 'value': 'kubernetes', 'label': 'Controller'}, {'match': 'repo-server', 'kind': 'icon', 'value': 'git', 'label': 'Git'},
                                       {'match': 'observability-gateway', 'kind': 'icon', 'value': 'activity', 'label': 'Observe'}, {'match': 'kube-apiserver', 'kind': 'icon', 'value': 'server', 'label': 'Kubernetes'}]}),
        widget('cp-container-resources', 'Control-Plane Container CPU & Memory vs Requests', 'paprika_example_cp_container_resources', (0, 20, 12, 5),
               plugin='kubernetes-resource-bars', kind='metrics', config={'groupLabel': 'container', 'labelTheme': 'badge-pills', 'maxGroups': 6, 'showLimits': True, 'showValues': True},
               options={'decimals': 2, 'resourceLabelTheme': 'badge-pills'}),
    ]

    dashboard = {
        'schemaVersion': 1,
        'id': BOARD_ID,
        'title': 'Paprika Control Plane & GitOps Delivery · Sample',
        'description': 'Operational view of Paprika itself: reconcile throughput and outcomes, controller liveness, application drift, GitOps promotion topology, 30-day reconcile SLOs, query latency distribution, release traces, and control-plane container resources.',
        'folder': 'Repository examples/Paprika control plane',
        'timeRange': '6h',
        'refreshInterval': 0,
        'variables': [
            {'name': 'cluster', 'label': 'Cluster', 'options': ['all', 'omega-vke', 'delta-gke', 'staging-eks'], 'defaultValue': 'all'},
            {'name': 'namespace', 'label': 'Namespace', 'options': ['all', 'paprika-e2e', 'payments', 'checkout', 'edge-ingress'], 'defaultValue': 'all'},
        ],
        'widgets': widgets,
    }

    coverage = [
        {
            'sourceId': w['id'],
            'sourceTitle': w['title'],
            'sourceType': 'paprika-feature',
            'sampleWidgetIds': [w['id']],
            'liveWidgetIds': [],
            'status': 'unsupported-live',
            'notes': ['Paprika Control Plane: synthetic operational showcase based on Paprika controller and Insights metrics.'],
        }
        for w in widgets
    ]

    entry = {
        'id': ID,
        'title': 'Paprika control plane & GitOps delivery',
        'project': 'paprika',
        'description': 'Operational command board for Paprika itself: reconcile lag, drift table, GitOps promotion topology, 30-day controller SLOs, query latency distribution, release waterfall traces, and control-plane container resources.',
        'source': {'revision': 'working-tree', 'paths': ['ui/packages/insights/src/repository-examples/control_plane.py', 'internal/insights/starters/paprika-control-plane.json']},
        'sample': {'dashboards': [dashboard]},
        'liveStatus': 'unavailable',
        'providers': [],
        'coverage': coverage,
        'limitations': ['Synthetic showcase based on Paprika control-plane metrics. For a live cluster, start from the paprika-control-plane starter via list_starters/get_starter and bind your Prometheus provider.'],
    }
    return entry, fixtures()
