\set ON_ERROR_STOP on
BEGIN;
CREATE ROLE anon;
CREATE ROLE authenticated;
CREATE ROLE paprika_shorted_reader;
CREATE TABLE public."enrichment-jobs" (status text, created_at timestamptz, started_at timestamptz, payload text);
ALTER TABLE public."enrichment-jobs" ENABLE ROW LEVEL SECURITY;
INSERT INTO public."enrichment-jobs" VALUES ('queued', now(), NULL, 'private'), ('completed', now(), now(), 'private');
\ir enrichment_queue.sql

DO $$
BEGIN
    IF has_schema_privilege('anon', 'paprika_shorted_ops', 'USAGE')
       OR has_schema_privilege('authenticated', 'paprika_shorted_ops', 'USAGE')
       OR has_schema_privilege('paprika_shorted_reader', 'paprika_shorted_ops', 'CREATE')
       OR has_any_column_privilege('paprika_shorted_reader', 'public."enrichment-jobs"', 'SELECT')
    THEN RAISE EXCEPTION 'raw queue or schema access was granted';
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
END $$;
ROLLBACK;
