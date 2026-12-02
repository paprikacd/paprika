\set ON_ERROR_STOP on
BEGIN;
CREATE ROLE anon;
CREATE ROLE authenticated;
CREATE ROLE paprika_shorted_reader;
CREATE TABLE public."enrichment-jobs" (status text, created_at timestamptz, started_at timestamptz, payload text);
ALTER TABLE public."enrichment-jobs" ENABLE ROW LEVEL SECURITY;
INSERT INTO public."enrichment-jobs" VALUES ('queued', now(), NULL, 'private'), ('completed', now(), now(), 'private');
CREATE TABLE public.substantial_holder_notice_attempts (
    announcement_url text PRIMARY KEY, outcome text, attempted_at timestamptz, detail text
);
INSERT INTO public.substantial_holder_notice_attempts VALUES
    ('a', 'no_holder', now() - interval '4 hours', 'private'),
    ('b', 'parsed', now() - interval '24 hours', 'private'),
    ('c', 'unavailable', now(), 'private'),
    ('d', 'fetch_error', now() - interval '1 hour', 'private'),
    ('e', 'unexpected private detail', now(), 'private'),
    ('old', 'parsed', now() - interval '24 hours 1 second', 'private'),
    ('future', 'parsed', now() + interval '1 second', 'private');
UPDATE public.substantial_holder_notice_attempts SET outcome = 'parsed', attempted_at = now() WHERE announcement_url = 'a';
CREATE TABLE public.strategy_backtest_requests (
    status text, requested_at timestamptz, started_at timestamptz, requested_by text, error text
);
ALTER TABLE public.strategy_backtest_requests ENABLE ROW LEVEL SECURITY;
INSERT INTO public.strategy_backtest_requests VALUES
    ('queued', now() - interval '2 hours', NULL, 'private', NULL),
    ('queued', now() - interval '1 hour', NULL, 'private', NULL),
    ('running', now() - interval '3 hours', now() - interval '30 minutes', 'private', NULL),
    ('failed', now() - interval '1 day', now() - interval '23 hours', 'private', 'private detail'),
    ('done', now() - interval '3 days', now() - interval '2 days', 'private', NULL);
\ir enrichment_queue.sql
\ir work_queues.sql
\ir ownership_notice_progress.sql

DO $$
BEGIN
    IF has_schema_privilege('anon', 'paprika_shorted_ops', 'USAGE')
       OR has_schema_privilege('authenticated', 'paprika_shorted_ops', 'USAGE')
       OR has_schema_privilege('paprika_shorted_reader', 'paprika_shorted_ops', 'CREATE')
       OR has_any_column_privilege('paprika_shorted_reader', 'public."enrichment-jobs"', 'SELECT')
       OR has_any_column_privilege('paprika_shorted_reader', 'public.substantial_holder_notice_attempts', 'SELECT')
       OR has_any_column_privilege('paprika_shorted_reader', 'public.strategy_backtest_requests', 'SELECT')
       OR has_table_privilege('anon', 'paprika_shorted_ops.work_queues', 'SELECT')
       OR has_table_privilege('authenticated', 'paprika_shorted_ops.work_queues', 'SELECT')
       OR has_table_privilege('anon', 'paprika_shorted_ops.ownership_notice_progress', 'SELECT')
       OR has_table_privilege('authenticated', 'paprika_shorted_ops.ownership_notice_progress', 'SELECT')
    THEN RAISE EXCEPTION 'raw source or schema access was granted';
    END IF;
END $$;

SET LOCAL ROLE paprika_shorted_reader;
DO $$
BEGIN
    IF (SELECT array_agg(jobs ORDER BY state) FROM paprika_shorted_ops.enrichment_queue)
       IS DISTINCT FROM ARRAY[0, 1]::bigint[] THEN RAISE EXCEPTION 'aggregate counts do not match fixture';
    END IF;
    IF EXISTS (SELECT FROM paprika_shorted_ops.enrichment_queue WHERE jobs = 0 AND oldest_since IS NOT NULL)
    THEN RAISE EXCEPTION 'empty bucket has an oldest timestamp';
    END IF;
    IF (SELECT count(*) FROM paprika_shorted_ops.work_queues) <> 4
       OR NOT EXISTS (SELECT FROM paprika_shorted_ops.work_queues WHERE queue = 'Backtest'
           AND state = 'queued' AND jobs = 2 AND oldest_since = now() - interval '2 hours')
       OR NOT EXISTS (SELECT FROM paprika_shorted_ops.work_queues WHERE queue = 'Backtest'
           AND state = 'running' AND jobs = 1 AND oldest_since = now() - interval '30 minutes')
       OR EXISTS ((SELECT state, jobs, oldest_since FROM paprika_shorted_ops.enrichment_queue)
           EXCEPT (SELECT state, jobs, oldest_since FROM paprika_shorted_ops.work_queues WHERE queue = 'Enrichment'))
    THEN RAISE EXCEPTION 'queue counts or wait/start clocks are incorrect'; END IF;
    IF (SELECT jsonb_object_agg(result, notices) FROM paprika_shorted_ops.ownership_notice_progress)
       IS DISTINCT FROM '{"Parsed":2,"Other results":1,"Unavailable":1,"Fetch failed":1}'::jsonb
       OR (SELECT latest_attempt FROM paprika_shorted_ops.ownership_notice_progress WHERE result = 'Parsed')
          IS DISTINCT FROM now()
    THEN RAISE EXCEPTION 'ownership window, result buckets or most recent attempt is incorrect';
    END IF;
END $$;
RESET ROLE;
DELETE FROM public.substantial_holder_notice_attempts;
DELETE FROM public.strategy_backtest_requests;
SET LOCAL ROLE paprika_shorted_reader;
DO $$ BEGIN
    IF (SELECT count(*) FROM paprika_shorted_ops.work_queues WHERE queue = 'Backtest' AND jobs = 0 AND oldest_since IS NULL) <> 2
    THEN RAISE EXCEPTION 'idle backtest queues must remain visible'; END IF;
    IF EXISTS (SELECT FROM paprika_shorted_ops.ownership_notice_progress)
    THEN RAISE EXCEPTION 'empty notice window reported an outcome';
    END IF;
END $$;
ROLLBACK;
