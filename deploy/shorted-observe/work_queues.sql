-- Current outstanding work. The existing enrichment rollup owns its queue semantics.
CREATE VIEW paprika_shorted_ops.work_queues WITH (security_barrier = true) AS
SELECT 'Enrichment'::text AS queue, state, jobs, oldest_since
FROM paprika_shorted_ops.enrichment_queue
UNION ALL
SELECT 'Backtest'::text, s.state, count(r.status),
       min(CASE WHEN s.state = 'queued' THEN r.requested_at ELSE r.started_at END)
FROM (VALUES ('queued'), ('running')) AS s(state)
LEFT JOIN public.strategy_backtest_requests AS r ON r.status = s.state
GROUP BY s.state;
REVOKE ALL ON paprika_shorted_ops.work_queues FROM PUBLIC, anon, authenticated;
GRANT SELECT ON paprika_shorted_ops.work_queues TO paprika_shorted_reader;
