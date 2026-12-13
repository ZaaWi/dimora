CREATE TABLE IF NOT EXISTS cassetto_albums (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    shared_with_home boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, id),
    UNIQUE (workspace_id, name)
);

CREATE TABLE IF NOT EXISTS cassetto_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    album_id uuid,
    original_filename text NOT NULL,
    mime_type text NOT NULL,
    media_kind text NOT NULL CHECK (media_kind IN ('photo','video','document','other')),
    size_bytes bigint NOT NULL CHECK (size_bytes >= 0),
    sha256 text NOT NULL,
    taken_at timestamptz,
    sync_state text NOT NULL DEFAULT 'staged' CHECK (sync_state IN ('staged','syncing','synced','cloud_only','error')),
    cloud_remote_path text NOT NULL DEFAULT '',
    thumb_rel_path text NOT NULL DEFAULT '',
    local_rel_path text NOT NULL DEFAULT '',
    last_accessed_at timestamptz NOT NULL DEFAULT now(),
    last_error text NOT NULL DEFAULT '',
    shared_with_home boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, sha256),
    FOREIGN KEY (workspace_id, album_id) REFERENCES cassetto_albums(workspace_id,id)
        ON DELETE SET NULL (album_id)
);
CREATE INDEX IF NOT EXISTS cassetto_gallery ON cassetto_items(workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS cassetto_queue ON cassetto_items(sync_state, last_accessed_at);

CREATE TABLE IF NOT EXISTS cassetto_ops_config (
    id int PRIMARY KEY CHECK (id = 1),
    cloud_connected boolean NOT NULL DEFAULT false,
    sync_enabled boolean NOT NULL DEFAULT true,
    timezone text NOT NULL DEFAULT 'Africa/Tripoli',
    window_start text NOT NULL DEFAULT '02:15',
    window_end text NOT NULL DEFAULT '07:00',
    bwlimit_kbps int NOT NULL DEFAULT 1500,
    hot_cache_cap_bytes bigint NOT NULL DEFAULT 30064771072,
    encrypted_rclone_conf bytea,
    last_sync_started_at timestamptz,
    last_sync_finished_at timestamptz,
    last_sync_status text NOT NULL DEFAULT 'idle',
    last_sync_error text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO cassetto_ops_config(id) VALUES(1) ON CONFLICT DO NOTHING;

CREATE INDEX IF NOT EXISTS cassetto_pending_thumbs ON cassetto_items(id)
    WHERE mime_type = 'image/jpeg' AND thumb_rel_path = '' AND local_rel_path <> '';
CREATE INDEX IF NOT EXISTS cassetto_pending_sync ON cassetto_items(id)
    WHERE sync_state IN ('staged', 'error', 'syncing');
