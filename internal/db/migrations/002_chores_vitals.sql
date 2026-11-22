-- Chores: Home or Personal depending on the owning workspace.
CREATE TABLE chores_tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    category text NOT NULL CHECK (category IN ('cleaning', 'maintenance', 'craft', 'errand')),
    interval_days integer CHECK (interval_days BETWEEN 1 AND 3650),
    last_completed_at timestamptz,
    next_due_at timestamptz,
    notes text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 4000),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, id)
);

CREATE INDEX chores_tasks_list ON chores_tasks (workspace_id, status, next_due_at NULLS LAST, id);
CREATE INDEX chores_tasks_overdue ON chores_tasks (next_due_at, id)
    WHERE status = 'active' AND interval_days IS NOT NULL;

CREATE TABLE chores_completions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    task_id uuid NOT NULL,
    completed_at timestamptz NOT NULL,
    FOREIGN KEY (workspace_id, task_id) REFERENCES chores_tasks (workspace_id, id) ON DELETE CASCADE
);

CREATE INDEX chores_completions_task ON chores_completions (workspace_id, task_id, completed_at DESC);

CREATE TABLE chores_grocery (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    quantity text NOT NULL DEFAULT '1' CHECK (char_length(quantity) <= 40),
    category text NOT NULL DEFAULT '' CHECK (char_length(category) <= 40),
    checked boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX chores_grocery_list ON chores_grocery (workspace_id, checked, created_at, id);

-- Vitals: always written to a Personal workspace; the HTTP layer rejects Home requests.
CREATE TABLE vitals_checkins (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    entry_date date NOT NULL,
    weight_kg numeric(5, 2) CHECK (weight_kg > 0),
    sleep_hours numeric(4, 1) CHECK (sleep_hours BETWEEN 0 AND 24),
    water_ml integer CHECK (water_ml BETWEEN 0 AND 20000),
    energy_level smallint CHECK (energy_level BETWEEN 1 AND 5),
    mood smallint CHECK (mood BETWEEN 1 AND 5),
    supplements_taken boolean NOT NULL DEFAULT false,
    notes text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 4000),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, entry_date)
);

CREATE TABLE vitals_workouts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    performed_at timestamptz NOT NULL DEFAULT now(),
    workout_type text NOT NULL CHECK (workout_type IN ('strength', 'cardio', 'mobility', 'sport', 'walk')),
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    duration_min integer NOT NULL CHECK (duration_min BETWEEN 1 AND 1440),
    intensity text NOT NULL CHECK (intensity IN ('light', 'moderate', 'hard')),
    exercises jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(exercises) = 'array'),
    notes text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 4000)
);

CREATE INDEX vitals_workouts_list ON vitals_workouts (workspace_id, performed_at DESC, id);
