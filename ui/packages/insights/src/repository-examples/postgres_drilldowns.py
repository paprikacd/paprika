"""Dedicated PostgreSQL drilldown dashboards & synthetic fixtures:
1. Storage, Disk & Vacuum (example-paprika-postgres-disk)
2. Query Performance & Plans (example-paprika-postgres-queries)
3. Connections, Pools & Sessions (example-paprika-postgres-sessions)
4. WAL, Checkpoints & Replication (example-paprika-postgres-replication)

All table-scoped fixtures share the canonical 8-table inventory so click-to-filter and
drilldowns from PostgreSQL Analytics carry seamlessly across every view.
"""
from sample_kit import series, template

PG_TABLES = [
    'orders',
    'ledger_entries',
    'sessions',
    'webhooks_outbox',
    'audit_events',
    'invoices',
    'products',
    'api_keys',
]
PG_TABLE_OPTIONS = ['all', *PG_TABLES]
PG_REPLICA_OPTIONS = ['all', 'sync-us-east-1', 'async-eu-west-1', 'analytics-ro', 'cdc-debezium']

# ---------------------------------------------------------------------------
# 1. Storage, Disk & Vacuum fixtures
# ---------------------------------------------------------------------------
PGDISK_SUMMARY = [
    series('Storage Used', {'stat': 'storage-used'}, 68.4, profile='level', amount=.01, min=40, max=98),
    series('NVMe Disk IOPS', {'stat': 'iops'}, 14.8, profile='traffic', amount=.28, night=.46),
    series('Avg Dead-Tuple Bloat', {'stat': 'bloat'}, 24.6, profile='sawtooth', amount=.22, period=3600),
    series('Autovacuum Workers', {'stat': 'workers'}, 3, profile='walk', amount=.32, integer=True, min=1, max=6),
    series('XID Wraparound Age', {'stat': 'xid-age'}, 34.2, profile='level', amount=.008, min=18, max=95),
    series('Temp File Spill', {'stat': 'temp-spill'}, 412, profile='spikes', amount=.65, period=2400),
]

PGDISK_IO_DIRECTIONAL = [
    series('NVMe Read Throughput', {'direction': 'inbound'}, 284, profile='traffic', amount=.3, night=.48),
    series('NVMe Write Throughput', {'direction': 'outbound'}, 196, profile='traffic', amount=.28, night=.55),
]

PGDISK_SATURATION = [
    series('Data Vol (nvme0)', {'resource': 'data-vol'}, 68.4, profile='level', amount=.008, max=100),
    series('WAL Vol (pg_wal)', {'resource': 'wal-vol'}, 54.2, profile='sawtooth', amount=.25, period=2400, max=100),
    series('Temp Spill Quota', {'resource': 'temp-quota'}, 79.6, profile='spikes', amount=.42, period=1800, max=100),
    series('Autovacuum Pool', {'resource': 'av-workers'}, 75.0, profile='saturation', max=100),
    series('XID Wraparound', {'resource': 'xid-age'}, 34.2, profile='level', amount=.01, min=18, max=100),
]

PGDISK_INVENTORY_COLS = [
    ('table_name', 'Table', 'string'),
    ('schema_name', 'Schema', 'string'),
    ('heap_gib', 'Heap Size', 'number', 'GiB'),
    ('index_gib', 'Index Size', 'number', 'GiB'),
    ('bloat_pct', 'Dead Bloat', 'number', '%'),
    ('dead_tuples_k', 'Dead Tuples', 'number', 'K'),
    ('last_vacuum', 'Last Vacuum', 'string'),
    ('health', 'Status', 'string'),
]
PGDISK_INVENTORY = [
    ('sessions', 'public', 48.2, 30.4, 42.1, 890, '14m ago', 'Critical'),
    ('webhooks_outbox', 'events', 61.8, 32.4, 36.7, 510, '22m ago', 'Critical'),
    ('ledger_entries', 'billing', 124.6, 61.8, 31.8, 610, '48m ago', 'Warning'),
    ('orders', 'public', 96.4, 45.6, 24.5, 420, '19m ago', 'Warning'),
    ('audit_events', 'audit', 162.0, 52.5, 16.0, 280, '2h ago', 'Healthy'),
    ('invoices', 'billing', 44.8, 19.4, 11.4, 145, '3h ago', 'Healthy'),
    ('products', 'public', 14.2, 8.2, 4.8, 38, '5h ago', 'Healthy'),
    ('api_keys', 'public', 4.6, 3.8, 2.4, 14, '6h ago', 'Healthy'),
]

PGDISK_ADVISORIES_COLS = [
    ('table_name', 'Table', 'string'),
    ('title', 'Storage & Vacuum Recommendation', 'string'),
    ('subtitle', 'Target Relation', 'string'),
    ('detail', 'Expected Reclaim & Impact', 'string'),
    ('reclaim_gib', 'Est. Reclaim', 'number', 'GiB'),
    ('emoji', 'Icon', 'string'),
    ('status', 'Priority', 'string'),
]
PGDISK_ADVISORIES = [
    ('sessions', 'Run pg_repack & lower autovacuum scale factor to 0.02', 'public.sessions · 42.1% bloat', 'Reclaims 31.2 GiB fragmented heap pages and halves vacuum cycle spikes.', 31.2, '🧹', 'Critical'),
    ('webhooks_outbox', 'Partition outbox by day with detach-and-drop retention', 'events.webhooks_outbox · 36.7% bloat', 'Eliminates bulk DELETE churn and recovers 28.4 GiB of dead heap space.', 28.4, '📦', 'Critical'),
    ('ledger_entries', 'REINDEX CONCURRENTLY on idx_ledger_legacy_account', 'billing.ledger_entries · 31.8% bloat', 'Compacts 61.8 GiB bloated B-tree indexes and restores buffer cache residency.', 22.6, '💾', 'Warning'),
    ('orders', 'Increase fillfactor=85 on orders for HOT updates', 'public.orders · 24.5% bloat', 'Keeps status transitions on-page as HOT updates, cutting index write amplification.', 14.8, '⚡', 'Warning'),
    ('audit_events', 'Drop unused idx_audit_legacy_actor_ts index (0 scans / 30d)', 'audit.audit_events · 214.5 GiB', 'Immediately frees 11.4 GiB NVMe space and lowers WAL write volume by 14%.', 11.4, '🗑️', 'Info'),
    ('invoices', 'Enable toast_tuple_target=2048 for JSON metadata column', 'billing.invoices · 64.2 GiB', 'Compresses sparse invoice payload attributes and trims heap footprint by 6.2 GiB.', 6.2, '📄', 'Info'),
    ('products', 'Schedule weekly ANALYZE after catalog batch imports', 'public.products · 22.4 GiB', 'Keeps planner histogram bounds crisp after bulk SKU price updates.', 1.8, '📊', 'Info'),
    ('api_keys', 'Heap & B-tree density healthy (2.4% dead bloat)', 'public.api_keys · 8.4 GiB', 'Index-only scans maintain 99.9% cache hit; no reclaim action needed.', 0.2, '✅', 'Ok'),
]

PGDISK_VACUUM_STATE = [
    series('sessions', {'table': 'sessions'}, 2, profile='outage', scenario='pgdisk/sessions', amount=.9, dip=.38, hold=4),
    series('webhooks_outbox', {'table': 'webhooks_outbox'}, 2, profile='outage', scenario='pgdisk/outbox', amount=.85, dip=.34, hold=3),
    series('ledger_entries', {'table': 'ledger_entries'}, 2, profile='outage', scenario='pgdisk/ledger', amount=.7, dip=.24, hold=3),
    series('orders', {'table': 'orders'}, 2, profile='outage', scenario='pgdisk/orders', amount=.65, dip=.22, hold=2),
    series('audit_events', {'table': 'audit_events'}, 2, profile='outage', scenario='pgdisk/audit', amount=.4, dip=.14, hold=2),
    series('invoices', {'table': 'invoices'}, 2, profile='outage', scenario='pgdisk/invoices', amount=.25, dip=.1, hold=1),
]

PGDISK_VACUUM_BOX_COLS = [
    ('table_name', 'Table', 'string'),
    ('min_s', 'Min', 'number', 's'),
    ('q1_s', 'Q1', 'number', 's'),
    ('median_s', 'Median', 'number', 's'),
    ('q3_s', 'Q3', 'number', 's'),
    ('max_s', 'Max', 'number', 's'),
    ('mean_s', 'Mean', 'number', 's'),
    ('outliers', 'Outliers', 'string'),
    ('status', 'State', 'string'),
]
PGDISK_VACUUM_BOX = [
    ('sessions', 12.0, 26.0, 41.5, 62.0, 88.0, 46.8, '[114, 132]', 'Critical'),
    ('webhooks_outbox', 10.5, 22.0, 36.2, 54.5, 76.0, 40.4, '[98]', 'Critical'),
    ('ledger_entries', 14.0, 24.5, 34.0, 49.0, 68.0, 38.2, '[84, 92]', 'Warning'),
    ('orders', 8.0, 15.0, 24.4, 38.0, 56.0, 27.6, '[71]', 'Warning'),
    ('audit_events', 9.0, 14.5, 21.0, 31.5, 44.0, 23.8, '', 'Healthy'),
    ('invoices', 4.5, 8.2, 13.4, 19.8, 29.0, 14.5, '', 'Healthy'),
    ('products', 2.0, 4.1, 6.8, 10.2, 16.5, 7.4, '', 'Healthy'),
    ('api_keys', 0.6, 1.4, 2.4, 3.8, 6.2, 2.6, '', 'Healthy'),
]

# ---------------------------------------------------------------------------
# 2. Query Performance & Plans fixtures
# ---------------------------------------------------------------------------
PGQ_SUMMARY = [
    series('Query Rate', {'stat': 'qps'}, 4280, profile='traffic', amount=.26, night=.38),
    series('p95 Query Latency', {'stat': 'p95'}, 44.2, profile='latency', amount=.28, min=12),
    series('Seq Scan Share', {'stat': 'seq-share'}, 14.8, profile='traffic', amount=.24, night=.58),
    series('Buffer Cache Hit', {'stat': 'cache-hit'}, 99.29, profile='level', amount=.005, min=96, max=100),
    series('Temp Disk Sorts', {'stat': 'temp-sorts'}, 318, profile='spikes', amount=.7, period=2100),
    series('Mean Plan Time', {'stat': 'plan-ms'}, 1.4, profile='latency', amount=.18, min=0.4),
]

PGQ_LATENCY_QUANTILES = [
    series('p50', {'quantile': 'p50'}, 8.4, profile='latency', amount=.15, min=2),
    series('p95', {'quantile': 'p95'}, 44.2, profile='latency', amount=.28, min=12),
    series('p99', {'quantile': 'p99'}, 138.6, profile='latency', amount=.38, min=36),
]

PGQ_DBTIME_TREEMAP_COLS = [
    ('table_name', 'Table', 'string'),
    ('schema_name', 'Schema', 'string'),
    ('total_time_pct', 'DB Time Share', 'number', '%'),
    ('mean_ms', 'Mean Latency', 'number', 'ms'),
]
PGQ_DBTIME_TREEMAP = [
    ('ledger_entries', 'billing', 29.4, 184.6),
    ('orders', 'public', 24.8, 142.3),
    ('audit_events', 'audit', 14.2, 118.9),
    ('webhooks_outbox', 'events', 9.5, 48.2),
    ('sessions', 'public', 8.6, 96.4),
    ('invoices', 'billing', 6.2, 34.7),
    ('products', 'public', 4.9, 28.5),
    ('api_keys', 'public', 2.4, 4.2),
]

PGQ_STATEMENTS_COLS = [
    ('fingerprint', 'SQL Statement (pg_stat_statements)', 'string'),
    ('table_name', 'Table', 'string'),
    ('mean_ms', 'Mean', 'number', 'ms'),
    ('p95_ms', 'p95', 'number', 'ms'),
    ('calls_min', 'Calls/min', 'number'),
    ('cache_hit', 'Cache Hit', 'number', '%'),
    ('trend', 'Latency Trend', 'string'),
    ('plan', 'Plan / State', 'string'),
]
PGQ_STATEMENTS = [
    ('SELECT * FROM ledger_entries WHERE account_id = $1 ORDER BY created_at DESC LIMIT 50', 'ledger_entries', 184.6, 312.4, 1420, 88.2, [42, 48, 54, 62, 71, 88, 112, 134, 152, 168, 179, 185], 'Seq Scan'),
    ('UPDATE orders SET status = $2, updated_at = NOW() WHERE id = $1', 'orders', 142.3, 268.0, 2860, 97.4, [24, 28, 31, 95, 138, 144, 42, 35, 118, 146, 141, 142], 'Lock Wait'),
    ('SELECT count(*) FROM audit_events WHERE org_id = $1 AND created_at > $2', 'audit_events', 118.9, 224.5, 640, 84.5, [76, 82, 85, 92, 96, 102, 108, 111, 115, 119, 117, 119], 'Seq Scan'),
    ('DELETE FROM sessions WHERE expires_at < NOW() - INTERVAL $1', 'sessions', 96.4, 178.2, 310, 91.8, [34, 41, 56, 78, 98, 28, 36, 54, 79, 95, 94, 96], 'Bitmap Scan'),
    ('INSERT INTO webhooks_outbox (payload, topic, status) VALUES ($1, $2, $3)', 'webhooks_outbox', 48.2, 92.6, 4180, 99.1, [31, 34, 36, 38, 42, 45, 44, 47, 46, 49, 48, 48], 'Index Only'),
    ('SELECT id, total_cents FROM invoices WHERE customer_id = $1 AND paid = false', 'invoices', 34.7, 68.4, 1950, 99.6, [29, 31, 30, 33, 32, 35, 34, 36, 33, 35, 34, 35], 'Index Only'),
    ('SELECT p.id, p.sku, i.qty FROM products p JOIN inventory i ON p.id = i.product_id', 'products', 28.5, 54.0, 5320, 98.8, [22, 24, 25, 27, 26, 28, 27, 29, 28, 29, 28, 28.5], 'Bitmap Scan'),
    ('SELECT token_hash, user_id FROM api_keys WHERE prefix = $1 LIMIT 1', 'api_keys', 4.2, 8.9, 8940, 99.9, [4, 4.1, 3.9, 4.2, 4.1, 4.3, 4.0, 4.2, 4.1, 4.2, 4.1, 4.2], 'Index Only'),
]

PGQ_SLO_QUERIES = [
    series('checkout ok', {'tier': 'checkout', 'class': 'ok'}, 1620, profile='traffic', amount=.24, night=.4),
    series('checkout slow', {'tier': 'checkout', 'class': 'slow'}, 1.9, profile='errors', amount=.85),
    series('billing ok', {'tier': 'billing', 'class': 'ok'}, 940, profile='traffic', amount=.22, night=.44),
    series('billing slow', {'tier': 'billing', 'class': 'slow'}, 2.4, profile='errors', amount=.95),
    series('oltp ok', {'tier': 'oltp', 'class': 'ok'}, 1180, profile='traffic', amount=.26, night=.38),
    series('oltp slow', {'tier': 'oltp', 'class': 'slow'}, 0.62, profile='errors', amount=.6),
    series('auth ok', {'tier': 'auth', 'class': 'ok'}, 1480, profile='traffic', amount=.2, night=.48),
    series('auth slow', {'tier': 'auth', 'class': 'slow'}, 0.24, profile='errors', amount=.45),
]

PGQ_HISTOGRAM_COLS = [
    ('bucket', 'Latency Bucket', 'string'),
    ('lower', 'Lower (ms)', 'number', 'ms'),
    ('upper', 'Upper (ms)', 'number', 'ms'),
    ('count', 'Queries', 'number', 'q/min'),
    ('baseline', 'Prior Window', 'number', 'q/min'),
]
PGQ_HISTOGRAM = [
    ('≤ 1 ms', 0, 1, 1420, 1510),
    ('1–2 ms', 1, 2, 2680, 2790),
    ('2–5 ms', 2, 5, 4920, 5140),
    ('5–10 ms', 5, 10, 6180, 6020),
    ('10–20 ms', 10, 20, 4340, 3980),
    ('20–35 ms', 20, 35, 2120, 1840),
    ('35–50 ms', 35, 50, 980, 740),
    ('50–80 ms', 50, 80, 1290, 520),
    ('80–120 ms', 80, 120, 1480, 410),
    ('120–180 ms', 120, 180, 890, 230),
    ('180–250 ms', 180, 250, 410, 95),
    ('> 250 ms', 250, 400, 195, 42),
]

PGQ_IMPACT_SCATTER_COLS = [
    ('fingerprint', 'Statement', 'string'),
    ('table_name', 'Table', 'string'),
    ('calls_s', 'Calls / sec', 'number', 'q/s'),
    ('mean_ms', 'Mean Latency', 'number', 'ms'),
    ('total_db_time_s', 'DB Time / min', 'number', 's'),
    ('status', 'Plan Risk', 'string'),
]
PGQ_IMPACT_SCATTER = [
    ('orders · UPDATE status', 'orders', 47.6, 142.3, 406.0, 'Critical'),
    ('ledger · SELECT acct', 'ledger_entries', 23.7, 184.6, 262.4, 'Critical'),
    ('outbox · INSERT event', 'webhooks_outbox', 69.7, 48.2, 201.5, 'Warning'),
    ('audit · COUNT org_id', 'audit_events', 10.7, 118.9, 76.3, 'Warning'),
    ('sessions · DELETE exp', 'sessions', 5.2, 96.4, 30.1, 'Warning'),
    ('products · JOIN inv', 'products', 88.7, 28.5, 151.6, 'Warning'),
    ('invoices · SELECT open', 'invoices', 32.5, 34.7, 67.6, 'Healthy'),
    ('api_keys · SELECT hash', 'api_keys', 149.0, 4.2, 37.5, 'Healthy'),
    ('sessions · UPDATE seen', 'sessions', 41.2, 16.8, 41.5, 'Healthy'),
    ('ledger · SUM amount', 'ledger_entries', 3.4, 214.0, 43.6, 'Critical'),
]

# ---------------------------------------------------------------------------
# 3. Connections, Pools & Sessions fixtures
# ---------------------------------------------------------------------------
PGSESS_SUMMARY = [
    series('Active Backends', {'stat': 'active'}, 84, profile='traffic', amount=.26, night=.45, integer=True, min=12),
    series('Idle in Transaction', {'stat': 'idle-tx'}, 12, profile='spikes', amount=.8, period=1800, integer=True, min=1),
    series('PgBouncer Wait Queue', {'stat': 'wait-queue'}, 7, profile='spikes', amount=.9, period=1500, integer=True, min=0),
    series('Blocked Sessions', {'stat': 'blocked'}, 3, profile='errors', amount=.75, integer=True, min=0),
    series('Longest Open Tx', {'stat': 'longest-tx'}, 48.2, profile='latency', amount=.45, min=4),
    series('Max Connections Used', {'stat': 'max-conn'}, 74.2, profile='saturation', max=100),
]

PGSESS_STATES = [
    series('Active', {'state': 'active'}, 68, profile='traffic', amount=.26, night=.44),
    series('Idle in Tx', {'state': 'idle-in-tx'}, 14, profile='spikes', amount=.75, period=1800),
    series('Lock Wait', {'state': 'lock-wait'}, 6, profile='spikes', amount=1.2, period=1800),
    series('Idle', {'state': 'idle'}, 60, profile='traffic', amount=.15, night=.72),
]

PGSESS_POOL_SATURATION = [
    series('analytics-ro pool', {'pool': 'analytics-ro'}, 91.2, profile='saturation', max=100),
    series('pgbouncer-tx pool', {'pool': 'pgbouncer-tx'}, 86.5, profile='saturation', max=100),
    series('primary-rw conns', {'pool': 'primary-rw'}, 74.2, profile='saturation', max=100),
    series('pgbouncer-session', {'pool': 'pgbouncer-session'}, 58.4, profile='saturation', max=100),
    series('replica-us-east-1', {'pool': 'replica-us-east-1'}, 51.8, profile='saturation', max=100),
]

PGSESS_ACTIVE_COLS = [
    ('pid', 'PID', 'number'),
    ('app', 'Client App', 'string'),
    ('table_name', 'Table', 'string'),
    ('wait_event', 'Wait Event', 'string'),
    ('blocked_by', 'Blocker PID', 'string'),
    ('duration_s', 'Duration', 'number', 's'),
    ('query', 'Current Statement', 'string'),
    ('state', 'State', 'string'),
]
PGSESS_ACTIVE = [
    (48219, 'checkout-api', 'orders', 'Lock:tuple', 'PID 48104', 48.2, 'UPDATE orders SET status = $2 WHERE id = $1', 'Blocked'),
    (48104, 'billing-worker', 'orders', 'Client:ClientRead', '—', 52.6, 'BEGIN; SELECT ... FROM orders FOR UPDATE', 'Idle in Tx'),
    (48302, 'billing-worker', 'ledger_entries', 'IO:DataFileRead', '—', 19.4, 'SELECT * FROM ledger_entries WHERE account_id = $1', 'Active'),
    (48411, 'session-sweeper', 'sessions', 'Lock:relation', 'PID 48290', 14.8, 'DELETE FROM sessions WHERE expires_at < NOW()', 'Blocked'),
    (48508, 'outbox-relay', 'webhooks_outbox', 'LWLock:WALWrite', '—', 8.2, 'INSERT INTO webhooks_outbox (payload, topic) VALUES (...)', 'Active'),
    (48612, 'analytics-bi', 'audit_events', 'IO:DataFileRead', '—', 34.1, 'SELECT count(*) FROM audit_events WHERE org_id = $1', 'Active'),
    (48701, 'billing-api', 'invoices', 'Client:ClientRead', '—', 6.4, 'SELECT id, total_cents FROM invoices WHERE customer_id = $1', 'Idle in Tx'),
    (48814, 'catalog-api', 'products', 'CPU', '—', 1.2, 'SELECT p.id, p.sku FROM products p JOIN inventory i ...', 'Active'),
    (48902, 'auth-edge', 'api_keys', 'CPU', '—', 0.4, 'SELECT token_hash, user_id FROM api_keys WHERE prefix = $1', 'Active'),
]

PGSESS_TOPOLOGY_COLS = [
    ('source', 'Source', 'string'),
    ('target', 'Target', 'string'),
    ('value', 'Sessions', 'number', 'conns'),
    ('status', 'State', 'string'),
    ('latency_ms', 'Pool Wait', 'number', 'ms'),
    ('error_pct', 'Timeout %', 'number', '%'),
    ('trend', 'Concurrency Trend', 'string'),
]
PGSESS_TOPOLOGY = [
    ('Checkout API', 'PgBouncer TX Pool', 420, 'Elevated', 14.2, 0.18, [310, 325, 340, 355, 370, 385, 378, 395, 412, 405, 418, 420]),
    ('Billing Worker', 'PgBouncer TX Pool', 210, 'Elevated', 22.8, 0.34, [150, 158, 166, 174, 182, 190, 186, 196, 204, 201, 208, 210]),
    ('Auth & Catalog', 'PgBouncer Read Pool', 340, 'Healthy', 2.4, 0.01, [280, 290, 298, 305, 314, 322, 318, 326, 334, 330, 338, 340]),
    ('BI & Reports', 'Analytics Pool', 110, 'Elevated', 86.4, 0.62, [68, 72, 78, 82, 88, 94, 91, 98, 104, 102, 108, 110]),
    ('PgBouncer TX Pool', 'Postgres Primary', 96, 'Elevated', 18.4, 0.24, [72, 76, 79, 82, 85, 88, 87, 91, 94, 92, 95, 96]),
    ('PgBouncer Read Pool', 'Sync Replica (US-E)', 52, 'Healthy', 4.1, 0.01, [42, 44, 45, 47, 48, 49, 48, 50, 51, 50, 52, 52]),
    ('Analytics Pool', 'Async Replica (EU-W)', 44, 'Elevated', 64.2, 0.41, [28, 30, 32, 34, 36, 38, 37, 40, 42, 41, 43, 44]),
]

PGSESS_LOCK_TREE_COLS = [
    ('id', 'PID', 'string'),
    ('parent', 'Blocked By', 'string'),
    ('label', 'Session', 'string'),
    ('mode', 'Lock Mode', 'string'),
    ('wait_ms', 'Wait / Hold', 'number', 'ms'),
    ('table_name', 'Table', 'string'),
    ('detail', 'SQL Statement', 'string'),
    ('status', 'State', 'string'),
]
PGSESS_LOCK_TREE = [
    ('48104', '', 'PID 48104 · billing-worker', 'RowExclusive', 52600, 'orders', 'BEGIN; SELECT ... FROM orders FOR UPDATE (idle in tx)', 'Critical'),
    ('48219', '48104', 'PID 48219 · checkout-api', 'TupleLock', 48200, 'orders', 'UPDATE orders SET status = $2 WHERE id = $1', 'Critical'),
    ('48234', '48219', 'PID 48234 · checkout-api', 'TupleLock', 31400, 'orders', 'UPDATE orders SET shipped_at = NOW() WHERE id = $1', 'Warning'),
    ('48248', '48219', 'PID 48248 · refunds-svc', 'ShareUpdateExcl', 18900, 'orders', 'UPDATE orders SET refund_id = $2 WHERE id = $1', 'Warning'),
    ('48261', '48104', 'PID 48261 · ledger-sync', 'RowShare', 12400, 'ledger_entries', 'INSERT INTO ledger_entries SELECT ... FROM orders', 'Warning'),
    ('48290', '', 'PID 48290 · session-sweeper', 'AccessExclusive', 21400, 'sessions', 'ALTER TABLE sessions DETACH PARTITION p_2026_11', 'Critical'),
    ('48411', '48290', 'PID 48411 · auth-edge', 'AccessShare', 14800, 'sessions', 'DELETE FROM sessions WHERE expires_at < NOW()', 'Warning'),
    ('48428', '48290', 'PID 48428 · storefront-web', 'RowExclusive', 9600, 'sessions', 'UPDATE sessions SET last_seen = NOW() WHERE sid = $1', 'Warning'),
]

# ---------------------------------------------------------------------------
# 4. WAL, Checkpoints & Replication fixtures
# ---------------------------------------------------------------------------
PGREPL_SUMMARY = [
    series('WAL Write Rate', {'stat': 'wal-rate'}, 142, profile='traffic', amount=.26, night=.58),
    series('Sync Replica Lag', {'stat': 'sync-lag'}, 6.2, profile='latency', amount=.24, min=1.2),
    series('Async Replica Lag', {'stat': 'async-lag'}, 18.4, profile='latency', amount=.38, min=3.5),
    series('Checkpoint Write', {'stat': 'ckpt-write'}, 14.8, profile='sawtooth', amount=.45, period=1800, min=4),
    series('Unarchived WAL', {'stat': 'unarchived'}, 12, profile='spikes', amount=.6, period=2400, integer=True, min=2),
    series('Max Slot Retained', {'stat': 'slot-wal'}, 4.8, profile='sawtooth', amount=.35, period=3600, min=1.2),
]

PGREPL_LAG_BY_REPLICA = [
    series('sync-us-east-1', {'replica': 'sync-us-east-1'}, 6.2, profile='latency', amount=.22, min=1.2),
    series('async-eu-west-1', {'replica': 'async-eu-west-1'}, 18.4, profile='latency', amount=.36, min=4.0),
    series('analytics-ro', {'replica': 'analytics-ro'}, 64.8, profile='latency', amount=.42, min=14.0),
    series('cdc-debezium', {'replica': 'cdc-debezium'}, 92.4, profile='spikes', amount=.75, period=2100, min=18.0),
]

PGREPL_CHECKPOINTS = [
    series('Timed Ckpt', {'flush': 'timed'}, 68.4, profile='sawtooth', amount=.5, period=1800),
    series('Req Ckpt', {'flush': 'requested'}, 24.2, profile='spikes', amount=.85, period=2400),
    series('BgWriter', {'flush': 'bgwriter'}, 31.6, profile='traffic', amount=.22, night=.55),
    series('Backend', {'flush': 'backend'}, 11.4, profile='spikes', amount=.9, period=1800),
]

PGREPL_SLOT_GAUGES = [
    series('cdc-debezium slot', {'slot': 'cdc-debezium'}, 82.4, profile='saturation', max=100),
    series('analytics-ro slot', {'slot': 'analytics-ro'}, 64.8, profile='saturation', max=100),
    series('pg_wal occupancy', {'slot': 'pg-wal'}, 54.2, profile='sawtooth', amount=.24, period=2400, max=100),
    series('async-eu-west-1', {'slot': 'async-eu-west-1'}, 38.6, profile='level', amount=.03, max=100),
    series('sync-us-east-1', {'slot': 'sync-us-east-1'}, 18.2, profile='level', amount=.02, max=100),
]

PGREPL_SLOTS_COLS = [
    ('replica', 'Standby / Slot', 'string'),
    ('role', 'Type', 'string'),
    ('sync_state', 'Sync Mode', 'string'),
    ('lag_ms', 'Replay Lag', 'number', 'ms'),
    ('wal_gib', 'WAL Retained', 'number', 'GiB'),
    ('lsn_delta', 'LSN Delta', 'string'),
    ('trend', 'Lag Trend', 'string'),
    ('status', 'State', 'string'),
]
PGREPL_SLOTS = [
    ('cdc-debezium', 'Logical (pgoutput)', 'async', 92.4, 4.8, '118 MB', [48, 52, 58, 64, 71, 78, 74, 82, 88, 86, 91, 92.4], 'Warning'),
    ('analytics-ro', 'Physical Standby', 'async', 64.8, 3.1, '74 MB', [38, 41, 45, 48, 52, 56, 54, 58, 62, 61, 64, 64.8], 'Warning'),
    ('async-eu-west-1', 'Physical Standby', 'async', 18.4, 1.4, '16 MB', [14, 15, 16, 17, 18, 19, 17, 18, 19, 18, 18.5, 18.4], 'Streaming'),
    ('sync-us-east-1', 'Physical Quorum', 'sync', 6.2, 0.4, '1.2 MB', [5.4, 5.6, 5.8, 6.0, 6.1, 6.3, 5.9, 6.1, 6.4, 6.1, 6.2, 6.2], 'Streaming'),
]

PGREPL_SLO_WINDOWS = [
    series('sync-us-east-1 ok', {'replica': 'sync-us-east-1', 'class': 'ok'}, 3600, profile='level', amount=.01),
    series('sync-us-east-1 lag', {'replica': 'sync-us-east-1', 'class': 'lag'}, 0.12, profile='errors', amount=.4),
    series('async-eu-west-1 ok', {'replica': 'async-eu-west-1', 'class': 'ok'}, 3600, profile='level', amount=.01),
    series('async-eu-west-1 lag', {'replica': 'async-eu-west-1', 'class': 'lag'}, 0.85, profile='errors', amount=.6),
    series('analytics-ro ok', {'replica': 'analytics-ro', 'class': 'ok'}, 3600, profile='level', amount=.01),
    series('analytics-ro lag', {'replica': 'analytics-ro', 'class': 'lag'}, 2.9, profile='errors', amount=.8),
    series('cdc-debezium ok', {'replica': 'cdc-debezium', 'class': 'ok'}, 3600, profile='level', amount=.01),
    series('cdc-debezium lag', {'replica': 'cdc-debezium', 'class': 'lag'}, 4.8, profile='errors', amount=.95),
]

PGREPL_STATE_HISTORY = [
    series('sync-us-east-1', {'replica': 'sync-us-east-1'}, 2, profile='outage', scenario='pgrepl/sync', amount=.1, dip=.06, hold=1),
    series('async-eu-west-1', {'replica': 'async-eu-west-1'}, 2, profile='outage', scenario='pgrepl/async', amount=.45, dip=.16, hold=2),
    series('analytics-ro', {'replica': 'analytics-ro'}, 2, profile='outage', scenario='pgrepl/analytics', amount=.72, dip=.28, hold=3),
    series('cdc-debezium', {'replica': 'cdc-debezium'}, 2, profile='outage', scenario='pgrepl/cdc', amount=.88, dip=.36, hold=4),
]

PGREPL_WAL_OPS = [
    series('Heap Inserts', {'op': 'heap-insert'}, 48.2, profile='traffic', amount=.24, night=.55),
    series('HOT Updates', {'op': 'hot-update'}, 34.6, profile='traffic', amount=.28, night=.52),
    series('Full-Page Writes', {'op': 'fpw'}, 29.4, profile='sawtooth', amount=.42, period=1800),
    series('B-Tree Index Splits', {'op': 'btree-split'}, 19.8, profile='traffic', amount=.26, night=.58),
    series('Vacuum & Freeze', {'op': 'vacuum-freeze'}, 10.4, profile='spikes', amount=.75, period=2400),
]

PGREPL_CKPT_HIST_COLS = [
    ('bucket', 'Sync Duration', 'string'),
    ('lower', 'Lower (s)', 'number', 's'),
    ('upper', 'Upper (s)', 'number', 's'),
    ('count', 'Checkpoints', 'number'),
    ('baseline', 'Prior Week', 'number'),
]
PGREPL_CKPT_HIST = [
    ('≤ 1 s', 0, 1, 18, 22),
    ('1–2 s', 1, 2, 46, 52),
    ('2–4 s', 2, 4, 94, 108),
    ('4–7 s', 4, 7, 148, 152),
    ('7–10 s', 7, 10, 126, 114),
    ('10–15 s', 10, 15, 74, 58),
    ('15–20 s', 15, 20, 44, 24),
    ('20–25 s', 20, 25, 28, 12),
    ('25–30 s', 25, 30, 14, 5),
    ('> 30 s', 30, 45, 8, 2),
]


def drilldown_fixtures(pack_id, table_fn):
    out = []
    for key, s, afv in [
        ('pgdisk_summary', PGDISK_SUMMARY, None),
        ('pgdisk_io_directional', PGDISK_IO_DIRECTIONAL, None),
        ('pgdisk_saturation', PGDISK_SATURATION, None),
        ('pgdisk_vacuum_state', PGDISK_VACUUM_STATE, {'table': 'all'}),
        ('pgq_summary', PGQ_SUMMARY, None),
        ('pgq_latency_quantiles', PGQ_LATENCY_QUANTILES, None),
        ('pgq_slo_queries', PGQ_SLO_QUERIES, None),
        ('pgsess_summary', PGSESS_SUMMARY, None),
        ('pgsess_states', PGSESS_STATES, None),
        ('pgsess_pool_saturation', PGSESS_POOL_SATURATION, None),
        ('pgrepl_summary', PGREPL_SUMMARY, None),
        ('pgrepl_lag_by_replica', PGREPL_LAG_BY_REPLICA, {'replica': 'all'}),
        ('pgrepl_checkpoints', PGREPL_CHECKPOINTS, None),
        ('pgrepl_slot_gauges', PGREPL_SLOT_GAUGES, None),
        ('pgrepl_slo_windows', PGREPL_SLO_WINDOWS, None),
        ('pgrepl_state_history', PGREPL_STATE_HISTORY, {'replica': 'all'}),
        ('pgrepl_wal_ops', PGREPL_WAL_OPS, None),
    ]:
        item = {'id': pack_id + '-' + key.replace('_', '-'), 'metric': 'paprika_example_' + key, 'series': s}
        if afv:
            item['allFilterValues'] = afv
        out.append(item)

    for key, cols, rows, afv in [
        ('pgdisk_inventory', PGDISK_INVENTORY_COLS, PGDISK_INVENTORY, {'table_name': 'all'}),
        ('pgdisk_advisories', PGDISK_ADVISORIES_COLS, PGDISK_ADVISORIES, {'table_name': 'all'}),
        ('pgdisk_vacuum_box', PGDISK_VACUUM_BOX_COLS, PGDISK_VACUUM_BOX, None),
        ('pgq_dbtime_treemap', PGQ_DBTIME_TREEMAP_COLS, PGQ_DBTIME_TREEMAP, None),
        ('pgq_statements', PGQ_STATEMENTS_COLS, PGQ_STATEMENTS, {'table_name': 'all'}),
        ('pgq_histogram', PGQ_HISTOGRAM_COLS, PGQ_HISTOGRAM, None),
        ('pgq_impact_scatter', PGQ_IMPACT_SCATTER_COLS, PGQ_IMPACT_SCATTER, None),
        ('pgsess_active', PGSESS_ACTIVE_COLS, PGSESS_ACTIVE, {'table_name': 'all'}),
        ('pgsess_topology', PGSESS_TOPOLOGY_COLS, PGSESS_TOPOLOGY, None),
        ('pgsess_lock_tree', PGSESS_LOCK_TREE_COLS, PGSESS_LOCK_TREE, {'table_name': 'all'}),
        ('pgrepl_slots', PGREPL_SLOTS_COLS, PGREPL_SLOTS, {'replica': 'all'}),
        ('pgrepl_ckpt_hist', PGREPL_CKPT_HIST_COLS, PGREPL_CKPT_HIST, None),
    ]:
        item = {'id': pack_id + '-' + key.replace('_', '-'), 'metric': 'paprika_example_' + key, 'records': table_fn(cols, rows)}
        if afv:
            item['allFilterValues'] = afv
        out.append(item)

    return out


def postgres_disk_board(h):
    table_sel = [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]
    return (
        'PostgreSQL · Storage, Disk & Vacuum',
        'Dedicated PostgreSQL storage, NVMe I/O, tablespace headroom, dead-tuple bloat treemap, autovacuum sawtooth cycles, per-table heap/index inventory, and reclaim advisories. Click any table tile to cross-filter storage diagnostics.',
        'Showcase/Databases',
        30,
        [
            {'name': 'cluster', 'label': 'Cluster', 'options': ['prod-primary', 'billing-db', 'analytics-ro'], 'defaultValue': 'prod-primary'},
            {'name': 'table', 'label': 'Table', 'options': PG_TABLE_OPTIONS, 'defaultValue': 'all'},
        ],
        [
            h.stat('pgdisk-kpi-used', 'Disk Used', 'paprika_example_pgdisk_summary{stat="storage-used"}', (0, 0, 2, 2), 'shield', 'down', '%', 1, first=True,
                   thresholds=h.statuses((0, 'ok'), (75, 'warning'), (88, 'critical')),
                   opens=h.opens('dd-pgdisk-back', 'Back to PostgreSQL Analytics', h.BOARD['postgres'])),
            h.stat('pgdisk-kpi-iops', 'NVMe Disk IOPS', 'paprika_example_pgdisk_summary{stat="iops"}', (2, 0, 2, 2), 'activity', 'down', 'K', 1),
            h.stat('pgdisk-kpi-bloat', 'Dead-Tuple Bloat', 'paprika_example_pgdisk_summary{stat="bloat"}', (4, 0, 2, 2), 'target', 'down', '%', 1,
                   thresholds=h.statuses((0, 'ok'), (25, 'warning'), (38, 'critical'))),
            h.stat('pgdisk-kpi-workers', 'Autovacuum Workers', 'paprika_example_pgdisk_summary{stat="workers"}', (6, 0, 2, 2), 'activity', 'down', '', 0,
                   thresholds=h.statuses((0, 'ok'), (4, 'warning'), (6, 'critical'))),
            h.stat('pgdisk-kpi-xid', 'XID Wraparound Age', 'paprika_example_pgdisk_summary{stat="xid-age"}', (8, 0, 2, 2), 'shield', 'down', '%', 1,
                   thresholds=h.statuses((0, 'ok'), (55, 'warning'), (75, 'critical'))),
            h.stat('pgdisk-kpi-temp', 'Temp Spill', 'paprika_example_pgdisk_summary{stat="temp-spill"}', (10, 0, 2, 2), 'network', 'down', 'MB/h', 0,
                   thresholds=h.statuses((0, 'ok'), (350, 'warning'), (700, 'critical')),
                   opens=h.opens('dd-pgdisk-to-queries', 'Inspect Query Performance', h.BOARD['pg_queries'])),
            h.widget('pgdisk-io-throughput', 'NVMe Disk Read vs Write Throughput', 'paprika_example_pgdisk_io_directional', (0, 2, 6, 5), unit='MB/s',
                     plugin='directional-traffic', config=h.DIRECTIONAL,
                     options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22,
                              'referenceLines': [{'value': 480, 'label': 'NVMe ceiling'}]}),
            h.widget('pgdisk-saturation', 'Tablespace, WAL & Wraparound Saturation', 'paprika_example_pgdisk_saturation', (6, 2, 6, 5), unit='%', decimals=1,
                     plugin='threshold-gauge',
                     config={'display': 'segmented', 'segments': 24, 'showThresholds': True, 'showStatus': True, 'seriesMode': 'all', 'maxSeries': 5},
                     options={'min': 0, 'max': 100, 'thresholds': h.statuses((0, 'ok'), (70, 'warning'), (85, 'critical'))},
                     drilldowns=[h.opens('dd-pgdisk-to-repl', 'Inspect WAL & Replication', h.BOARD['pg_replication'])]),
            h.widget('pgdisk-vacuum-history', 'Autovacuum & Freeze Phase History by Table', 'paprika_example_pgdisk_vacuum_state{table={{table}}}', (0, 7, 6, 5),
                     plugin='status-history', config=h.history_rows('table', 6, 96),
                     options={'decimals': 0, 'thresholds': [
                         {'value': 0, 'status': 'critical', 'label': 'Freeze Blocked'},
                         {'value': 1, 'status': 'warning', 'label': 'Vacuuming'},
                         {'value': 2, 'status': 'ok', 'label': 'Idle / Healthy'},
                     ]}),
            h.widget('pgdisk-table-boxplot', 'Vacuum Cycle Duration Spread by Table (s)', h.fixture_query('paprika_example_pgdisk_vacuum_box'), (6, 7, 6, 5),
                     unit='s', decimals=1, plugin='box-plot', kind='records',
                     description='Compares min, Q1, median, Q3, max, and outlier vacuum runs against the 45 s autovacuum budget. Click any box to filter the dashboard to that table.',
                     config={
                         'category': 'table_name',
                         'min': 'min_s',
                         'q1': 'q1_s',
                         'median': 'median_s',
                         'q3': 'q3_s',
                         'max': 'max_s',
                         'mean': 'mean_s',
                         'outliers': 'outliers',
                         'status': 'status',
                         'slaThreshold': 45,
                         'slaLabel': '45 s budget',
                     },
                     selection_bindings=table_sel),
            h.widget('pgdisk-bloat-treemap', 'Table Footprint & Dead-Tuple Bloat by Schema', h.fixture_query('paprika_example_pg_bloat_treemap'), (0, 12, 6, 6),
                     unit='GiB', plugin='record-treemap', kind='records',
                     description='Click any table tile to filter the vacuum sawtooth, storage inventory, and reclaim advisories to that relation.',
                     config={'label': 'table_name', 'group': 'schema_name', 'value': 'size_gib', 'colorField': 'bloat_pct', 'colorMin': 0, 'colorMax': 45},
                     options={'colorRamp': 'thermal', 'treemapSizeBy': 'value'},
                     selection_bindings=table_sel),
            h.widget('pgdisk-vacuum-sawtooth', 'Autovacuum & Dead-Tuple Sawtooth', 'paprika_example_pg_vacuum_tables{table={{table}}}', (6, 12, 6, 6),
                     unit='K', plugin='small-multiples',
                     config={'maxSeries': 6, 'maxPoints': 180, 'columns': 3},
                     options={'palette': 'ocean', 'display': 'area', 'fillOpacity': .18}),
            h.widget('pgdisk-table-inventory', 'Table Storage, Index Overhead & Autovacuum Inventory',
                     template({'fixture': 'paprika_example_pgdisk_inventory', 'filters': {'table_name': '@@table@@'}}),
                     (0, 18, 12, 6), decimals=1, plugin='record-table', kind='records',
                     description='Ranked worst-first by bloat status and dead-tuple percentage. Click Explore on any table to open its Query Performance breakdown.',
                     config={
                         'columns': ['table_name', 'schema_name', 'heap_gib', 'index_gib', 'bloat_pct', 'dead_tuples_k', 'last_vacuum', 'health'],
                         'pageSize': 8,
                         'density': 'compact',
                         'rank': {'status': 'health', 'value': 'bloat_pct', 'order': 'descending', 'rail': True},
                         'cellStyles': [
                             h.bar('bloat_pct', 50, '%', (0, 'ok'), (20, 'warning'), (35, 'critical')),
                             h.badge('health', Healthy='ok', Warning='warning', Critical='critical'),
                         ],
                     },
                     options={'recordGaugeMode': 'lcd', **h.SPARKLINE_TABLE},
                     drilldowns=[{'id': 'dd-pgdisk-table-queries', 'title': 'Inspect table queries', 'dashboardId': h.BOARD['pg_queries'], 'carryTimeRange': True,
                                  'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            h.widget('pgdisk-advisories', 'Storage Reclaim, Vacuum & Index Bloat Advisories',
                     template({'fixture': 'paprika_example_pgdisk_advisories', 'filters': {'table_name': '@@table@@'}}),
                     (0, 24, 12, 6), unit='GiB', decimals=1, plugin='record-list', kind='records',
                     config={'title': 'title', 'subtitle': 'subtitle', 'body': 'detail', 'metric': 'reclaim_gib', 'status': 'status', 'emoji': 'emoji'},
                     options={'recordCardStyle': 'grid', 'recordCardMedia': 'emoji', 'palette': 'ocean'}),
        ],
    )


def postgres_queries_board(h):
    table_sel = [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]
    slo_scope = 'paprika_example_pgq_slo_queries{tier=~"checkout|billing|oltp|auth"'
    slo_cfg = {'objective': 99.9, 'period': '30d', 'total': slo_scope + '}', 'bad': slo_scope + ',class="slow"}', 'burnAlerts': 'page', 'groupBy': 'tier', 'maxRows': 4}
    return (
        'PostgreSQL · Query Performance & Plans',
        'Dedicated pg_stat_statements & execution plan analyzer: 30-day query latency SLO burn windows, bimodal duration histogram with p50/p95/p99 and SLA cutoff, statement impact bubble quadrant, latency percentiles, execution distribution heatmap, scan ratios, and SQL trace waterfalls.',
        'Showcase/Databases',
        30,
        [
            {'name': 'cluster', 'label': 'Cluster', 'options': ['prod-primary', 'billing-db', 'analytics-ro'], 'defaultValue': 'prod-primary'},
            {'name': 'table', 'label': 'Table', 'options': PG_TABLE_OPTIONS, 'defaultValue': 'all'},
        ],
        [
            h.stat('pgq-kpi-qps', 'Query Rate', 'paprika_example_pgq_summary{stat="qps"}', (0, 0, 2, 2), 'activity', 'up', 'q/s', 0, first=True,
                   opens=h.opens('dd-pgq-back', 'Back to PostgreSQL Analytics', h.BOARD['postgres'])),
            h.stat('pgq-kpi-p95', 'p95 Query Latency', 'paprika_example_pgq_summary{stat="p95"}', (2, 0, 2, 2), 'target', 'down', 'ms', 1,
                   thresholds=h.statuses((0, 'ok'), (60, 'warning'), (120, 'critical'))),
            h.stat('pgq-kpi-seq', 'Seq Scan Share', 'paprika_example_pgq_summary{stat="seq-share"}', (4, 0, 2, 2), 'target', 'down', '%', 1,
                   thresholds=h.statuses((0, 'ok'), (12, 'warning'), (25, 'critical'))),
            h.stat('pgq-kpi-cache', 'Buffer Cache Hit', 'paprika_example_pgq_summary{stat="cache-hit"}', (6, 0, 2, 2), 'shield', 'up', '%', 2,
                   thresholds=h.statuses((0, 'critical'), (98.5, 'warning'), (99.0, 'ok'))),
            h.stat('pgq-kpi-temp', 'Temp Sorts', 'paprika_example_pgq_summary{stat="temp-sorts"}', (8, 0, 2, 2), 'network', 'down', 'MB/h', 0,
                   thresholds=h.statuses((0, 'ok'), (300, 'warning'), (600, 'critical')),
                   opens=h.opens('dd-pgq-to-disk', 'Inspect Storage & Vacuum', h.BOARD['pg_disk'])),
            h.stat('pgq-kpi-plan', 'Mean Plan Time', 'paprika_example_pgq_summary{stat="plan-ms"}', (10, 0, 2, 2), 'activity', 'down', 'ms', 1,
                   thresholds=h.statuses((0, 'ok'), (3, 'warning'), (8, 'critical'))),
            h.widget('pgq-latency-slo', '30-Day Query Latency SLO (< 50 ms by Workload Tier)', h.objective_query(slo_cfg), (0, 2, 6, 5), unit='%', decimals=2,
                     plugin='slo-summary', config=slo_cfg,
                     options={'sloColors': {'ok': '#059669', 'warning': '#d97706', 'critical': '#e11d48', 'track': '#e5e7eb'}}),
            h.widget('pgq-duration-histogram', 'Query Duration Distribution Histogram (ms)', h.fixture_query('paprika_example_pgq_histogram'), (6, 2, 6, 5),
                     unit='q/min', decimals=0, plugin='histogram', kind='records',
                     description='Exposes the bimodal split between cache-hit queries (2–10 ms) and disk-spill / lock-wait tail queries (> 50 ms SLA) against the prior-window baseline curve.',
                     config={
                         'bucket': 'bucket',
                         'count': 'count',
                         'lower': 'lower',
                         'upper': 'upper',
                         'baseline': 'baseline',
                         'slaThreshold': 50,
                         'slaLabel': 'SLA 50 ms',
                         'showQuantiles': True,
                         'showBaseline': True,
                         'xLabel': 'Execution Duration',
                         'yLabel': 'Queries / min',
                     }),
            h.widget('pgq-impact-scatter', 'Statement Impact Quadrant · Calls/s vs Mean Latency', h.fixture_query('paprika_example_pgq_impact_scatter'), (0, 7, 12, 6),
                     unit='s', decimals=1, plugin='scatter-quadrant', kind='records',
                     description='Log-log scatter of call rate vs mean latency, sized by total DB time consumed per minute. Top-right bubbles are the highest-leverage SQL optimization targets. Click any bubble to filter statements and traces by table.',
                     config={
                         'label': 'fingerprint',
                         'x': 'calls_s',
                         'y': 'mean_ms',
                         'size': 'total_db_time_s',
                         'color': 'status',
                         'group': 'table_name',
                         'xScale': 'log',
                         'yScale': 'log',
                         'xLabel': 'Call Rate (q/s · log)',
                         'yLabel': 'Mean Latency (ms · log)',
                         'sizeLabel': 'DB Time / min',
                         'xSplit': 20,
                         'ySplit': 50,
                         'quadrantLabels': ['Hot & Slow · Fix First', 'Slow Batch / Scans', 'High Volume · Fast', 'Healthy'],
                     },
                     selection_bindings=table_sel),
            h.widget('pgq-latency-quantiles', 'Query Latency Percentiles (p50 / p95 / p99)', 'paprika_example_pgq_latency_quantiles', (0, 13, 6, 5), unit='ms', decimals=1,
                     options={'palette': 'ember', 'display': 'area', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': True, 'fillOpacity': .14, 'lineWidth': 2,
                              'referenceLines': [{'value': 100, 'label': 'SLA 100 ms'}]}),
            h.widget('pgq-latency-dist', 'Query Execution Latency Distribution', 'paprika_example_pg_query_latency_bucket', (6, 13, 6, 5), unit='q/s',
                     plugin='distribution-heatmap',
                     config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'q/s', 'colorScale': 'linear', 'maxBuckets': 10, 'maxColumns': 72},
                     options={'colorRamp': 'viridis'}),
            h.widget('pgq-scan-efficiency', 'Index vs Sequential Scans by Table', h.fixture_query('paprika_example_pg_scan_efficiency'), (0, 18, 6, 5),
                     unit='scans/s', plugin='records-bar', kind='records',
                     description='Click any table bar group to filter pg_stat_statements and SQL trace waterfalls to that table.',
                     config={'x': 'table_name', 'y': ['seq_scans', 'idx_scans']},
                     options={'palette': 'paprika', 'stacked': False, 'barRadius': 4, 'showLegend': True},
                     selection_bindings=table_sel),
            h.widget('pgq-dbtime-treemap', 'DB Time Share & Mean Latency by Table', h.fixture_query('paprika_example_pgq_dbtime_treemap'), (6, 18, 6, 5),
                     unit='%', plugin='record-treemap', kind='records',
                     description='Area shows share of total database execution time; heat shows mean latency. Click any tile to filter by table.',
                     config={'label': 'table_name', 'group': 'schema_name', 'value': 'total_time_pct', 'colorField': 'mean_ms', 'colorMin': 0, 'colorMax': 200},
                     options={'colorRamp': 'thermal', 'treemapSizeBy': 'value'},
                     selection_bindings=table_sel),
            h.widget('pgq-statements-table', 'pg_stat_statements Execution & Plan Breakdown',
                     template({'fixture': 'paprika_example_pgq_statements', 'filters': {'table_name': '@@table@@'}}),
                     (0, 23, 12, 6), decimals=1, plugin='record-table', kind='records',
                     description='Ranked worst-first by plan state and mean latency. Click Explore on any statement to jump into Storage & Vacuum or Lock Contention.',
                     config={
                         'columns': ['fingerprint', 'table_name', 'mean_ms', 'p95_ms', 'calls_min', 'cache_hit', 'trend', 'plan'],
                         'pageSize': 8,
                         'density': 'compact',
                         'rank': {'status': 'plan', 'value': 'mean_ms', 'order': 'descending', 'rail': True},
                         'cellStyles': [
                             h.bar('mean_ms', 220, 'ms', (0, 'ok'), (75, 'warning'), (130, 'critical')),
                             {'column': 'trend', 'display': 'sparkline'},
                             h.badge('plan', Index_Only='ok', Bitmap_Scan='info', Seq_Scan='warning', Lock_Wait='critical'),
                         ],
                     },
                     options={'recordGaugeMode': 'lcd', **h.SPARKLINE_TABLE},
                     drilldowns=[
                         {'id': 'dd-pgq-to-disk-table', 'title': 'Inspect table storage & bloat', 'dashboardId': h.BOARD['pg_disk'], 'carryTimeRange': True,
                          'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]},
                         {'id': 'dd-pgq-to-sess-table', 'title': 'Inspect table locks & sessions', 'dashboardId': h.BOARD['pg_sessions'], 'carryTimeRange': True,
                          'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]},
                     ]),
            h.widget('pgq-traces', 'Slow SQL & Plan Execution Traces',
                     '{ resource.paprika.fixture = "paprika_example_pg_traces" && resource.table = {{table}} }',
                     (0, 29, 12, 6), type='traces', unit='ms', decimals=1, kind='traces',
                     options={'traceView': 'waterfall', 'traceColorMode': 'duration', 'traceIconMode': 'auto', 'traceIcons': h.TRACE_PROVIDER_RULES}),
        ],
    )


def postgres_sessions_board(h):
    table_sel = [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]
    return (
        'PostgreSQL · Connections, Pools & Sessions',
        'Dedicated connection pool, PgBouncer queue, live pg_blocking_pids lock-chain hierarchy tree, wait-event streamgraph, session state trends, table × lock-mode contention matrix, and client pooler routing topology.',
        'Showcase/Databases',
        30,
        [
            {'name': 'cluster', 'label': 'Cluster', 'options': ['prod-primary', 'billing-db', 'analytics-ro'], 'defaultValue': 'prod-primary'},
            {'name': 'table', 'label': 'Table', 'options': PG_TABLE_OPTIONS, 'defaultValue': 'all'},
        ],
        [
            h.stat('pgsess-kpi-active', 'Backends', 'paprika_example_pgsess_summary{stat="active"}', (0, 0, 2, 2), 'activity', 'down', '', 0, first=True,
                   thresholds=h.statuses((0, 'ok'), (120, 'warning'), (160, 'critical')),
                   opens=h.opens('dd-pgsess-back', 'Back to PostgreSQL Analytics', h.BOARD['postgres'])),
            h.stat('pgsess-kpi-idle-tx', 'Idle in Transaction', 'paprika_example_pgsess_summary{stat="idle-tx"}', (2, 0, 2, 2), 'target', 'down', '', 0,
                   thresholds=h.statuses((0, 'ok'), (8, 'warning'), (20, 'critical'))),
            h.stat('pgsess-kpi-waitq', 'PgBouncer Queue', 'paprika_example_pgsess_summary{stat="wait-queue"}', (4, 0, 2, 2), 'network', 'down', '', 0,
                   thresholds=h.statuses((0, 'ok'), (5, 'warning'), (15, 'critical'))),
            h.stat('pgsess-kpi-blocked', 'Blocked Sessions', 'paprika_example_pgsess_summary{stat="blocked"}', (6, 0, 2, 2), 'shield', 'down', '', 0,
                   thresholds=h.statuses((0, 'ok'), (3, 'warning'), (10, 'critical'))),
            h.stat('pgsess-kpi-longtx', 'Longest Open Tx', 'paprika_example_pgsess_summary{stat="longest-tx"}', (8, 0, 2, 2), 'target', 'down', 's', 1,
                   thresholds=h.statuses((0, 'ok'), (30, 'warning'), (90, 'critical'))),
            h.stat('pgsess-kpi-maxconn', 'Max Conns Used', 'paprika_example_pgsess_summary{stat="max-conn"}', (10, 0, 2, 2), 'activity', 'down', '%', 1,
                   thresholds=h.statuses((0, 'ok'), (75, 'warning'), (90, 'critical'))),
            h.widget('pgsess-lock-tree', 'Live Blocking Lock Chain (pg_blocking_pids)',
                     template({'fixture': 'paprika_example_pgsess_lock_tree', 'filters': {'table_name': '@@table@@'}}),
                     (0, 2, 6, 6), unit='ms', decimals=0, plugin='lock-tree', kind='records',
                     description='Traces root blockers on the left to cascading waiting sessions on the right. Hover any node to spotlight its ancestor/descendant chain; click a session to filter by table.',
                     config={
                         'id': 'id',
                         'parent': 'parent',
                         'label': 'label',
                         'mode': 'mode',
                         'value': 'wait_ms',
                         'detail': 'detail',
                         'table': 'table_name',
                         'status': 'status',
                         'valueLabel': 'Wait',
                     },
                     selection_bindings=table_sel),
            h.widget('pgsess-wait-stream', 'Wait-Event Workload Streamgraph', 'paprika_example_pg_wait_events', (6, 2, 6, 6), unit='sessions', decimals=1,
                     plugin='streamgraph', config={'offset': 'silhouette', 'maxSeries': 6},
                     description='Organic centered stream showing how CPU, Lock:tuple, IO:Read, and WALWrite share surges over time. Drag horizontally across the stream to zoom the dashboard time window.',
                     options={'palette': 'paprika'}),
            h.widget('pgsess-states', 'Session States Over Time (pg_stat_activity)', 'paprika_example_pgsess_states', (0, 8, 6, 5), unit='sessions',
                     plugin='stacked-timeseries', config=h.STACKED,
                     options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22, 'legendStats': True}),
            h.widget('pgsess-wait-events', 'Active Sessions by Wait Event', 'paprika_example_pg_wait_events', (6, 8, 6, 5), unit='sessions', decimals=1,
                     plugin='stacked-timeseries', config=h.STACKED,
                     options={'palette': 'ember', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .24, 'legendStats': True,
                              'referenceLines': [{'value': 16, 'label': 'vCPU ceiling (16)'}]}),
            h.widget('pgsess-lock-matrix', 'Table × Lock-Mode Contention Heatmap (ms)', h.fixture_query('paprika_example_pg_lock_matrix'), (0, 13, 6, 5),
                     unit='ms', decimals=1, plugin='record-matrix', kind='records',
                     description='Click any cell to filter the lock tree and active sessions table to that relation.',
                     config={'x': 'lock_mode', 'y': 'table_name', 'value': 'wait_ms'},
                     options={'colorRamp': 'thermal', 'cellSize': 'compact'},
                     selection_bindings=table_sel),
            h.widget('pgsess-pool-gauges', 'PgBouncer & Backend Pool Saturation', 'paprika_example_pgsess_pool_saturation', (6, 13, 6, 5), unit='%', decimals=1,
                     plugin='threshold-gauge',
                     config={'display': 'segmented', 'segments': 24, 'showThresholds': True, 'showStatus': True, 'seriesMode': 'all', 'maxSeries': 5},
                     options={'min': 0, 'max': 100, 'thresholds': h.statuses((0, 'ok'), (75, 'warning'), (88, 'critical'))}),
            h.widget('pgsess-blocking-table', 'Active Sessions, Lock Waits & Blocking Chains',
                     template({'fixture': 'paprika_example_pgsess_active', 'filters': {'table_name': '@@table@@'}}),
                     (0, 18, 12, 6), decimals=1, plugin='record-table', kind='records',
                     description='Ranked worst-first by lock state and transaction duration. Click Explore on any session to inspect slow queries on its target table.',
                     config={
                         'columns': ['pid', 'app', 'table_name', 'wait_event', 'blocked_by', 'duration_s', 'query', 'state'],
                         'pageSize': 9,
                         'density': 'compact',
                         'rank': {'status': 'state', 'value': 'duration_s', 'order': 'descending', 'rail': True},
                         'cellStyles': [
                             h.bar('duration_s', 60, 's', (0, 'ok'), (15, 'warning'), (35, 'critical')),
                             h.badge('state', Active='ok', Idle_in_Tx='warning', Blocked='critical'),
                         ],
                     },
                     options={'recordGaugeMode': 'lcd', **h.SPARKLINE_TABLE},
                     drilldowns=[{'id': 'dd-pgsess-to-queries', 'title': 'Inspect table query performance', 'dashboardId': h.BOARD['pg_queries'], 'carryTimeRange': True,
                                  'bindings': [{'variable': 'table', 'source': 'label', 'value': 'table_name'}]}]),
            h.widget('pgsess-pool-topology', 'Connection Pooler Routing & Client Session Flow', h.fixture_query('paprika_example_pgsess_topology'), (0, 24, 12, 6),
                     unit='conns', plugin='pipeline-topology', kind='records',
                     config=h.FLOW, options={'pipelineStyle': 'flow'},
                     drilldowns=[h.opens('dd-pgsess-to-repl', 'Inspect WAL & Replication', h.BOARD['pg_replication'])]),
        ],
    )


def postgres_replication_board(h):
    replica_sel = [{'variable': 'replica', 'source': 'label', 'value': 'replica'}]
    repl_scope = 'paprika_example_pgrepl_slo_windows{replica=~"sync-us-east-1|async-eu-west-1|analytics-ro|cdc-debezium"'
    repl_slo = {'objective': 99.95, 'period': '30d', 'total': repl_scope + '}', 'bad': repl_scope + ',class="lag"}', 'burnAlerts': 'page', 'groupBy': 'replica', 'maxRows': 4}
    return (
        'PostgreSQL · WAL, Checkpoints & Replication',
        'Dedicated write-ahead log throughput, 30-day replication freshness SLOs, checkpoint sync duration histogram, standby health history, WAL composition breakdown, slot retention gauges, and replication topology.',
        'Showcase/Databases',
        30,
        [
            {'name': 'cluster', 'label': 'Cluster', 'options': ['prod-primary', 'billing-db', 'analytics-ro'], 'defaultValue': 'prod-primary'},
            {'name': 'replica', 'label': 'Replica / Slot', 'options': PG_REPLICA_OPTIONS, 'defaultValue': 'all'},
        ],
        [
            h.stat('pgrepl-kpi-wal', 'WAL Rate', 'paprika_example_pgrepl_summary{stat="wal-rate"}', (0, 0, 2, 2), 'activity', 'down', 'MB/s', 0, first=True,
                   opens=h.opens('dd-pgrepl-back', 'Back to PostgreSQL Analytics', h.BOARD['postgres'])),
            h.stat('pgrepl-kpi-synclag', 'Sync Replica Lag', 'paprika_example_pgrepl_summary{stat="sync-lag"}', (2, 0, 2, 2), 'network', 'down', 'ms', 1,
                   thresholds=h.statuses((0, 'ok'), (25, 'warning'), (100, 'critical'))),
            h.stat('pgrepl-kpi-asynclag', 'Async Replica Lag', 'paprika_example_pgrepl_summary{stat="async-lag"}', (4, 0, 2, 2), 'network', 'down', 'ms', 1,
                   thresholds=h.statuses((0, 'ok'), (80, 'warning'), (250, 'critical'))),
            h.stat('pgrepl-kpi-ckpt', 'Checkpoint Write', 'paprika_example_pgrepl_summary{stat="ckpt-write"}', (6, 0, 2, 2), 'target', 'down', 's', 1,
                   thresholds=h.statuses((0, 'ok'), (20, 'warning'), (45, 'critical'))),
            h.stat('pgrepl-kpi-archive', 'Unarchived WAL', 'paprika_example_pgrepl_summary{stat="unarchived"}', (8, 0, 2, 2), 'shield', 'down', '', 0,
                   thresholds=h.statuses((0, 'ok'), (20, 'warning'), (50, 'critical'))),
            h.stat('pgrepl-kpi-slot', 'Slot WAL', 'paprika_example_pgrepl_summary{stat="slot-wal"}', (10, 0, 2, 2), 'shield', 'down', 'GiB', 1,
                   thresholds=h.statuses((0, 'ok'), (4, 'warning'), (10, 'critical')),
                   opens=h.opens('dd-pgrepl-to-disk', 'Inspect Storage & Disk', h.BOARD['pg_disk'])),
            h.widget('pgrepl-freshness-slo', '30-Day Replication Freshness SLO (< 100 ms Lag)', h.objective_query(repl_slo), (0, 2, 6, 5), unit='%', decimals=2,
                     plugin='slo-summary', config=repl_slo,
                     options={'sloColors': {'ok': '#059669', 'warning': '#d97706', 'critical': '#e11d48', 'track': '#e5e7eb'}}),
            h.widget('pgrepl-ckpt-histogram', 'Checkpoint Sync Duration Distribution (s)', h.fixture_query('paprika_example_pgrepl_ckpt_hist'), (6, 2, 6, 5),
                     unit='ckpts', decimals=0, plugin='histogram', kind='records',
                     description='Distribution of checkpoint fsync completion times with p50/p95/p99 markers and 15 s tail highlight against prior-week baseline.',
                     config={
                         'bucket': 'bucket',
                         'count': 'count',
                         'lower': 'lower',
                         'upper': 'upper',
                         'baseline': 'baseline',
                         'slaThreshold': 15,
                         'slaLabel': 'SLA 15 s',
                         'showQuantiles': True,
                         'showBaseline': True,
                         'xLabel': 'Checkpoint Sync Time',
                         'yLabel': 'Checkpoints',
                     }),
            h.widget('pgrepl-wal-directional', 'WAL Write vs Streaming Replica Replay', 'paprika_example_pg_wal_directional', (0, 7, 6, 5), unit='MB/s',
                     plugin='directional-traffic', config=h.DIRECTIONAL,
                     options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22,
                              'referenceLines': [{'value': 160, 'label': 'Checkpoint cap'}]}),
            h.widget('pgrepl-lag-by-replica', 'Standby Replay & Apply Lag by Replica', 'paprika_example_pgrepl_lag_by_replica{replica={{replica}}}', (6, 7, 6, 5),
                     unit='ms', decimals=1,
                     options={'palette': 'ember', 'display': 'area', 'curve': 'monotone', 'gridStyle': 'dashed', 'showGrid': True, 'showLegend': True, 'legendStats': False, 'fillOpacity': .14, 'lineWidth': 2,
                              'referenceLines': [{'value': 100, 'label': 'SLA 100 ms'}]}),
            h.widget('pgrepl-replica-history', 'Standby & Replication Slot Health History', 'paprika_example_pgrepl_state_history{replica={{replica}}}', (0, 12, 6, 5),
                     plugin='status-history', config=h.history_rows('replica', 4, 96),
                     options={'decimals': 0, 'thresholds': [
                         {'value': 0, 'status': 'critical', 'label': 'Catchup Stall'},
                         {'value': 1, 'status': 'warning', 'label': 'Lagging'},
                         {'value': 2, 'status': 'ok', 'label': 'Streaming'},
                     ]}),
            h.widget('pgrepl-wal-composition', 'WAL Volume Composition by Operation Type', 'paprika_example_pgrepl_wal_ops', (6, 12, 6, 5),
                     unit='MB/s', decimals=1, plugin='pie', config={},
                     options={'palette': 'ocean', 'showLegend': True, 'pieHoverRaise': True, 'pieCallout': True}),
            h.widget('pgrepl-checkpoints', 'Checkpoint & BgWriter Buffer Flushes', 'paprika_example_pgrepl_checkpoints', (0, 17, 6, 5), unit='MB/s', decimals=1,
                     plugin='stacked-timeseries', config=h.STACKED,
                     options={'palette': 'ocean', 'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .22, 'legendStats': True}),
            h.widget('pgrepl-slot-gauges', 'Replication Slot Retention & WAL Headroom', 'paprika_example_pgrepl_slot_gauges', (6, 17, 6, 5), unit='%', decimals=1,
                     plugin='threshold-gauge',
                     config={'display': 'segmented', 'segments': 24, 'showThresholds': True, 'showStatus': True, 'seriesMode': 'all', 'maxSeries': 5},
                     options={'min': 0, 'max': 100, 'thresholds': h.statuses((0, 'ok'), (70, 'warning'), (85, 'critical'))}),
            h.widget('pgrepl-slots-table', 'Streaming Standbys & Logical Replication Slots', h.fixture_query('paprika_example_pgrepl_slots'), (0, 22, 12, 5),
                     decimals=1, plugin='record-table', kind='records',
                     description='Click Explore on any standby or logical slot row to filter the Replay Lag trend chart above to that target.',
                     config={
                         'columns': ['replica', 'role', 'sync_state', 'lag_ms', 'wal_gib', 'lsn_delta', 'trend', 'status'],
                         'pageSize': 6,
                         'density': 'compact',
                         'rank': {'status': 'status', 'value': 'lag_ms', 'order': 'descending', 'rail': True},
                         'cellStyles': [
                             h.bar('lag_ms', 120, 'ms', (0, 'ok'), (40, 'warning'), (85, 'critical')),
                             {'column': 'trend', 'display': 'sparkline'},
                             h.badge('status', Streaming='ok', Warning='warning', Lagging='critical'),
                         ],
                     },
                     options={'recordGaugeMode': 'lcd', **h.SPARKLINE_TABLE},
                     selection_bindings=replica_sel),
            h.widget('pgrepl-topology', 'Primary-to-Standby & WAL Archive Topology', h.fixture_query('paprika_example_pg_topology'), (0, 27, 12, 6),
                     unit='tx/s', plugin='pipeline-topology', kind='records',
                     config=h.FLOW, options={'pipelineStyle': 'flow'},
                     drilldowns=[
                         h.opens('dd-pgrepl-topo-sessions', 'Inspect Connections & Pools', h.BOARD['pg_sessions']),
                         h.opens('dd-pgrepl-topo-disk', 'Inspect Storage & Vacuum', h.BOARD['pg_disk']),
                     ]),
        ],
    )
