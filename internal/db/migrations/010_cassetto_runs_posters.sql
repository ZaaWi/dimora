CREATE TABLE IF NOT EXISTS cassetto_sync_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    trigger text NOT NULL,
    status text NOT NULL,
    items_synced int NOT NULL DEFAULT 0,
    bytes_synced bigint NOT NULL DEFAULT 0,
    error_message text NOT NULL DEFAULT ''
);

DROP INDEX IF EXISTS cassetto_pending_thumbs;
CREATE INDEX cassetto_pending_thumbs ON cassetto_items(id)
    WHERE (mime_type IN ('image/jpeg','image/png','image/gif','image/webp')
        OR (media_kind='video' AND mime_type IN ('video/quicktime','video/mp4','video/webm','video/x-m4v')))
      AND thumb_rel_path='' AND local_rel_path<>'';
