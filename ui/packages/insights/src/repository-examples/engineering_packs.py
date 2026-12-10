"""Engineering & Product Analytics Packs: three high-density dashboards covering PostgreSQL deep analytics,
Frontend Health & Real User Monitoring (Web Vitals), and Product / API Delivery (DORA & Component Views).

Every fixture uses synthetic paprika_example_* metrics, records, and traces so the entire pack runs offline
in the mock workspace, the Examples gallery, and the Chart Browser.
"""
import json
from datetime import datetime, timedelta, timezone
from types import SimpleNamespace
from sample_kit import METRICS, TRACES, RECORDS, series, records, objective_query, history_rows, template
from postgres_drilldowns import (
    PG_TABLE_OPTIONS,
    drilldown_fixtures,
    postgres_disk_board,
    postgres_queries_board,
    postgres_sessions_board,
    postgres_replication_board,
)

ID = 'paprika-engineering-packs'
BOARD = {
    'postgres': 'example-paprika-postgres-analytics',
    'pg_disk': 'example-paprika-postgres-disk',
    'pg_queries': 'example-paprika-postgres-queries',
    'pg_sessions': 'example-paprika-postgres-sessions',
    'pg_replication': 'example-paprika-postgres-replication',
    'frontend': 'example-paprika-frontend-rum',
    'product': 'example-paprika-product-delivery',
    'component': 'example-paprika-component-detail',
}
PROVIDER = {'metrics': METRICS, 'traces': TRACES, 'records': RECORDS}
STOREFRONT = 'paprika_example_storefront_'


def sparkline(values, minutes=60):
    first = datetime(2026, 11, 1, tzinfo=timezone.utc)
    return json.dumps(
        [{'timestamp': (first + timedelta(minutes=minutes * i)).strftime('%Y-%m-%dT%H:%M:%S.000Z'), 'value': v}
         for i, v in enumerate(values)],
        separators=(',', ':'),
    )


def table(columns, rows, minutes=60):
    spark_idx = [i for i, c in enumerate(columns) if c[0] in ('trend', 'sparkline')]
    return records(
        columns,
        [[sparkline(v, minutes) if i in spark_idx else v for i, v in enumerate(r)] for r in rows],
    )


def fixture_query(metric, **filters):
    return json.dumps({'fixture': metric, **({'filters': filters} if filters else {})}, separators=(',', ':'))


def widget(key, title, query, layout, type='timeseries', unit='', decimals=0, options=None, plugin=None, kind='metrics', config=None, description=None, drilldowns=None, selection_bindings=None):
    x, y, w, h = layout
    return {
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
        **({'selectionBindings': selection_bindings} if selection_bindings else {}),
        'layout': {'x': x, 'y': y, 'w': w, 'h': h},
    }


def stat(key, title, query, layout, icon, good, unit='', decimals=0, first=False, thresholds=None, opens=None):
    options = {
        'showSparkline': True,
        'sparklinePlacement': 'background',
        'statTone': 'accent' if first else 'subtle-fill',
        'statLabelPosition': 'top-right',
        'statIcon': icon,
        'compare': {'window': 'previous', 'good': good},
        **({'thresholds': thresholds} if thresholds else {}),
    }
    return widget(key, title, query, layout, type='stat', unit=unit, decimals=decimals, options=options, drilldowns=[opens] if opens else None)


def opens(key, title, board):
    return {'id': key, 'title': title, 'dashboardId': board, 'carryTimeRange': True}


def statuses(*bands):
    return [{'value': v, 'status': s} for v, s in bands]


def badge(column, **mapping):
    return {'column': column, 'display': 'status-badge', 'mappings': [{'value': k.replace('_', ' '), 'status': v} for k, v in mapping.items()]}


def bar(column, max_val, unit, *bands):
    return {'column': column, 'display': 'bar', 'min': 0, 'max': max_val, 'unit': unit, 'thresholds': statuses(*bands)}


SPARKLINE_TABLE = {'recordSparklineStyle': 'smooth-area', 'recordStatusStyle': 'pill', 'cellSize': 'compact'}
STACKED = {'display': 'area', 'maxSeries': 5, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}
DIRECTIONAL = {'directionLabel': 'direction', 'outboundValue': 'outbound', 'symmetricAxis': True, 'maxSeries': 2, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}
FLOW = {'source': 'source', 'target': 'target', 'value': 'value', 'status': 'status'}
MAP_POINTS = {'latitude': 'latitude', 'longitude': 'longitude', 'label': 'label', 'value': 'value', 'status': 'status'}


def map_view(style, region, zoom=6):
    return {
        'mapStyle': style,
        'mapRegion': region,
        'mapZoomEnabled': True,
        'mapMaxZoom': zoom,
        'mapInitialZoom': 1,
        'mapShowCountryBorders': True,
        'mapShowStateBorders': False,
        'mapShowLabels': True,
    }


TRACE_PROVIDER_RULES = [
    {'match': 'kube', 'target': 'any', 'kind': 'icon', 'value': 'kubernetes', 'label': 'Kubernetes API'},
    {'match': 'postgres', 'target': 'any', 'kind': 'icon', 'value': 'postgres', 'label': 'PostgreSQL'},
    {'match': 'github', 'target': 'any', 'kind': 'favicon', 'value': 'https://github.com/favicon.ico', 'label': 'GitHub API'},
    {'match': 'stripe', 'target': 'any', 'kind': 'favicon', 'value': 'https://stripe.com/favicon.ico', 'label': 'Stripe API'},
]

# ---------------------------------------------------------------------------
# PostgreSQL Analytics fixtures
# ---------------------------------------------------------------------------
PG_SUMMARY = [
    series('Active Connections', {'stat': 'connections'}, 148, profile='traffic', amount=.22, night=.48),
    series('Buffer Cache Hit', {'stat': 'cache-hit'}, 99.42, profile='level', amount=.004, min=96, max=100),
    series('Transactions / sec', {'stat': 'tps'}, 4280, profile='traffic', amount=.28, night=.38),
    series('Replication Lag', {'stat': 'repl-lag'}, 18.4, profile='latency', amount=.38, min=2),
    series('XID Wraparound Age', {'stat': 'xid-age'}, 34.2, profile='level', amount=.008, min=18, max=95),
    series('Blocked Queries', {'stat': 'locks'}, 3, profile='errors', amount=.75, integer=True, min=0),
]

PG_WAIT_EVENTS = [
    series('CPU', {'wait': 'cpu'}, 7.4, profile='traffic', amount=.24, night=.46),
    series('Lock:tuple', {'wait': 'lock-tuple'}, 3.8, profile='spikes', amount=1.35, period=1800),
    series('IO:Read', {'wait': 'io-read'}, 2.9, profile='traffic', amount=.32, night=.52),
    series('WALWrite', {'wait': 'lwlock-wal'}, 1.6, profile='traffic', amount=.28, night=.48),
]

PG_TX_TUPLES = [
    series('Commits', {'op': 'commits'}, 3920, profile='traffic', amount=.24, night=.36),
    series('Inserts', {'op': 'inserts'}, 1640, profile='traffic', amount=.28, night=.42),
    series('Updates', {'op': 'updates'}, 1120, profile='traffic', amount=.32, night=.45),
    series('Rollbacks', {'op': 'rollbacks'}, 42, profile='errors', amount=.55),
]

PG_QUERY_BUCKETS = []
for _b in [1, 2, 5, 10, 25, 50, 100, 250, 500, None]:
    _lbl = '+Inf' if _b is None else str(_b)
    PG_QUERY_BUCKETS.append(
        series('≤ ' + _lbl + ' ms' if _b else 'All queries', {'le': _lbl}, 4280,
               profile='histogram', median=14.0, spread=.65, group='pg/query_latency', **({'le': _b} if _b else {}))
    )

PG_WAL_DIRECTIONAL = [
    series('WAL Write Rate (Primary)', {'direction': 'inbound'}, 142, profile='traffic', amount=.26, night=.62),
    series('Replica WAL Replay (Streaming)', {'direction': 'outbound'}, 136, profile='traffic', amount=.24, night=.62),
]

PG_POOLS = [
    series('analytics-ro (batch)', {'pool': 'analytics-ro'}, 91.2, profile='saturation', max=100),
    series('pgbouncer-tx (checkout)', {'pool': 'pgbouncer-tx'}, 86.5, profile='saturation', max=100),
    series('primary-rw (prod)', {'pool': 'primary-rw'}, 74.2, profile='saturation', max=100),
    series('Shared Buffers Dirty', {'pool': 'buffers-dirty'}, 62.4, profile='saturation', max=100),
    series('replica-us-east-1', {'pool': 'replica-us-east-1'}, 51.8, profile='saturation', max=100),
    series('XID Wraparound Age', {'pool': 'xid-wraparound'}, 34.2, profile='level', amount=.01, min=18, max=100),
]

PG_VACUUM_TABLES = [
    series('orders', {'table': 'orders'}, 420, profile='sawtooth', amount=.75, period=2400),
    series('ledger_entries', {'table': 'ledger_entries'}, 610, profile='sawtooth', amount=.85, period=3000),
    series('sessions', {'table': 'sessions'}, 890, profile='sawtooth', amount=.95, period=1800),
    series('audit_events', {'table': 'audit_events'}, 280, profile='sawtooth', amount=.6, period=3600),
    series('webhooks_outbox', {'table': 'webhooks_outbox'}, 510, profile='sawtooth', amount=.82, period=1500),
    series('invoices', {'table': 'invoices'}, 145, profile='sawtooth', amount=.45, period=4200),
    series('products', {'table': 'products'}, 64, profile='sawtooth', amount=.35, period=4800),
    series('api_keys', {'table': 'api_keys'}, 28, profile='sawtooth', amount=.28, period=5400),
]

PG_SLOW_QUERIES_COLS = [
    ('fingerprint', 'SQL Statement (pg_stat_statements)', 'string'),
    ('table_name', 'Table', 'string'),
    ('mean_ms', 'Mean Latency', 'number', 'ms'),
    ('calls_min', 'Calls/min', 'number'),
    ('total_time_pct', '% Time', 'number', '%'),
    ('cache_hit', 'Cache Hit', 'number', '%'),
    ('trend', 'Latency Trend', 'string'),
    ('plan', 'Plan / State', 'string'),
]
PG_SLOW_QUERIES = [
    ('SELECT * FROM ledger_entries WHERE account_id = $1 ORDER BY created_at DESC LIMIT 50', 'ledger_entries', 184.6, 1420, 29.4, 88.2, [42, 48, 54, 62, 71, 88, 112, 134, 152, 168, 179, 185], 'Seq Scan'),
    ('UPDATE orders SET status = $2, updated_at = NOW() WHERE id = $1', 'orders', 142.3, 2860, 24.8, 97.4, [24, 28, 31, 95, 138, 144, 42, 35, 118, 146, 141, 142], 'Lock Wait'),
    ('SELECT count(*) FROM audit_events WHERE org_id = $1 AND created_at > $2', 'audit_events', 118.9, 640, 14.2, 84.5, [76, 82, 85, 92, 96, 102, 108, 111, 115, 119, 117, 119], 'Seq Scan'),
    ('DELETE FROM sessions WHERE expires_at < NOW() - INTERVAL $1', 'sessions', 96.4, 310, 8.6, 91.8, [34, 41, 56, 78, 98, 28, 36, 54, 79, 95, 94, 96], 'Bitmap Scan'),
    ('INSERT INTO webhooks_outbox (payload, topic, status) VALUES ($1, $2, $3)', 'webhooks_outbox', 48.2, 4180, 9.5, 99.1, [31, 34, 36, 38, 42, 45, 44, 47, 46, 49, 48, 48], 'Index Only'),
    ('SELECT id, total_cents FROM invoices WHERE customer_id = $1 AND paid = false', 'invoices', 34.7, 1950, 6.2, 99.6, [29, 31, 30, 33, 32, 35, 34, 36, 33, 35, 34, 35], 'Index Only'),
    ('SELECT p.id, p.sku, i.qty FROM products p JOIN inventory i ON p.id = i.product_id', 'products', 28.5, 5320, 4.9, 98.8, [22, 24, 25, 27, 26, 28, 27, 29, 28, 29, 28, 28.5], 'Bitmap Scan'),
    ('SELECT token_hash, user_id FROM api_keys WHERE prefix = $1 LIMIT 1', 'api_keys', 4.2, 8940, 2.4, 99.9, [4, 4.1, 3.9, 4.2, 4.1, 4.3, 4.0, 4.2, 4.1, 4.2, 4.1, 4.2], 'Index Only'),
]

PG_LOCK_MATRIX_COLS = [
    ('table_name', 'Table', 'string'),
    ('lock_mode', 'Lock / Wait Mode', 'string'),
    ('wait_ms', 'Wait Latency', 'number', 'ms'),
]
PG_LOCK_MATRIX = [
    ('orders', 'RowExcl', 32.4), ('orders', 'TupleLock', 142.3), ('orders', 'ShareUpd', 18.6), ('orders', 'AccessExcl', 6.2), ('orders', 'IO:Read', 24.0),
    ('ledger_entries', 'RowExcl', 41.2), ('ledger_entries', 'TupleLock', 28.5), ('ledger_entries', 'ShareUpd', 36.4), ('ledger_entries', 'AccessExcl', 4.0), ('ledger_entries', 'IO:Read', 164.8),
    ('sessions', 'RowExcl', 19.5), ('sessions', 'TupleLock', 12.0), ('sessions', 'ShareUpd', 88.4), ('sessions', 'AccessExcl', 2.4), ('sessions', 'IO:Read', 54.2),
    ('webhooks_outbox', 'RowExcl', 48.2), ('webhooks_outbox', 'TupleLock', 62.0), ('webhooks_outbox', 'ShareUpd', 22.8), ('webhooks_outbox', 'AccessExcl', 1.8), ('webhooks_outbox', 'IO:Read', 14.5),
    ('audit_events', 'RowExcl', 11.4), ('audit_events', 'TupleLock', 6.8), ('audit_events', 'ShareUpd', 14.2), ('audit_events', 'AccessExcl', 0.9), ('audit_events', 'IO:Read', 118.9),
    ('invoices', 'RowExcl', 16.2), ('invoices', 'TupleLock', 9.4), ('invoices', 'ShareUpd', 11.8), ('invoices', 'AccessExcl', 1.2), ('invoices', 'IO:Read', 31.6),
]

PG_SCAN_EFFICIENCY_COLS = [
    ('table_name', 'Table', 'string'),
    ('idx_scans', 'Index Scans/s', 'number'),
    ('seq_scans', 'Seq Scans/s', 'number'),
]
PG_SCAN_EFFICIENCY = [
    ('ledger_entries', 340, 295),
    ('orders', 1480, 42),
    ('audit_events', 210, 268),
    ('sessions', 520, 146),
    ('webhooks_outbox', 960, 28),
    ('invoices', 840, 18),
    ('products', 1120, 22),
    ('api_keys', 1640, 4),
]

PG_BLOAT_COLS = [
    ('table_name', 'Table', 'string'),
    ('schema_name', 'Schema', 'string'),
    ('size_gib', 'Disk Footprint', 'number', 'GiB'),
    ('bloat_pct', 'Dead-Tuple Bloat', 'number', '%'),
]
PG_BLOAT = [
    ('ledger_entries', 'billing', 186.4, 31.8),
    ('invoices', 'billing', 64.2, 11.4),
    ('orders', 'public', 142.0, 24.5),
    ('sessions', 'public', 78.6, 42.1),
    ('products', 'public', 22.4, 4.8),
    ('api_keys', 'public', 8.4, 2.4),
    ('audit_events', 'audit', 214.5, 16.0),
    ('webhooks_outbox', 'events', 94.2, 36.7),
]

PG_TABLE_RISK_COLS = [
    ('table_name', 'Table', 'string'),
    ('schema_name', 'Schema', 'string'),
    ('seq_scans_min', 'Seq Scans / min', 'number', 'scans/m'),
    ('bloat_pct', 'Dead-Tuple Bloat', 'number', '%'),
    ('size_gib', 'Footprint', 'number', 'GiB'),
    ('status', 'Risk Tier', 'string'),
]
PG_TABLE_RISK = [
    ('ledger_entries', 'billing', 295, 31.8, 186.4, 'Critical'),
    ('sessions', 'public', 146, 42.1, 78.6, 'Critical'),
    ('audit_events', 'audit', 268, 16.0, 214.5, 'Warning'),
    ('webhooks_outbox', 'events', 28, 36.7, 94.2, 'Warning'),
    ('orders', 'public', 42, 24.5, 142.0, 'Warning'),
    ('invoices', 'billing', 18, 11.4, 64.2, 'Healthy'),
    ('products', 'public', 22, 4.8, 22.4, 'Healthy'),
    ('api_keys', 'public', 4, 2.4, 8.4, 'Healthy'),
]

PG_LATENCY_BOX_COLS = [
    ('table_name', 'Table', 'string'),
    ('min_ms', 'Min', 'number', 'ms'),
    ('q1_ms', 'Q1', 'number', 'ms'),
    ('median_ms', 'Median', 'number', 'ms'),
    ('q3_ms', 'Q3', 'number', 'ms'),
    ('max_ms', 'Max', 'number', 'ms'),
    ('mean_ms', 'Mean', 'number', 'ms'),
    ('outliers', 'Outliers', 'string'),
    ('status', 'State', 'string'),
]
PG_LATENCY_BOX = [
    ('ledger_entries', 14.0, 48.0, 92.4, 164.0, 238.0, 118.2, '[286, 318]', 'Critical'),
    ('orders', 6.2, 18.4, 42.6, 112.0, 184.0, 68.4, '[244, 276]', 'Critical'),
    ('audit_events', 18.0, 42.0, 74.0, 118.5, 172.0, 84.5, '[215]', 'Warning'),
    ('sessions', 5.0, 16.5, 38.2, 78.4, 128.0, 49.6, '[168, 192]', 'Warning'),
    ('webhooks_outbox', 4.2, 12.0, 24.8, 46.0, 82.0, 31.4, '[104]', 'Warning'),
    ('invoices', 3.4, 9.2, 18.4, 31.6, 54.0, 21.8, '', 'Healthy'),
    ('products', 2.8, 7.6, 14.2, 24.8, 42.0, 16.4, '', 'Healthy'),
    ('api_keys', 0.8, 1.9, 3.4, 5.2, 9.8, 3.8, '', 'Healthy'),
]

PG_TOPOLOGY_COLS = [
    ('source', 'Source', 'string'),
    ('target', 'Target', 'string'),
    ('value', 'Traffic', 'number', 'tx/s'),
    ('status', 'State', 'string'),
    ('latency_ms', 'p95 Latency', 'number', 'ms'),
    ('error_pct', 'Error Rate', 'number', '%'),
    ('trend', 'Throughput Trend', 'string'),
]
PG_TOPOLOGY = [
    ('Checkout API', 'PgBouncer (TX)', 2420, 'Healthy', 8.4, 0.04, [1980, 2060, 2140, 2210, 2290, 2360, 2310, 2390, 2450, 2410, 2440, 2420]),
    ('Billing Worker', 'PgBouncer (TX)', 1180, 'Elevated', 42.6, 0.34, [820, 860, 910, 960, 1020, 1080, 1110, 1140, 1190, 1160, 1170, 1180]),
    ('Admin & BI', 'Analytics Pool', 680, 'Elevated', 164.2, 0.52, [410, 440, 480, 520, 590, 620, 640, 660, 690, 670, 685, 680]),
    ('PgBouncer (TX)', 'Postgres Primary', 3600, 'Healthy', 14.8, 0.08, [2940, 3080, 3190, 3260, 3380, 3490, 3440, 3520, 3610, 3570, 3620, 3600]),
    ('Postgres Primary', 'Sync Replica (US-E)', 1840, 'Healthy', 6.2, 0.01, [1520, 1590, 1640, 1680, 1730, 1790, 1760, 1810, 1850, 1820, 1845, 1840]),
    ('Postgres Primary', 'Async Replica (EU-W)', 1120, 'Healthy', 18.4, 0.02, [920, 950, 990, 1010, 1040, 1080, 1060, 1100, 1130, 1110, 1125, 1120]),
    ('Postgres Primary', 'WAL Archive (S3)', 420, 'Healthy', 34.0, 0.00, [340, 355, 370, 380, 395, 410, 405, 415, 428, 418, 422, 420]),
    ('Analytics Pool', 'Async Replica (EU-W)', 680, 'Elevated', 148.5, 0.41, [420, 460, 510, 540, 590, 610, 635, 650, 675, 665, 678, 680]),
]

PG_TRACES = [
    {'traceId': 'db0194a8c3f21001', 'service': 'postgres-primary', 'operation': 'SELECT ledger_entries (Seq Scan)', 'durationMs': 184.6, 'status': 'error', 'offsetSeconds': 42, 'labels': {'table': 'ledger_entries'}},
    {'traceId': 'db0194a8c3f21002', 'service': 'checkout', 'operation': 'POST /orders · UPDATE orders (Lock:tuple)', 'durationMs': 142.3, 'status': 'error', 'offsetSeconds': 118, 'labels': {'table': 'orders'}},
    {'traceId': 'db0194a8c3f21003', 'service': 'postgres-primary', 'operation': 'VACUUM ANALYZE public.sessions', 'durationMs': 312.8, 'status': 'ok', 'offsetSeconds': 194, 'labels': {'table': 'sessions'}},
    {'traceId': 'db0194a8c3f21004', 'service': 'billing', 'operation': 'INSERT events.webhooks_outbox · WALWrite', 'durationMs': 48.2, 'status': 'ok', 'offsetSeconds': 286, 'labels': {'table': 'webhooks_outbox'}},
    {'traceId': 'db0194a8c3f21005', 'service': 'postgres-primary', 'operation': 'SELECT count(*) FROM audit_events (Seq Scan)', 'durationMs': 118.9, 'status': 'ok', 'offsetSeconds': 364, 'labels': {'table': 'audit_events'}},
    {'traceId': 'db0194a8c3f21006', 'service': 'billing', 'operation': 'SELECT invoices WHERE customer_id = $1', 'durationMs': 34.7, 'status': 'ok', 'offsetSeconds': 442, 'labels': {'table': 'invoices'}},
    {'traceId': 'db0194a8c3f21007', 'service': 'catalog', 'operation': 'SELECT products JOIN inventory', 'durationMs': 28.5, 'status': 'ok', 'offsetSeconds': 518, 'labels': {'table': 'products'}},
    {'traceId': 'db0194a8c3f21008', 'service': 'kube-apiserver', 'operation': 'SELECT api_keys WHERE prefix = $1', 'durationMs': 4.2, 'status': 'ok', 'offsetSeconds': 590, 'labels': {'table': 'api_keys'}},
]

PG_ADVISORIES_COLS = [('table_name', 'Table', 'string'), ('title', 'Recommendation', 'string'), ('subtitle', 'Target', 'string'), ('detail', 'Impact', 'string'), ('saving', 'Est. Latency Drop', 'number', 'ms'), ('emoji', 'Icon', 'string'), ('status', 'Priority', 'string')]
PG_ADVISORIES = [
    ('ledger_entries', 'Create composite index on ledger_entries(account_id, created_at DESC)', 'billing.ledger_entries · 186 GiB', 'Eliminates 1,420/min sequential scans; drops p95 from 185 ms to ~9 ms.', 176, '🐘', 'Critical'),
    ('orders', 'Shorten billing-worker FOR UPDATE transaction on orders', 'public.orders · 142 ms TupleLock', 'Eliminates checkout UPDATE blocking chains and drops lock wait p95 by 84%.', 118, '🔒', 'Critical'),
    ('sessions', 'Tune autovacuum scale factor (0.02) on sessions', 'public.sessions · 42% bloat', 'Shortens dead-tuple sawtooth cycle and reclaims ~31 GiB of heap pages.', 58, '🧹', 'Warning'),
    ('audit_events', 'Drop unused idx_audit_legacy_actor_ts & add (org_id, created_at)', 'audit.audit_events · 268 seq/s', 'Reclaims 11.4 GiB SSD and replaces count(*) sequential scans with index-only scans.', 94, '💾', 'Warning'),
    ('webhooks_outbox', 'Partition webhooks_outbox by day & switch to detach retention', 'events.webhooks_outbox · 36.7% bloat', 'Removes DELETE vacuum churn and trims WAL write amplification by 18%.', 32, '📦', 'Warning'),
    ('invoices', 'Add partial index on invoices(customer_id) WHERE paid = false', 'billing.invoices · 64.2 GiB', 'Cuts unpaid-invoice lookup heap fetches by 72% during billing cycles.', 22, '📄', 'Info'),
    ('products', 'Cover inventory join with INCLUDE (qty) on inventory(product_id)', 'public.products · 22.4 GiB', 'Converts catalog SKU join to an index-only scan under peak storefront load.', 14, '⚡', 'Info'),
    ('api_keys', 'Relation healthy — 99.9% buffer cache hit & 4.2 ms mean', 'public.api_keys · 8.4 GiB', 'Prefix B-tree index stays memory-resident; no tuning action required.', 1, '✅', 'Ok'),
]

# ---------------------------------------------------------------------------
# Frontend Health & Web Vitals fixtures
# ---------------------------------------------------------------------------
FE_SUMMARY = [
    series('LCP p75', {'stat': 'lcp'}, 1.82, profile='latency', amount=.16, min=.8),
    series('INP p75', {'stat': 'inp'}, 118, profile='latency', amount=.22, min=40),
    series('CLS p75', {'stat': 'cls'}, 0.042, profile='level', amount=.08, min=0.01, max=0.35),
    series('JS Error Rate', {'stat': 'js-err'}, 0.18, profile='errors', amount=.5),
    series('API Fetch p95', {'stat': 'api-p95'}, 214, profile='latency', amount=.2, min=60),
    series('Active Sessions', {'stat': 'sessions'}, 18.4, profile='traffic', amount=.25, night=.28),
]

FE_CWV_TREND = [
    series('LCP p75', {'vital': 'LCP'}, 1.82, profile='latency', amount=.18, min=.9),
    series('FCP p75', {'vital': 'FCP'}, 1.04, profile='latency', amount=.15, min=.45),
    series('TTFB p75', {'vital': 'TTFB'}, 0.42, profile='latency', amount=.2, min=.15),
]

FE_LCP_BUCKETS = []
for _b in [500, 1000, 1500, 2000, 2500, 3500, 5000, None]:
    _lbl = '+Inf' if _b is None else str(_b)
    FE_LCP_BUCKETS.append(
        series('≤ ' + _lbl + ' ms' if _b else 'All page loads', {'le': _lbl}, 2400,
               profile='histogram', median=1520, spread=.46, group='fe/lcp', **({'le': _b} if _b else {}))
    )

FE_ROUTES_COLS = [
    ('route', 'Route', 'string'),
    ('lcp_ms', 'LCP p75', 'number', 'ms'),
    ('inp_ms', 'INP p75', 'number', 'ms'),
    ('bundle_kb', 'JS Bundle', 'number', 'KB'),
    ('errors', 'JS Errors', 'number'),
    ('trend', 'LCP Trend', 'string'),
    ('status', 'Web Vitals', 'string'),
]
FE_ROUTES = [
    ('/checkout', 2680, 234, 312, 148, [1820, 1940, 2020, 2180, 2340, 2490, 2580, 2610, 2650, 2680, 2640, 2680], 'Poor'),
    ('/catalog/[slug]', 1940, 142, 248, 42, [1720, 1780, 1810, 1840, 1890, 1920, 1880, 1910, 1950, 1930, 1920, 1940], 'Needs Work'),
    ('/dashboard', 2180, 188, 384, 67, [1920, 1980, 2010, 2080, 2120, 2150, 2110, 2140, 2190, 2160, 2170, 2180], 'Needs Work'),
    ('/search', 1420, 96, 178, 19, [1380, 1410, 1390, 1440, 1420, 1400, 1410, 1430, 1420, 1410, 1420, 1420], 'Passing'),
    ('/cart', 1580, 114, 196, 28, [1490, 1520, 1540, 1560, 1550, 1590, 1570, 1560, 1580, 1570, 1580, 1580], 'Passing'),
    ('/account/billing', 1760, 128, 224, 31, [1640, 1680, 1710, 1730, 1720, 1750, 1740, 1760, 1750, 1770, 1760, 1760], 'Passing'),
    ('/onboarding', 1290, 82, 146, 11, [1260, 1280, 1270, 1290, 1280, 1300, 1290, 1280, 1290, 1285, 1290, 1290], 'Passing'),
    ('/settings', 1140, 68, 132, 6, [1110, 1130, 1120, 1140, 1130, 1150, 1140, 1130, 1140, 1135, 1140, 1140], 'Passing'),
]

FE_BUNDLES_COLS = [
    ('chunk', 'Chunk / Asset', 'string'),
    ('group', 'Bundle Layer', 'string'),
    ('gzip_kb', 'Gzipped Size', 'number', 'KB'),
    ('unused_pct', 'Unused JS', 'number', '%'),
]
FE_BUNDLES = [
    ('react-runtime', 'App Core', 54.2, 8.4),
    ('router-state', 'App Core', 38.6, 12.1),
    ('design-system', 'App Core', 62.4, 24.0),
    ('chart-engine', 'Charts & Viz', 118.5, 34.2),
    ('map-topo-data', 'Charts & Viz', 84.0, 48.6),
    ('payments-sdk', 'Auth & Payments', 76.2, 29.4),
    ('oidc-session', 'Auth & Payments', 28.8, 14.0),
    ('analytics-tag', 'Third-Party', 46.5, 64.2),
    ('support-widget', 'Third-Party', 58.0, 71.5),
]

FE_BROWSER_ERRORS_COLS = [
    ('browser', 'Browser', 'string'),
    ('js_runtime', 'JS Runtime', 'number'),
    ('network_cors', 'Network / CORS', 'number'),
    ('hydration', 'Hydration', 'number'),
]
FE_BROWSER_ERRORS = [
    ('Chrome Desktop', 84, 42, 18),
    ('Safari iOS', 142, 76, 54),
    ('Chrome Android', 96, 68, 29),
    ('Firefox', 34, 22, 11),
    ('Edge', 28, 19, 9),
    ('In-App WebView', 118, 94, 47),
]

FE_GEO_UX_COLS = [('label', 'Metro', 'string'), ('latitude', 'Lat', 'number'), ('longitude', 'Lng', 'number'), ('value', 'LCP p75', 'number', 'ms'), ('status', 'State', 'string')]
FE_GEO_UX = [
    ('San Francisco', 37.77, -122.42, 1340, 'Healthy'),
    ('New York', 40.71, -74.01, 1480, 'Healthy'),
    ('Toronto', 43.65, -79.38, 1520, 'Healthy'),
    ('London', 51.51, -0.13, 1610, 'Healthy'),
    ('Frankfurt', 50.11, 8.68, 1540, 'Healthy'),
    ('Paris', 48.86, 2.35, 1690, 'Healthy'),
    ('Stockholm', 59.33, 18.07, 1490, 'Healthy'),
    ('São Paulo', -23.55, -46.63, 2480, 'Elevated'),
    ('Mumbai', 19.08, 72.88, 2840, 'Degraded'),
    ('Singapore', 1.35, 103.82, 1620, 'Healthy'),
    ('Tokyo', 35.68, 139.69, 1410, 'Healthy'),
    ('Sydney', -33.87, 151.21, 1580, 'Healthy'),
    ('Melbourne', -37.81, 144.96, 1640, 'Healthy'),
    ('Dubai', 25.2, 55.27, 2190, 'Elevated'),
    ('Johannesburg', -26.2, 28.05, 2910, 'Degraded'),
]

FE_TRACES = [
    {'traceId': 'fe0194a8c3f22001', 'service': 'storefront-web', 'operation': 'NAVIGATE /checkout · hydrate', 'durationMs': 318.4, 'status': 'error', 'offsetSeconds': 35},
    {'traceId': 'fe0194a8c3f22002', 'service': 'storefront-web', 'operation': 'FETCH /api/v2/cart/summary', 'durationMs': 142.0, 'status': 'ok', 'offsetSeconds': 104},
    {'traceId': 'fe0194a8c3f22003', 'service': 'checkout-spa', 'operation': 'POST api.stripe.com/v1/intents', 'durationMs': 264.5, 'status': 'ok', 'offsetSeconds': 198},
    {'traceId': 'fe0194a8c3f22004', 'service': 'admin-console', 'operation': 'GET /api/dashboards/overview', 'durationMs': 94.8, 'status': 'ok', 'offsetSeconds': 340},
]

# ---------------------------------------------------------------------------
# Product & API Delivery · Component View fixtures
# ---------------------------------------------------------------------------
PROD_SUMMARY = [
    series('Deploy Frequency', {'stat': 'deploys'}, 14.2, profile='traffic', amount=.2, night=.4),
    series('Lead Time for Changes', {'stat': 'lead-time'}, 28.4, profile='latency', amount=.18, min=10),
    series('Change Failure Rate', {'stat': 'cfr'}, 1.4, profile='errors', amount=.45, min=0.2),
    series('API Availability', {'stat': 'availability'}, 99.96, profile='level', amount=.002, min=99.4, max=100),
    series('Checkout Conversion', {'stat': 'conversion'}, 4.82, profile='traffic', amount=.12, night=.75),
    series('Active Rollouts', {'stat': 'rollouts'}, 7, profile='walk', amount=.18, integer=True, min=2),
]

PROD_DORA_COLS = [('week', 'Week', 'string'), ('deploys', 'Deployments', 'number'), ('canaries', 'Canaries', 'number'), ('rollbacks', 'Rollbacks', 'number')]
PROD_DORA = [
    ('W42', 64, 18, 2),
    ('W43', 72, 22, 1),
    ('W44', 81, 26, 3),
    ('W45', 78, 24, 1),
    ('W46', 92, 31, 2),
    ('W47', 98, 34, 1),
    ('W48', 104, 38, 1),
    ('W49', 96, 35, 2),
]

PROD_COMPONENTS_COLS = [
    ('component', 'Product Component', 'string'),
    ('owner', 'Team', 'string'),
    ('slo_pct', '30d SLO', 'number', '%'),
    ('p95_ms', 'p95 Latency', 'number', 'ms'),
    ('trend', 'Usage Trend', 'string'),
    ('status', 'Health', 'string'),
]
PROD_COMPONENTS = [
    ('Checkout Flow', 'checkout', 99.91, 148, [82, 86, 84, 91, 95, 98, 94, 96, 102, 108, 105, 109], 'Healthy'),
    ('Billing Engine', 'billing', 99.78, 242, [44, 46, 48, 52, 58, 64, 62, 68, 72, 74, 71, 76], 'Degraded'),
    ('Search & Catalog', 'growth', 99.95, 74, [120, 128, 134, 142, 138, 146, 152, 149, 156, 161, 158, 164], 'Healthy'),
    ('GraphQL BFF', 'platform', 99.96, 62, [260, 274, 282, 294, 305, 312, 308, 319, 326, 334, 338, 342], 'Healthy'),
    ('Webhook Dispatcher', 'platform', 99.84, 196, [51, 56, 62, 78, 84, 72, 68, 74, 86, 92, 88, 91], 'Warning'),
    ('Postgres Primary', 'data', 99.94, 24, [132, 138, 141, 145, 149, 154, 151, 156, 160, 158, 161, 162], 'Healthy'),
    ('Stripe Gateway', 'payments', 99.88, 186, [34, 36, 38, 41, 43, 45, 42, 44, 46, 45, 47, 48], 'Warning'),
    ('Web & Mobile App', 'experience', 99.97, 54, [290, 302, 310, 318, 324, 330, 326, 334, 340, 336, 341, 342], 'Healthy'),
]

PROD_MATRIX_COLS = [('component', 'Component', 'string'), ('dependency', 'Dependency', 'string'), ('latency_ms', 'p95 Impact', 'number', 'ms')]
PROD_MATRIX = [
    ('Checkout', 'Postgres', 42), ('Checkout', 'Redis', 6), ('Checkout', 'Kafka', 14), ('Checkout', 'Stripe', 128), ('Checkout', 'GitHub', 0), ('Checkout', 'K8s API', 18),
    ('Billing', 'Postgres', 148), ('Billing', 'Redis', 8), ('Billing', 'Kafka', 19), ('Billing', 'Stripe', 164), ('Billing', 'GitHub', 0), ('Billing', 'K8s API', 12),
    ('Search', 'Postgres', 18), ('Search', 'Redis', 4), ('Search', 'Kafka', 11), ('Search', 'Stripe', 0), ('Search', 'GitHub', 0), ('Search', 'K8s API', 9),
    ('Identity', 'Postgres', 12), ('Identity', 'Redis', 3), ('Identity', 'Kafka', 6), ('Identity', 'Stripe', 0), ('Identity', 'GitHub', 74), ('Identity', 'K8s API', 14),
    ('Webhooks', 'Postgres', 34), ('Webhooks', 'Redis', 7), ('Webhooks', 'Kafka', 28), ('Webhooks', 'Stripe', 62), ('Webhooks', 'GitHub', 92), ('Webhooks', 'K8s API', 22),
]

PROD_TOPOLOGY_COLS = [
    ('source', 'Source', 'string'),
    ('target', 'Target', 'string'),
    ('value', 'Traffic', 'number', 'req/s'),
    ('status', 'State', 'string'),
    ('latency_ms', 'p95 Latency', 'number', 'ms'),
    ('error_pct', 'Error Rate', 'number', '%'),
    ('trend', 'Throughput Trend', 'string'),
]
PROD_TOPOLOGY = [
    ('Web & Mobile App', 'GraphQL BFF', 3420, 'Healthy', 58.2, 0.06, [2840, 2920, 3010, 3090, 3180, 3240, 3210, 3290, 3360, 3340, 3390, 3420]),
    ('GraphQL BFF', 'Checkout Flow', 1240, 'Healthy', 144.6, 0.14, [980, 1020, 1060, 1110, 1140, 1180, 1160, 1190, 1220, 1210, 1235, 1240]),
    ('GraphQL BFF', 'Search & Catalog', 1480, 'Healthy', 72.4, 0.05, [1190, 1240, 1280, 1310, 1350, 1390, 1370, 1410, 1450, 1440, 1470, 1480]),
    ('GraphQL BFF', 'Billing Engine', 700, 'Elevated', 238.5, 0.68, [490, 520, 540, 580, 610, 640, 630, 660, 685, 678, 692, 700]),
    ('Checkout Flow', 'Postgres Primary', 980, 'Healthy', 18.4, 0.04, [790, 820, 845, 875, 905, 930, 915, 945, 965, 960, 975, 980]),
    ('Checkout Flow', 'Stripe Gateway', 420, 'Healthy', 182.0, 0.22, [340, 352, 365, 378, 390, 402, 396, 408, 418, 412, 416, 420]),
    ('Billing Engine', 'Postgres Primary', 640, 'Elevated', 146.2, 0.48, [460, 490, 515, 540, 570, 595, 585, 610, 628, 622, 635, 640]),
    ('Billing Engine', 'Webhook Dispatcher', 310, 'Elevated', 194.0, 0.54, [210, 228, 240, 256, 272, 284, 278, 290, 304, 298, 306, 310]),
    ('Webhook Dispatcher', 'GitHub / External', 280, 'Healthy', 92.8, 0.18, [205, 218, 226, 238, 248, 258, 254, 264, 274, 270, 276, 280]),
]

PROD_ROLLOUTS_COLS = [('title', 'Rollout / Experiment', 'string'), ('subtitle', 'Scope', 'string'), ('detail', 'Signal Summary', 'string'), ('weight', 'Traffic %', 'number', '%'), ('emoji', 'Icon', 'string'), ('status', 'Status', 'string')]
PROD_ROLLOUTS = [
    ('checkout-v4-express-pay canary', 'prod-us-east · 25% canary', 'Conversion +0.41%, p95 latency flat at 144 ms, 0 new 5xx errors.', 25, '🚀', 'Ok'),
    ('billing-ledger-index-migration', 'billing-db · online DDL', 'CONCURRENTLY build 78% complete; replication lag steady at 18 ms.', 78, '🐘', 'Info'),
    ('webhook-backoff-jitter-v2', 'platform · 50% rollout', 'Retry queue depth down 41%; GitHub API 429 rate dropped to zero.', 50, '🐙', 'Ok'),
    ('search-rerank-semantic-beta', 'growth · 15% experiment', 'Click-through +6.2%, p95 +18 ms — watching memory headroom.', 15, '🔎', 'Warning'),
]

# ---------------------------------------------------------------------------
# Per-Component Deep Dive fixtures (drilldown target for topology & table)
# ---------------------------------------------------------------------------
COMPONENT_SPECS = [
    # (name, rps, p50, p95, p99, err_pct, slo_pct, cpu_pct, mem_pct, pool_pct, queue_pct, instances, outbound_rps, svc_slug, endpoints)
    ('Checkout Flow', 1240, 48, 148, 264, 0.14, 99.91, 64.2, 71.8, 78.4, 28.5, 12, 1400, 'checkout', [
        ('POST /v2/checkout/confirm', 148.4, 520, 0.18, [122, 126, 130, 134, 138, 142, 140, 144, 149, 146, 147, 148], 'Healthy'),
        ('POST /v2/checkout/authorize', 184.2, 420, 0.22, [158, 162, 168, 171, 175, 180, 177, 182, 186, 183, 185, 184], 'Warning'),
        ('GET /v2/checkout/cart-quote', 34.6, 190, 0.04, [31, 32, 33, 34, 33, 35, 34, 35, 34, 35, 34, 35], 'Healthy'),
        ('POST /v2/checkout/tax-calc', 62.1, 110, 0.06, [54, 56, 58, 59, 60, 61, 60, 62, 61, 62, 61, 62], 'Healthy'),
    ]),
    ('Billing Engine', 700, 86, 242, 438, 0.68, 99.78, 84.6, 81.2, 91.4, 68.2, 8, 950, 'billing', [
        ('POST /v1/invoices/finalize', 248.6, 260, 0.84, [164, 178, 192, 204, 218, 229, 224, 236, 246, 241, 245, 249], 'Degraded'),
        ('POST /v1/ledger/post-entry', 186.4, 220, 0.56, [132, 140, 148, 156, 164, 172, 169, 176, 184, 181, 185, 186], 'Warning'),
        ('POST /v1/subscriptions/renew', 214.0, 140, 0.72, [148, 158, 168, 178, 188, 196, 194, 202, 211, 208, 212, 214], 'Degraded'),
        ('GET /v1/accounts/balance', 38.2, 80, 0.08, [34, 35, 36, 37, 36, 38, 37, 38, 37, 38, 38, 38], 'Healthy'),
    ]),
    ('Search & Catalog', 1480, 24, 74, 136, 0.05, 99.95, 52.4, 68.5, 44.2, 19.0, 16, 420, 'search', [
        ('GET /v2/search/instant', 74.2, 820, 0.06, [66, 68, 70, 71, 72, 74, 72, 73, 75, 73, 74, 74], 'Healthy'),
        ('GET /v2/catalog/skus/{id}', 22.8, 410, 0.03, [20, 21, 21, 22, 22, 23, 22, 23, 22, 23, 22, 23], 'Healthy'),
        ('POST /v2/search/rerank', 92.4, 160, 0.09, [78, 81, 84, 86, 88, 90, 89, 91, 93, 91, 92, 92], 'Healthy'),
        ('GET /v2/catalog/facets', 41.5, 90, 0.04, [38, 39, 40, 40, 41, 41, 40, 41, 42, 41, 41, 42], 'Healthy'),
    ]),
    ('GraphQL BFF', 3420, 21, 62, 128, 0.06, 99.96, 58.8, 62.4, 54.0, 24.6, 20, 3420, 'graphql-bff', [
        ('QUERY StorefrontCheckout', 112.4, 1240, 0.12, [96, 99, 102, 105, 107, 109, 108, 110, 113, 111, 112, 112], 'Healthy'),
        ('QUERY CatalogSearchFeed', 58.6, 1480, 0.04, [52, 53, 55, 56, 56, 58, 57, 58, 59, 58, 59, 59], 'Healthy'),
        ('MUTATION BillingUpgradePlan', 218.2, 420, 0.42, [168, 176, 184, 192, 198, 206, 202, 210, 216, 214, 217, 218], 'Warning'),
        ('QUERY SessionViewer', 14.2, 280, 0.02, [13, 13, 14, 14, 14, 14, 14, 14, 14, 14, 14, 14], 'Healthy'),
    ]),
    ('Webhook Dispatcher', 310, 64, 196, 362, 0.54, 99.84, 71.2, 66.8, 79.5, 82.4, 6, 280, 'webhooks', [
        ('POST github.com/webhooks/deliver', 194.0, 140, 0.62, [142, 152, 160, 168, 176, 182, 178, 186, 194, 190, 193, 194], 'Warning'),
        ('POST partner.hook/invoice.paid', 162.8, 95, 0.48, [128, 134, 140, 146, 152, 156, 154, 159, 163, 161, 162, 163], 'Warning'),
        ('JOB retry-dlq-sweeper', 88.4, 45, 0.24, [72, 75, 78, 80, 82, 84, 83, 86, 88, 87, 88, 88], 'Healthy'),
        ('JOB signature-hmac-sign', 12.6, 30, 0.01, [11, 12, 12, 12, 12, 13, 12, 13, 12, 13, 13, 13], 'Healthy'),
    ]),
    ('Postgres Primary', 1620, 8, 24, 94, 0.08, 99.94, 68.4, 82.6, 86.5, 34.2, 3, 1120, 'postgres-primary', [
        ('SELECT ledger_entries (account_id)', 184.6, 480, 0.34, [92, 108, 124, 138, 148, 162, 158, 169, 178, 181, 183, 185], 'Warning'),
        ('UPDATE orders SET status = $2', 42.3, 620, 0.06, [31, 34, 36, 38, 39, 41, 40, 41, 43, 42, 42, 42], 'Healthy'),
        ('INSERT webhooks_outbox', 18.4, 340, 0.02, [15, 16, 16, 17, 17, 18, 17, 18, 18, 18, 18, 18], 'Healthy'),
        ('WAL streaming replication flush', 14.2, 180, 0.01, [12, 12, 13, 13, 13, 14, 14, 14, 14, 14, 14, 14], 'Healthy'),
    ]),
    ('Stripe Gateway', 420, 92, 186, 324, 0.22, 99.88, 38.4, 44.2, 62.0, 29.4, 4, 420, 'stripe-gateway', [
        ('POST api.stripe.com/v1/payment_intents', 186.2, 240, 0.24, [158, 162, 168, 172, 176, 180, 178, 182, 186, 184, 185, 186], 'Warning'),
        ('POST api.stripe.com/v1/charges/capture', 142.8, 110, 0.18, [124, 128, 132, 135, 138, 140, 139, 141, 143, 142, 143, 143], 'Healthy'),
        ('POST api.stripe.com/v1/refunds', 128.4, 45, 0.14, [112, 116, 118, 121, 123, 126, 124, 127, 129, 128, 128, 128], 'Healthy'),
        ('GET api.stripe.com/v1/customers', 74.6, 25, 0.05, [68, 70, 71, 72, 72, 74, 73, 74, 75, 74, 75, 75], 'Healthy'),
    ]),
    ('Web & Mobile App', 3420, 18, 54, 112, 0.09, 99.97, 41.2, 48.6, 36.4, 14.2, 24, 3420, 'storefront-web', [
        ('ROUTE /checkout (Hydrate + GraphQL)', 168.4, 1120, 0.14, [142, 148, 152, 156, 160, 164, 162, 165, 169, 167, 168, 168], 'Healthy'),
        ('ROUTE /catalog/[slug]', 64.2, 1380, 0.05, [56, 58, 59, 61, 62, 63, 62, 63, 64, 64, 64, 64], 'Healthy'),
        ('ROUTE /account/billing', 94.8, 540, 0.12, [82, 84, 86, 88, 90, 92, 91, 93, 95, 94, 95, 95], 'Healthy'),
        ('ROUTE /search', 42.6, 380, 0.04, [38, 39, 40, 41, 41, 42, 41, 42, 43, 42, 43, 43], 'Healthy'),
    ]),
    ('GitHub / External', 280, 44, 94, 188, 0.18, 99.92, 26.4, 31.8, 48.0, 21.5, 4, 280, 'github-external', [
        ('POST api.github.com/repos/deployments', 94.2, 130, 0.21, [78, 82, 84, 86, 88, 91, 89, 92, 95, 93, 94, 94], 'Healthy'),
        ('POST api.github.com/check-runs', 82.6, 90, 0.16, [72, 74, 76, 78, 79, 81, 80, 82, 83, 82, 83, 83], 'Healthy'),
        ('GET api.github.com/rate_limit', 28.4, 40, 0.04, [24, 25, 26, 26, 27, 28, 27, 28, 29, 28, 28, 28], 'Healthy'),
        ('POST hooks.slack.com/services', 64.8, 20, 0.11, [58, 60, 61, 62, 63, 64, 63, 64, 65, 64, 65, 65], 'Healthy'),
    ]),
]

COMP_SUMMARY = []
COMP_TRAFFIC = []
COMP_LATENCY = []
COMP_DIRECTIONAL = []
COMP_SATURATION = []
COMP_ENDPOINTS_COLS = [
    ('component', 'Component', 'string'),
    ('operation', 'Operation / Endpoint', 'string'),
    ('p95_ms', 'p95 Latency', 'number', 'ms'),
    ('rpm', 'Calls/min', 'number'),
    ('error_pct', 'Error %', 'number', '%'),
    ('trend', 'Latency Trend', 'string'),
    ('status', 'Status', 'string'),
]
COMP_ENDPOINTS = []
COMP_TOPOLOGY_COLS = [('component', 'Component', 'string'), *PROD_TOPOLOGY_COLS]
COMP_TOPOLOGY = []
COMP_TRACES = []

for _idx, (_name, _rps, _p50, _p95, _p99, _err, _slo, _cpu, _mem, _pool, _queue, _inst, _out, _slug, _eps) in enumerate(COMPONENT_SPECS):
    COMP_SUMMARY.extend([
        series('Request Rate', {'component': _name, 'stat': 'rps'}, _rps, profile='traffic', amount=.22, night=.42),
        series('p95 Latency', {'component': _name, 'stat': 'p95'}, _p95, profile='latency', amount=.24, min=max(2, _p50 * 0.4)),
        series('Error Rate', {'component': _name, 'stat': 'err'}, _err, profile='errors', amount=.5, min=0.01),
        series('30d Availability', {'component': _name, 'stat': 'slo'}, _slo, profile='level', amount=.002, min=99.2, max=100),
        series('CPU Saturation', {'component': _name, 'stat': 'cpu'}, _cpu, profile='saturation', max=100),
        series('Active Pods', {'component': _name, 'stat': 'instances'}, _inst, profile='walk', amount=.12, integer=True, min=1),
    ])
    COMP_TRAFFIC.extend([
        series('2xx Success', {'component': _name, 'class': '2xx'}, round(_rps * (1 - _err / 100 - 0.015), 1), profile='traffic', amount=.22, night=.4),
        series('4xx Client', {'component': _name, 'class': '4xx'}, round(_rps * 0.015, 1), profile='traffic', amount=.3, night=.48),
        series('5xx Server', {'component': _name, 'class': '5xx'}, round(max(0.2, _rps * _err / 100), 1), profile='errors', amount=.65),
    ])
    COMP_LATENCY.extend([
        series('p50 Median', {'component': _name, 'quantile': 'p50'}, _p50, profile='latency', amount=.14, min=2),
        series('p95 Tail', {'component': _name, 'quantile': 'p95'}, _p95, profile='latency', amount=.24, min=max(4, _p50)),
        series('p99 Extreme', {'component': _name, 'quantile': 'p99'}, _p99, profile='latency', amount=.32, min=max(8, _p95)),
    ])
    COMP_DIRECTIONAL.extend([
        series('Inbound Requests', {'component': _name, 'direction': 'inbound'}, _rps, profile='traffic', amount=.24, night=.42),
        series('Outbound Downstream Calls', {'component': _name, 'direction': 'outbound'}, _out, profile='traffic', amount=.26, night=.44),
    ])
    COMP_SATURATION.extend([
        series('CPU Utilisation', {'component': _name, 'resource': 'cpu'}, _cpu, profile='saturation', max=100),
        series('Memory Footprint', {'component': _name, 'resource': 'memory'}, _mem, profile='saturation', max=100),
        series('Connection Pool', {'component': _name, 'resource': 'pool'}, _pool, profile='saturation', max=100),
        series('Queue / Backlog', {'component': _name, 'resource': 'queue'}, _queue, profile='saturation', max=100),
    ])
    for _ep in _eps:
        COMP_ENDPOINTS.append((_name, *_ep))
    # Build immediate 1-hop neighborhood topology for this component
    _direct = [row for row in PROD_TOPOLOGY if row[0] == _name or row[1] == _name]
    for _row in _direct:
        COMP_TOPOLOGY.append((_name, *_row))
    # Component-scoped traces (including K8s / Postgres / Stripe / GitHub icons where applicable)
    for _t_i, _ep in enumerate(_eps[:3]):
        COMP_TRACES.append({
            'traceId': f'cp{_idx:02d}94a8c3f2{_t_i:04d}',
            'service': _slug,
            'operation': _ep[0],
            'durationMs': _ep[1],
            'status': 'error' if _ep[5] == 'Degraded' and _t_i == 0 else 'ok',
            'offsetSeconds': 28 + _t_i * 95 + _idx * 7,
            'labels': {'component': _name},
        })


def fixtures():
    out = []
    metric_all_filters = {
        'pg_vacuum_tables': {'table': 'all'},
    }
    for key, s in [
        ('pg_summary', PG_SUMMARY),
        ('pg_wait_events', PG_WAIT_EVENTS),
        ('pg_tx_tuples', PG_TX_TUPLES),
        ('pg_query_latency_bucket', PG_QUERY_BUCKETS),
        ('pg_wal_directional', PG_WAL_DIRECTIONAL),
        ('pg_pools', PG_POOLS),
        ('pg_vacuum_tables', PG_VACUUM_TABLES),
        ('fe_summary', FE_SUMMARY),
        ('fe_cwv_trend', FE_CWV_TREND),
        ('fe_lcp_bucket', FE_LCP_BUCKETS),
        ('prod_summary', PROD_SUMMARY),
        ('comp_summary', COMP_SUMMARY),
        ('comp_traffic', COMP_TRAFFIC),
        ('comp_latency', COMP_LATENCY),
        ('comp_directional', COMP_DIRECTIONAL),
        ('comp_saturation', COMP_SATURATION),
    ]:
        item = {'id': ID + '-' + key.replace('_', '-'), 'metric': 'paprika_example_' + key, 'series': s}
        if key in metric_all_filters:
            item['allFilterValues'] = metric_all_filters[key]
        out.append(item)

    record_all_filters = {
        'pg_slow_queries': {'table_name': 'all'},
        'pg_advisories': {'table_name': 'all'},
    }
    for key, cols, rows in [
        ('pg_slow_queries', PG_SLOW_QUERIES_COLS, PG_SLOW_QUERIES),
        ('pg_lock_matrix', PG_LOCK_MATRIX_COLS, PG_LOCK_MATRIX),
        ('pg_scan_efficiency', PG_SCAN_EFFICIENCY_COLS, PG_SCAN_EFFICIENCY),
        ('pg_bloat_treemap', PG_BLOAT_COLS, PG_BLOAT),
        ('pg_table_risk', PG_TABLE_RISK_COLS, PG_TABLE_RISK),
        ('pg_latency_box', PG_LATENCY_BOX_COLS, PG_LATENCY_BOX),
        ('pg_topology', PG_TOPOLOGY_COLS, PG_TOPOLOGY),
        ('pg_advisories', PG_ADVISORIES_COLS, PG_ADVISORIES),
        ('fe_routes', FE_ROUTES_COLS, FE_ROUTES),
        ('fe_bundles', FE_BUNDLES_COLS, FE_BUNDLES),
        ('fe_browser_errors', FE_BROWSER_ERRORS_COLS, FE_BROWSER_ERRORS),
        ('fe_geo_ux', FE_GEO_UX_COLS, FE_GEO_UX),
        ('prod_dora', PROD_DORA_COLS, PROD_DORA),
        ('prod_components', PROD_COMPONENTS_COLS, PROD_COMPONENTS),
        ('prod_matrix', PROD_MATRIX_COLS, PROD_MATRIX),
        ('prod_topology', PROD_TOPOLOGY_COLS, PROD_TOPOLOGY),
        ('prod_rollouts', PROD_ROLLOUTS_COLS, PROD_ROLLOUTS),
        ('comp_endpoints', COMP_ENDPOINTS_COLS, COMP_ENDPOINTS),
        ('comp_topology', COMP_TOPOLOGY_COLS, COMP_TOPOLOGY),
    ]:
        item = {'id': ID + '-' + key.replace('_', '-'), 'metric': 'paprika_example_' + key, 'records': table(cols, rows)}
        if key in record_all_filters:
            item['allFilterValues'] = record_all_filters[key]
        out.append(item)

    out.append({'id': ID + '-pg-traces', 'metric': 'paprika_example_pg_traces', 'traces': PG_TRACES, 'allFilterValues': {'table': 'all'}})
    out.append({'id': ID + '-fe-traces', 'metric': 'paprika_example_fe_traces', 'traces': FE_TRACES})
    out.append({'id': ID + '-comp-traces', 'metric': 'paprika_example_comp_traces', 'traces': COMP_TRACES})
    out.extend(drilldown_fixtures(ID, table))
    return out


def postgres_board():
    table_sel = [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]
    return (
        'PostgreSQL Analytics · Primary & Replicas',
        'End-to-end PostgreSQL diagnostics with interactive table cross-filtering and dedicated drilldowns for Storage & Vacuum, Query Performance, Connections & Sessions, and WAL & Replication. Click any cell in the lock heatmap, bar in scan efficiency, or tile in the bloat treemap to filter downstream queries, vacuum cycles, advisories, and traces.',
        'Showcase/Databases',
        30,
        [
            {'name': 'cluster', 'label': 'Cluster', 'options': ['prod-primary', 'billing-db', 'analytics-ro'], 'defaultValue': 'prod-primary'},
            {'name': 'table', 'label': 'Table', 'options': PG_TABLE_OPTIONS, 'defaultValue': 'all'},
        ],
        [
            stat('pg-kpi-conns', 'Connections', 'paprika_example_pg_summary{stat="connections"}', (0, 0, 2, 2), 'activity', 'down', '', 0, first=True,
                 thresholds=statuses((0, 'ok'), (180, 'warning'), (220, 'critical')),
                 opens=opens('dd-pg-kpi-sessions', 'Connections, Pools & Sessions', BOARD['pg_sessions'])),
            stat('pg-kpi-cache', 'Cache Hit', 'paprika_example_pg_summary{stat="cache-hit"}', (2, 0, 2, 2), 'shield', 'up', '%', 2,
                 thresholds=statuses((0, 'critical'), (98.5, 'warning'), (99.0, 'ok')),
                 opens=opens('dd-pg-kpi-queries', 'Query Performance & Plans', BOARD['pg_queries'])),
            stat('pg-kpi-tps', 'Tx / sec', 'paprika_example_pg_summary{stat="tps"}', (4, 0, 2, 2), 'activity', 'up', 'tx/s', 0,
                 opens=opens('dd-pg-kpi-tps-queries', 'Query Performance & Plans', BOARD['pg_queries'])),
            stat('pg-kpi-replag', 'Repl Lag', 'paprika_example_pg_summary{stat="repl-lag"}', (6, 0, 2, 2), 'network', 'down', 'ms', 1,
                 thresholds=statuses((0, 'ok'), (100, 'warning'), (500, 'critical')),
                 opens=opens('dd-pg-kpi-replication', 'WAL, Checkpoints & Replication', BOARD['pg_replication'])),
            stat('pg-kpi-xid', 'XID Age', 'paprika_example_pg_summary{stat="xid-age"}', (8, 0, 2, 2), 'shield', 'down', '%', 1,
                 thresholds=statuses((0, 'ok'), (55, 'warning'), (75, 'critical')),
                 opens=opens('dd-pg-kpi-disk', 'Storage, Disk & Vacuum', BOARD['pg_disk'])),
            stat('pg-kpi-locks', 'Lock Waits', 'paprika_example_pg_summary{stat="locks"}', (10, 0, 2, 2), 'target', 'down', '', 0,
                 thresholds=statuses((0, 'ok'), (5, 'warning'), (15, 'critical')),
                 opens=opens('dd-pg-kpi-locks-sessions', 'Connections, Pools & Sessions', BOARD['pg_sessions'])),
            widget('pg-wait-events', 'Active Sessions by Wait Event (pg_stat_activity)', 'paprika_example_pg_wait_events', (0, 2, 6, 5), unit='sessions', decimals=1, plugin='stacked-timeseries', config=STACKED,
                   description='Separates on-CPU execution from tuple locks, datafile I/O reads, and WAL flush contention against the 16-vCPU primary ceiling.',
                   options={'palette': 'ember', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .24, 'legendStats': True,
                            'referenceLines': [{'value': 16, 'label': 'vCPU ceiling (16)'}]},
                   drilldowns=[opens('dd-pg-wait-sessions', 'Inspect Connections & Sessions', BOARD['pg_sessions'])]),
            widget('pg-query-latency-dist', 'Query Execution Latency Distribution', 'paprika_example_pg_query_latency_bucket', (6, 2, 6, 5), unit='q/s', plugin='distribution-heatmap',
                   config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'q/s', 'colorScale': 'linear', 'maxBuckets': 10, 'maxColumns': 72}, options={'colorRamp': 'viridis'},
                   drilldowns=[opens('dd-pg-dist-queries', 'Inspect Query Performance', BOARD['pg_queries'])]),
            widget('pg-tx-tuples', 'Transactions & Tuple Operations', 'paprika_example_pg_tx_tuples', (0, 7, 6, 4), unit='ops/s', plugin='stacked-timeseries', config=STACKED,
                   options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22, 'legendStats': True}),
            widget('pg-wal-directional', 'WAL Write vs Streaming Replica Replay', 'paprika_example_pg_wal_directional', (6, 7, 6, 4), unit='MB/s', plugin='directional-traffic', config=DIRECTIONAL,
                   options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22, 'referenceLines': [{'value': 160, 'label': 'Checkpoint cap'}]},
                   drilldowns=[opens('dd-pg-wal-repl', 'Inspect WAL & Replication', BOARD['pg_replication'])]),
            widget('pg-table-risk-scatter', 'Table Risk Quadrant · Seq Scans vs Dead-Tuple Bloat', fixture_query('paprika_example_pg_table_risk'), (0, 11, 6, 6), unit='GiB', decimals=1, plugin='scatter-quadrant', kind='records',
                   description='Log-scale sequential scan rate vs dead-tuple bloat %, sized by disk footprint (GiB). Top-right relations need immediate indexing + repack. Click any bubble to filter the dashboard.',
                   config={
                       'label': 'table_name',
                       'x': 'seq_scans_min',
                       'y': 'bloat_pct',
                       'size': 'size_gib',
                       'color': 'status',
                       'group': 'schema_name',
                       'xScale': 'log',
                       'yScale': 'linear',
                       'xLabel': 'Seq Scans / min (log)',
                       'yLabel': 'Dead-Tuple Bloat %',
                       'sizeLabel': 'Disk Footprint',
                       'xSplit': 80,
                       'ySplit': 22,
                       'quadrantLabels': ['Index + Vacuum Now', 'High Bloat · Quiet', 'Hot Seq Scans', 'Healthy'],
                   },
                   selection_bindings=table_sel,
                   drilldowns=[{'id': 'dd-pg-risk-disk', 'title': 'Inspect table storage & vacuum', 'dashboardId': BOARD['pg_disk'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            widget('pg-latency-boxplot', 'Query Latency Spread & Outliers by Table (ms)', fixture_query('paprika_example_pg_latency_box'), (6, 11, 6, 6), unit='ms', decimals=1, plugin='box-plot', kind='records',
                   description='Min, Q1, median, mean diamond, Q3, max whiskers, and outlier spikes per table against the 50 ms query SLA. Click any box to cross-filter by table.',
                   config={
                       'category': 'table_name',
                       'min': 'min_ms',
                       'q1': 'q1_ms',
                       'median': 'median_ms',
                       'q3': 'q3_ms',
                       'max': 'max_ms',
                       'mean': 'mean_ms',
                       'outliers': 'outliers',
                       'status': 'status',
                       'slaThreshold': 50,
                       'slaLabel': 'SLA 50 ms',
                   },
                   selection_bindings=table_sel,
                   drilldowns=[{'id': 'dd-pg-box-queries', 'title': 'Inspect table query plans', 'dashboardId': BOARD['pg_queries'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            widget('pg-slow-queries', 'Top Slow Queries (pg_stat_statements)',
                   template({'fixture': 'paprika_example_pg_slow_queries', 'filters': {'table_name': '@@table@@'}}),
                   (0, 17, 12, 6), decimals=1, plugin='record-table', kind='records',
                   description='Filtered by selected table. Ranked worst-first by execution state and mean latency. Click Explore on any row to open Query Performance & Plans.',
                   config={
                       'columns': ['fingerprint', 'table_name', 'mean_ms', 'calls_min', 'total_time_pct', 'cache_hit', 'trend', 'plan'],
                       'pageSize': 8,
                       'density': 'compact',
                       'rank': {'status': 'plan', 'value': 'mean_ms', 'order': 'descending', 'rail': True},
                       'cellStyles': [
                           bar('mean_ms', 220, 'ms', (0, 'ok'), (75, 'warning'), (130, 'critical')),
                           {'column': 'trend', 'display': 'sparkline'},
                           badge('plan', Index_Only='ok', Bitmap_Scan='info', Seq_Scan='warning', Lock_Wait='critical'),
                       ],
                   },
                   options={'recordGaugeMode': 'lcd', **SPARKLINE_TABLE},
                   drilldowns=[{'id': 'dd-pg-slow-queries', 'title': 'Inspect Query Performance & Plans', 'dashboardId': BOARD['pg_queries'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            widget('pg-lock-matrix', 'Table × Lock-Mode Contention Heatmap (ms)', fixture_query('paprika_example_pg_lock_matrix'), (0, 23, 6, 5), unit='ms', decimals=1, plugin='record-matrix', kind='records',
                   description='Click any cell to filter the dashboard to that table, or drill into Connections, Pools & Sessions for full blocking chains.',
                   config={'x': 'lock_mode', 'y': 'table_name', 'value': 'wait_ms'},
                   options={'colorRamp': 'thermal', 'cellSize': 'compact'},
                   selection_bindings=table_sel,
                   drilldowns=[{'id': 'dd-pg-lock-sessions', 'title': 'Inspect table locks & sessions', 'dashboardId': BOARD['pg_sessions'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            widget('pg-scan-efficiency', 'Index vs Sequential Scans by Table', fixture_query('paprika_example_pg_scan_efficiency'), (6, 23, 6, 5), unit='scans/s', plugin='records-bar', kind='records',
                   description='Click any table bar to filter queries, vacuum cycles, and traces to that relation, or drill into Query Performance & Plans.',
                   config={'x': 'table_name', 'y': ['seq_scans', 'idx_scans']},
                   options={'palette': 'paprika', 'stacked': False, 'barRadius': 4, 'showLegend': True},
                   selection_bindings=table_sel,
                   drilldowns=[{'id': 'dd-pg-scan-queries', 'title': 'Inspect table query plans', 'dashboardId': BOARD['pg_queries'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            widget('pg-table-bloat-treemap', 'Table Footprint & Dead-Tuple Bloat by Schema', fixture_query('paprika_example_pg_bloat_treemap'), (0, 28, 6, 6), unit='GiB', plugin='record-treemap', kind='records',
                   description='Click any table tile to cross-filter by table, or drill into Storage, Disk & Vacuum for NVMe I/O and reclaim advisories.',
                   config={'label': 'table_name', 'group': 'schema_name', 'value': 'size_gib', 'colorField': 'bloat_pct', 'colorMin': 0, 'colorMax': 45},
                   options={'colorRamp': 'thermal', 'treemapSizeBy': 'value'},
                   selection_bindings=table_sel,
                   drilldowns=[{'id': 'dd-pg-bloat-disk', 'title': 'Inspect table storage & vacuum', 'dashboardId': BOARD['pg_disk'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            widget('pg-pool-gauges', 'Pool, Buffer & Wraparound Saturation', 'paprika_example_pg_pools', (6, 28, 6, 6), unit='%', decimals=1, plugin='threshold-gauge',
                   config={'display': 'segmented', 'segments': 24, 'showThresholds': True, 'showStatus': True, 'seriesMode': 'all', 'maxSeries': 6},
                   options={'min': 0, 'max': 100, 'thresholds': statuses((0, 'ok'), (75, 'warning'), (88, 'critical'))},
                   drilldowns=[opens('dd-pg-pools-sessions', 'Inspect Pools & Sessions', BOARD['pg_sessions'])]),
            widget('pg-autovacuum-multiples', 'Autovacuum & Dead-Tuple Sawtooth by Table', 'paprika_example_pg_vacuum_tables{table={{table}}}', (0, 34, 6, 6), unit='K', plugin='small-multiples',
                   config={'maxSeries': 6, 'maxPoints': 180, 'columns': 3}, options={'palette': 'ocean', 'display': 'area', 'fillOpacity': .18},
                   drilldowns=[opens('dd-pg-vacuum-disk', 'Inspect Storage & Vacuum', BOARD['pg_disk'])]),
            widget('pg-replication-topology', 'Pooler & Streaming Replication Topology', fixture_query('paprika_example_pg_topology'), (6, 34, 6, 6), unit='tx/s', plugin='pipeline-topology', kind='records',
                   config=FLOW, options={'pipelineStyle': 'flow'},
                   drilldowns=[
                       opens('dd-pg-topo-repl', 'Inspect WAL & Replication', BOARD['pg_replication']),
                       {'id': 'dd-pg-component', 'title': 'Inspect Postgres Primary deep dive', 'dashboardId': BOARD['component'], 'carryTimeRange': True,
                        'bindings': [{'variable': 'component', 'source': 'constant', 'value': 'Postgres Primary'}]},
                   ]),
            widget('pg-dba-advisories', 'DBA Index & Vacuum Advisories',
                   template({'fixture': 'paprika_example_pg_advisories', 'filters': {'table_name': '@@table@@'}}),
                   (0, 40, 12, 6), unit='ms', plugin='record-list', kind='records',
                   config={'title': 'title', 'subtitle': 'subtitle', 'body': 'detail', 'metric': 'saving', 'status': 'status', 'emoji': 'emoji'},
                   options={'recordCardStyle': 'grid', 'recordCardMedia': 'emoji', 'palette': 'ocean'},
                   drilldowns=[{'id': 'dd-pg-adv-disk', 'title': 'Open Storage & Vacuum view', 'dashboardId': BOARD['pg_disk'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            widget('pg-query-traces', 'Slow SQL & Multi-Provider Traces',
                   '{ resource.paprika.fixture = "paprika_example_pg_traces" && resource.table = {{table}} }',
                   (0, 46, 12, 6), type='traces', unit='ms', decimals=1, kind='traces',
                   options={'traceView': 'waterfall', 'traceColorMode': 'duration', 'traceIconMode': 'auto', 'traceIcons': TRACE_PROVIDER_RULES}),
        ],
    )


def frontend_board():
    return (
        'Frontend Health · Web Vitals & RUM',
        'Real User Monitoring and Core Web Vitals dashboard: LCP, INP, CLS, JS error rate, route hydration budgets, JS bundle footprint treemap, browser error splits, global user experience map, and browser-to-API waterfall traces.',
        'Showcase/Frontend & RUM',
        30,
        [
            {'name': 'app', 'label': 'Frontend App', 'options': ['storefront-web', 'admin-console', 'checkout-spa'], 'defaultValue': 'storefront-web'},
            {'name': 'device', 'label': 'Device', 'options': ['all', 'desktop', 'mobile'], 'defaultValue': 'all'},
        ],
        [
            stat('fe-kpi-lcp', 'LCP p75', 'paprika_example_fe_summary{stat="lcp"}', (0, 0, 2, 2), 'target', 'down', 's', 2, first=True, thresholds=statuses((0, 'ok'), (2.5, 'warning'), (4.0, 'critical'))),
            stat('fe-kpi-inp', 'INP p75', 'paprika_example_fe_summary{stat="inp"}', (2, 0, 2, 2), 'activity', 'down', 'ms', 0, thresholds=statuses((0, 'ok'), (200, 'warning'), (500, 'critical'))),
            stat('fe-kpi-cls', 'CLS p75', 'paprika_example_fe_summary{stat="cls"}', (4, 0, 2, 2), 'shield', 'down', '', 3, thresholds=statuses((0, 'ok'), (0.1, 'warning'), (0.25, 'critical'))),
            stat('fe-kpi-err', 'JS Error Rate', 'paprika_example_fe_summary{stat="js-err"}', (6, 0, 2, 2), 'shield', 'down', '%', 2, thresholds=statuses((0, 'ok'), (0.3, 'warning'), (1.0, 'critical'))),
            stat('fe-kpi-api', 'API Fetch p95', 'paprika_example_fe_summary{stat="api-p95"}', (8, 0, 2, 2), 'network', 'down', 'ms', 0),
            stat('fe-kpi-sessions', 'Active Sessions', 'paprika_example_fe_summary{stat="sessions"}', (10, 0, 2, 2), 'activity', 'up', 'K', 1),
            widget('fe-cwv-trend', 'Core Web Vitals Trend (LCP, FCP, TTFB)', 'paprika_example_fe_cwv_trend', (0, 2, 6, 4), unit='s', decimals=2,
                   options={'palette': 'vivid', 'display': 'area', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': True, 'fillOpacity': .14, 'lineWidth': 2,
                            'referenceLines': [{'value': 2.5, 'label': 'CWV Good 2.5s'}]}),
            widget('fe-lcp-dist', 'Page Load LCP Distribution', 'paprika_example_fe_lcp_bucket', (6, 2, 6, 4), unit='views/m', plugin='distribution-heatmap',
                   config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'views/m', 'colorScale': 'linear', 'maxBuckets': 8, 'maxColumns': 72}, options={'colorRamp': 'plasma'}),
            widget('fe-route-table', 'Route Performance & Hydration Health', fixture_query('paprika_example_fe_routes'), (0, 6, 7, 6), decimals=1, plugin='record-table', kind='records',
                   config={
                       'columns': ['route', 'lcp_ms', 'inp_ms', 'bundle_kb', 'errors', 'trend', 'status'],
                       'pageSize': 8,
                       'density': 'compact',
                       'cellStyles': [
                           bar('lcp_ms', 3200, 'ms', (0, 'ok'), (1800, 'warning'), (2500, 'critical')),
                           {'column': 'trend', 'display': 'sparkline'},
                           badge('status', Passing='ok', Needs_Work='warning', Poor='critical'),
                       ],
                   },
                   options={'recordGaugeMode': 'gradient', **SPARKLINE_TABLE}),
            widget('fe-bundle-treemap', 'JS Bundle Footprint & Unused Code by Chunk', fixture_query('paprika_example_fe_bundles'), (7, 6, 5, 6), unit='KB', plugin='record-treemap', kind='records',
                   config={'label': 'chunk', 'group': 'group', 'value': 'gzip_kb', 'colorField': 'unused_pct', 'colorMin': 5, 'colorMax': 75},
                   options={'colorRamp': 'plasma', 'treemapSizeBy': 'value'}),
            widget('fe-browser-errors', 'Frontend Errors by Browser & Failure Class', fixture_query('paprika_example_fe_browser_errors'), (0, 12, 6, 5), unit='err/h', plugin='records-bar', kind='records',
                   config={'x': 'browser', 'y': ['js_runtime', 'network_cors', 'hydration']},
                   options={'palette': 'vivid', 'stacked': True, 'barRadius': 4, 'showLegend': True}),
            widget('fe-geo-ux', 'Global Real User Experience (LCP by Metro)', fixture_query('paprika_example_fe_geo_ux'), (6, 12, 6, 5), unit='ms', plugin='connection-map', kind='records',
                   config={**MAP_POINTS, 'display': 'markers', 'showLocations': False, 'maxPoints': 100}, options=map_view('editorial', 'global', zoom=6)),
            widget('fe-rum-traces', 'Browser-to-Edge-to-API RUM Traces', '{ resource.paprika.fixture = "paprika_example_fe_traces" }', (0, 17, 8, 7),
                   type='traces', unit='ms', decimals=1, kind='traces',
                   options={'traceView': 'waterfall', 'traceColorMode': 'service', 'traceIconMode': 'auto', 'traceIcons': TRACE_PROVIDER_RULES}),
            widget('fe-release-calendar', 'Frontend Regression & Error-Spike Calendar', fixture_query(STOREFRONT + 'incident_history', kind='incident'), (8, 17, 4, 7), unit='min', plugin='incident-calendar', kind='records',
                   config={'date': 'started', 'value': 'duration', 'label': 'title', 'status': 'severity', 'aggregation': 'sum', 'months': 1}, options={'colorRamp': 'thermal'}),
        ],
    )


def product_board():
    scope = STOREFRONT + 'requests{service=~"checkout|payments|catalog|search|cart"'
    objective = {'objective': 99.9, 'period': '30d', 'total': scope + '}', 'bad': scope + ',class="5xx"}', 'burnAlerts': 'page', 'groupBy': 'service', 'maxRows': 5}
    return (
        'Product & API Delivery · Component View',
        'Unified DevOps delivery and product component view: DORA engineering metrics, 30-day API availability objectives, component health & adoption table, component-to-dependency latency matrix, request flow topology, multi-provider traces, and active canary rollouts.',
        'Showcase/Product & DevOps',
        60,
        [
            {'name': 'team', 'label': 'Team', 'options': ['all', 'checkout', 'billing', 'growth', 'platform', 'identity'], 'defaultValue': 'all'},
            {'name': 'env', 'label': 'Environment', 'options': ['prod', 'staging'], 'defaultValue': 'prod'},
        ],
        [
            stat('prod-kpi-deploys', 'Deploy Frequency', 'paprika_example_prod_summary{stat="deploys"}', (0, 0, 2, 2), 'activity', 'up', '/day', 1, first=True),
            stat('prod-kpi-lead', 'Lead Time', 'paprika_example_prod_summary{stat="lead-time"}', (2, 0, 2, 2), 'target', 'down', 'min', 0, thresholds=statuses((0, 'ok'), (45, 'warning'), (90, 'critical'))),
            stat('prod-kpi-cfr', 'Change Failure', 'paprika_example_prod_summary{stat="cfr"}', (4, 0, 2, 2), 'shield', 'down', '%', 1, thresholds=statuses((0, 'ok'), (3, 'warning'), (8, 'critical'))),
            stat('prod-kpi-avail', 'API Availability', 'paprika_example_prod_summary{stat="availability"}', (6, 0, 2, 2), 'shield', 'up', '%', 2, thresholds=statuses((0, 'critical'), (99.8, 'warning'), (99.9, 'ok'))),
            stat('prod-kpi-conv', 'Checkout Conv.', 'paprika_example_prod_summary{stat="conversion"}', (8, 0, 2, 2), 'activity', 'up', '%', 2),
            stat('prod-kpi-rollouts', 'Active Rollouts', 'paprika_example_prod_summary{stat="rollouts"}', (10, 0, 2, 2), 'network', 'up', '', 0),
            widget('prod-dora-cadence', 'Weekly Deployments, Canaries & Rollbacks (DORA)', fixture_query('paprika_example_prod_dora'), (0, 2, 6, 4), unit='deploys', plugin='records-bar', kind='records',
                   config={'x': 'week', 'y': ['deploys', 'canaries', 'rollbacks']},
                   options={'palette': 'forest', 'stacked': False, 'barRadius': 4, 'showLegend': True}),
            widget('prod-api-slo', '30-Day Product API Availability SLOs', objective_query(objective), (6, 2, 6, 4), unit='%', decimals=2, plugin='slo-summary', config=objective,
                   options={'sloColors': {'ok': '#059669', 'warning': '#d97706', 'critical': '#e11d48', 'track': '#e5e7eb'}}),
            widget('prod-component-table', 'Product Component Health & Usage', fixture_query('paprika_example_prod_components'), (0, 6, 7, 6), decimals=2, plugin='record-table', kind='records',
                   config={
                       'columns': ['component', 'owner', 'slo_pct', 'p95_ms', 'trend', 'status'],
                       'pageSize': 8,
                       'density': 'compact',
                       'cellStyles': [
                           bar('p95_ms', 350, 'ms', (0, 'ok'), (150, 'warning'), (220, 'critical')),
                           {'column': 'trend', 'display': 'sparkline'},
                           badge('status', Healthy='ok', Warning='warning', Degraded='critical'),
                       ],
                   },
                   options={'recordGaugeMode': 'lcd', **SPARKLINE_TABLE},
                   drilldowns=[{'id': 'dd-table-component-detail', 'title': 'Open component deep dive', 'dashboardId': BOARD['component'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'component', 'source': 'label', 'value': 'component'}]}]),
            widget('prod-dep-matrix', 'Component × Backend Dependency Latency (ms)', fixture_query('paprika_example_prod_matrix'), (7, 6, 5, 6), unit='ms', plugin='record-matrix', kind='records',
                   config={'x': 'dependency', 'y': 'component', 'value': 'latency_ms'},
                   options={'colorRamp': 'thermal', 'cellSize': 'compact'}),
            widget('prod-component-flow', 'Product Capability & Dependency Flow', fixture_query('paprika_example_prod_topology'), (0, 12, 12, 8), unit='req/s', plugin='pipeline-topology', kind='records',
                   config=FLOW, options={'pipelineStyle': 'flow'},
                   description='Full service dependency graph. Hover or click any stage to inspect live throughput trend, flow balance, upstream/downstream peer volume, and drill directly into its dedicated component dashboard.',
                   drilldowns=[{'id': 'dd-flow-component-detail', 'title': 'Inspect component deep dive', 'dashboardId': BOARD['component'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'component', 'source': 'label', 'value': 'node'}]}]),
            widget('prod-api-latency', 'API Golden Signals Latency (p50 / p95 / p99)', STOREFRONT + 'latency{service="checkout"}', (0, 20, 6, 5), unit='ms',
                   options={'palette': 'ember', 'display': 'line', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': True, 'lineWidth': 2,
                            'referenceLines': [{'value': 150, 'label': 'p95 target'}, {'value': 300, 'label': 'SLA breach'}]}),
            widget('prod-rollout-cards', 'Active Canary Rollouts & Feature Experiments', fixture_query('paprika_example_prod_rollouts'), (6, 20, 6, 5), unit='%', plugin='record-list', kind='records',
                   config={'title': 'title', 'subtitle': 'subtitle', 'body': 'detail', 'metric': 'weight', 'status': 'status', 'emoji': 'emoji'},
                   options={'recordCardStyle': 'featured', 'recordCardMedia': 'emoji', 'palette': 'forest'}),
            widget('prod-traces', 'End-to-End CI, K8s & External Provider Traces', '{ resource.paprika.fixture = "paprika_example_pg_traces" }', (0, 25, 12, 7),
                   type='traces', unit='ms', decimals=1, kind='traces',
                   options={'traceView': 'waterfall', 'traceColorMode': 'duration', 'traceIconMode': 'auto', 'traceIcons': TRACE_PROVIDER_RULES}),
        ],
    )


def component_detail_board():
    comp_options = [spec[0] for spec in COMPONENT_SPECS]
    comp_sel = 'component={{component}}'
    return (
        'Component Deep Dive · Telemetry & Traces',
        'Dedicated per-component drilldown dashboard: golden signals (RPS, latency percentiles, errors, 30-day SLO, CPU saturation, active pods), traffic breakdown, inbound/outbound RPC split, resource gauges, local dependency neighborhood topology (click any neighbor to pivot), endpoint latency breakdown, and component-scoped distributed traces.',
        'Showcase/Product & DevOps',
        30,
        [
            {'name': 'component', 'label': 'Component', 'options': comp_options, 'defaultValue': 'Checkout Flow'},
        ],
        [
            stat('comp-kpi-rps', 'Request Rate', 'paprika_example_comp_summary{' + comp_sel + ',stat="rps"}', (0, 0, 2, 2), 'activity', 'up', 'req/s', 0, first=True,
                 opens=opens('dd-back-to-product', 'Back to Product & API Delivery', BOARD['product'])),
            stat('comp-kpi-p95', 'p95 Latency', 'paprika_example_comp_summary{' + comp_sel + ',stat="p95"}', (2, 0, 2, 2), 'target', 'down', 'ms', 0,
                 thresholds=statuses((0, 'ok'), (150, 'warning'), (220, 'critical'))),
            stat('comp-kpi-err', 'Error Rate', 'paprika_example_comp_summary{' + comp_sel + ',stat="err"}', (4, 0, 2, 2), 'shield', 'down', '%', 2,
                 thresholds=statuses((0, 'ok'), (0.25, 'warning'), (0.6, 'critical'))),
            stat('comp-kpi-slo', '30d Availability', 'paprika_example_comp_summary{' + comp_sel + ',stat="slo"}', (6, 0, 2, 2), 'shield', 'up', '%', 2,
                 thresholds=statuses((0, 'critical'), (99.85, 'warning'), (99.9, 'ok'))),
            stat('comp-kpi-cpu', 'CPU Saturation', 'paprika_example_comp_summary{' + comp_sel + ',stat="cpu"}', (8, 0, 2, 2), 'activity', 'down', '%', 1,
                 thresholds=statuses((0, 'ok'), (70, 'warning'), (85, 'critical'))),
            stat('comp-kpi-pods', 'Active Instances', 'paprika_example_comp_summary{' + comp_sel + ',stat="instances"}', (10, 0, 2, 2), 'network', 'up', '', 0),
            widget('comp-traffic-split', 'Request Volume by Response Class (2xx / 4xx / 5xx)', 'paprika_example_comp_traffic{' + comp_sel + '}', (0, 2, 6, 4), unit='req/s',
                   plugin='stacked-timeseries', config=STACKED,
                   options={'palette': 'forest', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22, 'legendStats': True}),
            widget('comp-latency-quantiles', 'Latency Percentiles (p50 / p95 / p99)', 'paprika_example_comp_latency{' + comp_sel + '}', (6, 2, 6, 4), unit='ms',
                   options={'palette': 'ember', 'display': 'area', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': True, 'fillOpacity': .14, 'lineWidth': 2,
                            'referenceLines': [{'value': 150, 'label': 'p95 target'}, {'value': 250, 'label': 'SLO breach'}]}),
            widget('comp-local-topology', 'Upstream & Downstream Dependency Neighborhood',
                   template({'fixture': 'paprika_example_comp_topology', 'filters': {'component': '@@component@@'}}),
                   (0, 6, 6, 6), unit='req/s', plugin='pipeline-topology', kind='records',
                   config=FLOW, options={'pipelineStyle': 'flow'},
                   description='Immediate upstream callers and downstream dependencies for the active component. Click any neighbor stage to pivot this deep dive directly to it.',
                   drilldowns=[{'id': 'dd-pivot-neighbor', 'title': 'Pivot deep dive to stage', 'dashboardId': BOARD['component'], 'carryTimeRange': True,
                                'bindings': [{'variable': 'component', 'source': 'label', 'value': 'node'}]}]),
            widget('comp-directional-calls', 'Inbound Requests vs Outbound Downstream Calls', 'paprika_example_comp_directional{' + comp_sel + '}', (6, 6, 6, 6), unit='req/s',
                   plugin='directional-traffic', config=DIRECTIONAL,
                   options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22}),
            widget('comp-endpoints-table', 'Component Operations & Endpoint Latency',
                   template({'fixture': 'paprika_example_comp_endpoints', 'filters': {'component': '@@component@@'}}),
                   (0, 12, 7, 5), decimals=1, plugin='record-table', kind='records',
                   config={
                       'columns': ['operation', 'p95_ms', 'rpm', 'error_pct', 'trend', 'status'],
                       'pageSize': 8,
                       'density': 'compact',
                       'cellStyles': [
                           bar('p95_ms', 260, 'ms', (0, 'ok'), (150, 'warning'), (210, 'critical')),
                           {'column': 'trend', 'display': 'sparkline'},
                           badge('status', Healthy='ok', Warning='warning', Degraded='critical'),
                       ],
                   },
                   options={'recordGaugeMode': 'lcd', **SPARKLINE_TABLE}),
            widget('comp-saturation-gauges', 'Resource & Pool Headroom', 'paprika_example_comp_saturation{' + comp_sel + '}', (7, 12, 5, 5), unit='%', decimals=1,
                   plugin='threshold-gauge',
                   config={'display': 'segmented', 'segments': 22, 'showThresholds': True, 'seriesMode': 'all', 'maxSeries': 4},
                   options={'min': 0, 'max': 100, 'thresholds': statuses((0, 'ok'), (70, 'warning'), (85, 'critical'))}),
            widget('comp-traces', 'Component Distributed Traces · Waterfall',
                   '{ resource.paprika.fixture = "paprika_example_comp_traces" && resource.component = {{component}} }',
                   (0, 17, 12, 6), type='traces', unit='ms', decimals=1, kind='traces',
                   options={'traceView': 'waterfall', 'traceColorMode': 'duration', 'traceIconMode': 'auto', 'traceIcons': TRACE_PROVIDER_RULES}),
        ],
    )


def build():
    dashboards = []
    coverage = []
    kit = SimpleNamespace(
        BOARD=BOARD,
        widget=widget,
        stat=stat,
        opens=opens,
        statuses=statuses,
        badge=badge,
        bar=bar,
        fixture_query=fixture_query,
        objective_query=objective_query,
        history_rows=history_rows,
        SPARKLINE_TABLE=SPARKLINE_TABLE,
        STACKED=STACKED,
        DIRECTIONAL=DIRECTIONAL,
        FLOW=FLOW,
        TRACE_PROVIDER_RULES=TRACE_PROVIDER_RULES,
    )
    builders = [
        ('postgres', postgres_board),
        ('frontend', frontend_board),
        ('product', product_board),
        ('component', component_detail_board),
        ('pg_disk', lambda: postgres_disk_board(kit)),
        ('pg_queries', lambda: postgres_queries_board(kit)),
        ('pg_sessions', lambda: postgres_sessions_board(kit)),
        ('pg_replication', lambda: postgres_replication_board(kit)),
    ]
    for key, builder in builders:
        title, description, folder, refresh, variables, widgets = builder()
        dashboards.append({
            'schemaVersion': 1,
            'id': BOARD[key],
            'title': title,
            'description': description,
            'folder': folder,
            'timeRange': '6h',
            'refreshInterval': refresh,
            'variables': variables,
            'widgets': widgets,
        })
        for item in widgets:
            coverage.append({
                'sourceId': item['id'],
                'sourceTitle': item['title'],
                'sourceType': 'paprika-feature',
                'sampleWidgetIds': [item['id']],
                'liveWidgetIds': [],
                'status': 'unsupported-live',
                'notes': [title + ': domain engineering pack dashboard with synthetic fixtures.'],
            })
    entry = {
        'id': ID,
        'title': 'Engineering & Product Packs',
        'project': 'paprika',
        'description': 'Eight curated operational and product analytics dashboards: PostgreSQL Analytics plus four dedicated database drilldowns (Storage, Disk & Vacuum; Query Performance & Plans; Connections, Pools & Sessions; WAL, Checkpoints & Replication), Frontend Health & RUM, Product & API Delivery, and Component Deep Dive.',
        'source': {'revision': 'working-tree', 'paths': ['ui/packages/insights/src/repository-examples/engineering_packs.py', 'ui/packages/insights/src/repository-examples/postgres_drilldowns.py']},
        'sample': {'dashboards': dashboards},
        'liveStatus': 'unavailable',
        'providers': [],
        'coverage': coverage,
        'limitations': ['Domain engineering packs built with synthetic fixtures covering PostgreSQL (with interactive table filtering and four drilldown views), Frontend Web Vitals / RUM, Product & API Delivery, and per-component drilldowns.'],
    }
    return entry, fixtures()
