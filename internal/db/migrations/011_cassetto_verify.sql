ALTER TABLE cassetto_ops_config
    ADD COLUMN IF NOT EXISTS last_verify_at timestamptz,
    ADD COLUMN IF NOT EXISTS last_verify_status text,
    ADD COLUMN IF NOT EXISTS last_verify_summary jsonb;
