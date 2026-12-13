DROP INDEX IF EXISTS cassetto_pending_thumbs;
CREATE INDEX cassetto_pending_thumbs ON cassetto_items(id)
    WHERE mime_type IN ('image/jpeg','image/png','image/gif','image/webp')
      AND thumb_rel_path = '' AND local_rel_path <> '';
