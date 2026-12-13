-- Existing large tables should receive this online index before deploying the
-- matching model migration. Run once after confirming the index is absent.
SET SESSION lock_wait_timeout = 10;
ALTER TABLE nginx_parse_failure_samples
    ADD INDEX idx_nginx_parse_failure_source_created (source_id, created_at),
    ALGORITHM=INPLACE, LOCK=NONE;
