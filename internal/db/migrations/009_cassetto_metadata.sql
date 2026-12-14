ALTER TABLE cassetto_items
    ADD COLUMN note text NOT NULL DEFAULT '' CHECK (char_length(note) <= 1000),
    ADD COLUMN tags text[] NOT NULL DEFAULT '{}';

CREATE INDEX cassetto_tags ON cassetto_items USING GIN (tags);
CREATE INDEX cassetto_pages ON cassetto_items (workspace_id, created_at DESC, id DESC);
