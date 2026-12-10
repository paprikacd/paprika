-- Production Shorted integration. Only backlog counts and oldest work timestamps leave the database.
CREATE SCHEMA paprika_shorted_ops;
REVOKE ALL ON SCHEMA paprika_shorted_ops FROM PUBLIC, anon, authenticated;
CREATE VIEW paprika_shorted_ops.enrichment_queue WITH (security_barrier = true) AS
SELECT state.name AS state, count(j.status)::bigint AS jobs,
       min(CASE WHEN state.name = 'queued' THEN j.created_at ELSE j.started_at END) AS oldest_since
FROM (VALUES ('queued'), ('processing')) AS state(name)
LEFT JOIN public."enrichment-jobs" AS j ON j.status = state.name
GROUP BY state.name;
REVOKE ALL ON paprika_shorted_ops.enrichment_queue FROM PUBLIC, anon, authenticated;
GRANT USAGE ON SCHEMA paprika_shorted_ops TO paprika_shorted_reader;
GRANT SELECT ON paprika_shorted_ops.enrichment_queue TO paprika_shorted_reader;
