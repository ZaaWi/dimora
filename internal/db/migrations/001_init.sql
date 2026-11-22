CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    username text NOT NULL UNIQUE CHECK (username ~ '^[a-z0-9_]{3,32}$'),
    password_hash bytea NOT NULL
);

CREATE TABLE workspaces (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL,
    owner_id uuid UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    CHECK ((kind = 'home' AND owner_id IS NULL) OR (kind = 'personal' AND owner_id IS NOT NULL))
);

CREATE UNIQUE INDEX workspaces_single_home ON workspaces (kind) WHERE kind = 'home';
INSERT INTO workspaces (id, kind) VALUES ('00000000-0000-0000-0000-000000000001', 'home');

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

CREATE TABLE botany_plants (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    species text NOT NULL DEFAULT '' CHECK (char_length(species) <= 120),
    room text NOT NULL DEFAULT '' CHECK (char_length(room) <= 120),
    notes text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 4000),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, id)
);

CREATE INDEX botany_plants_list ON botany_plants (workspace_id, created_at DESC, id);

CREATE TABLE botany_schedules (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    plant_id uuid NOT NULL,
    action text NOT NULL CHECK (char_length(action) BETWEEN 1 AND 120),
    interval_days integer NOT NULL CHECK (interval_days BETWEEN 1 AND 3650),
    next_due_at timestamptz NOT NULL,
    last_completed_at timestamptz,
    FOREIGN KEY (workspace_id, plant_id) REFERENCES botany_plants (workspace_id, id) ON DELETE CASCADE
);

CREATE INDEX botany_schedules_plant_due ON botany_schedules (workspace_id, plant_id, next_due_at, id);

CREATE TABLE botany_observations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    plant_id uuid NOT NULL,
    kind text NOT NULL CHECK (char_length(kind) BETWEEN 1 AND 120),
    notes text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 4000),
    observed_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, plant_id) REFERENCES botany_plants (workspace_id, id) ON DELETE CASCADE
);

CREATE INDEX botany_observations_plant_time ON botany_observations (workspace_id, plant_id, observed_at DESC, id);

CREATE TABLE inventory_locations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    kind text NOT NULL CHECK (kind IN ('room', 'shelf', 'cabinet', 'container', 'bin')),
    parent_id uuid,
    -- Two possible parent kinds for a container, supplied and checked by the store.
    parent_kind text,
    CHECK (
        (kind = 'room' AND parent_id IS NULL AND parent_kind IS NULL) OR
        (kind IN ('shelf', 'cabinet') AND parent_id IS NOT NULL AND parent_kind IS NOT NULL AND parent_kind = 'room') OR
        (kind IN ('container', 'bin') AND parent_id IS NOT NULL AND parent_kind IS NOT NULL AND parent_kind IN ('shelf', 'cabinet'))
    ),
    UNIQUE (workspace_id, id),
    UNIQUE (workspace_id, id, kind),
    FOREIGN KEY (workspace_id, parent_id, parent_kind) REFERENCES inventory_locations (workspace_id, id, kind)
);

CREATE INDEX inventory_locations_list ON inventory_locations (workspace_id, name, id);
CREATE INDEX inventory_locations_parent ON inventory_locations (workspace_id, parent_id);

CREATE TABLE inventory_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    location_id uuid NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 4000),
    quantity integer NOT NULL CHECK (quantity >= 0),
    low_stock_threshold integer CHECK (low_stock_threshold >= 0),
    tags text[] NOT NULL DEFAULT '{}' CHECK (cardinality(tags) <= 20),
    search_document tsvector GENERATED ALWAYS AS
        (to_tsvector('simple'::regconfig, name || ' ' || description)) STORED,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, location_id) REFERENCES inventory_locations (workspace_id, id)
);

CREATE INDEX inventory_items_list ON inventory_items (workspace_id, name, id);
CREATE INDEX inventory_items_location ON inventory_items (workspace_id, location_id);
CREATE INDEX inventory_items_search ON inventory_items USING gin (search_document);
CREATE INDEX inventory_items_tags ON inventory_items USING gin (tags);
CREATE INDEX inventory_items_low_stock ON inventory_items (workspace_id, name, id)
    WHERE quantity <= low_stock_threshold;
