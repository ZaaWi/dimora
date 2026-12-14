ALTER TABLE sessions
    ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN client_ip text NOT NULL DEFAULT '',
    ADD COLUMN user_agent text NOT NULL DEFAULT '',
    ADD COLUMN last_seen_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN created_at timestamptz;

-- Earlier sessions have no recorded creation time.
ALTER TABLE sessions ALTER COLUMN created_at SET DEFAULT now();
CREATE UNIQUE INDEX sessions_id ON sessions (id);
