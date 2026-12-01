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
\ir enrichment_queue.sql
\ir ownership_notice_progress.sql

DO $$
BEGIN
    IF has_schema_privilege('anon', 'paprika_shorted_ops', 'USAGE')
       OR has_schema_privilege('authenticated', 'paprika_shorted_ops', 'USAGE')
       OR has_schema_privilege('paprika_shorted_reader', 'paprika_shorted_ops', 'CREATE')
       OR has_any_column_privilege('paprika_shorted_reader', 'public."enrichment-jobs"', 'SELECT')
       OR has_any_column_privilege('paprika_shorted_reader', 'public.substantial_holder_notice_attempts', 'SELECT')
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
    IF (SELECT jsonb_object_agg(result, notices) FROM paprika_shorted_ops.ownership_notice_progress)
       IS DISTINCT FROM '{"Parsed":2,"Other results":1,"Unavailable":1,"Fetch failed":1}'::jsonb
       OR (SELECT latest_attempt FROM paprika_shorted_ops.ownership_notice_progress WHERE result = 'Parsed')
          IS DISTINCT FROM now()
    THEN RAISE EXCEPTION 'ownership window, result buckets or most recent attempt is incorrect';
    END IF;
END $$;
RESET ROLE;
DELETE FROM public.substantial_holder_notice_attempts;
SET LOCAL ROLE paprika_shorted_reader;
DO $$ BEGIN
    IF EXISTS (SELECT FROM paprika_shorted_ops.ownership_notice_progress)
    THEN RAISE EXCEPTION 'empty notice window reported an outcome';
    END IF;
END $$;
ROLLBACK;
