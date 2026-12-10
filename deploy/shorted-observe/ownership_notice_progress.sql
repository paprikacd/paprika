-- The source has one row per notice. A retry moves its last attempt forward.
CREATE VIEW paprika_shorted_ops.ownership_notice_progress WITH (security_barrier = true) AS
SELECT CASE outcome
           WHEN 'parsed' THEN 'Parsed'
           WHEN 'fetch_error' THEN 'Fetch failed'
           WHEN 'unavailable' THEN 'Unavailable'
           ELSE 'Other results'
       END AS result,
       count(*) AS notices,
       max(attempted_at) AS latest_attempt
FROM public.substantial_holder_notice_attempts
WHERE attempted_at BETWEEN now() - interval '24 hours' AND now()
GROUP BY 1;
REVOKE ALL ON paprika_shorted_ops.ownership_notice_progress FROM PUBLIC, anon, authenticated;
GRANT SELECT ON paprika_shorted_ops.ownership_notice_progress TO paprika_shorted_reader;
