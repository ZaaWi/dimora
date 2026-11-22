package chores

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"home-keep/internal/httpx"
)

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Every query joins the owning workspace so records report their scope and owner.
const taskColumns = `t.id, w.kind, w.owner_id::text, t.title, t.category, t.interval_days,
	t.last_completed_at, t.next_due_at, t.notes, t.status, t.created_at`

func taskQuery(source, where string) string {
	return "SELECT " + taskColumns + " FROM " + source + " t JOIN workspaces w ON w.id = t.workspace_id " + where
}

func scanTask(row pgx.Row) (Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.Scope, &t.OwnerID, &t.Title, &t.Category, &t.IntervalDays,
		&t.LastCompletedAt, &t.NextDueAt, &t.Notes, &t.Status, &t.CreatedAt)
	return t, err
}

func collectTasks(rows pgx.Rows, err error) ([]Task, error) {
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Task, 0), rows, func(row pgx.CollectableRow) (Task, error) { return scanTask(row) })
}

func (s *Store) Tasks(ctx context.Context, ws string, f TaskFilter, page httpx.Page) ([]Task, error) {
	return collectTasks(s.pool.Query(ctx, taskQuery("chores_tasks", `WHERE t.workspace_id = $1
		AND ($2 = '' OR t.status = $2) AND ($3 = '' OR t.category = $3)
		AND (NOT $4::boolean OR (t.interval_days IS NOT NULL AND t.next_due_at <= now()))
		ORDER BY t.next_due_at NULLS LAST, t.created_at, t.id LIMIT $5 OFFSET $6`),
		ws, f.Status, f.Category, f.Overdue, page.Limit, page.Offset))
}

func (s *Store) Task(ctx context.Context, ws, id string) (Task, error) {
	return scanTask(s.pool.QueryRow(ctx, taskQuery("chores_tasks", "WHERE t.workspace_id = $1 AND t.id = $2"), ws, id))
}

func (s *Store) CreateTask(ctx context.Context, ws string, in TaskInput) (Task, error) {
	return scanTask(s.pool.QueryRow(ctx, `WITH t AS (
		INSERT INTO chores_tasks (workspace_id, title, category, interval_days, next_due_at, notes, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *
	) `+taskQuery("t", ""), ws, in.Title, in.Category, in.IntervalDays, in.NextDueAt, in.Notes, in.Status))
}

func (s *Store) UpdateTask(ctx context.Context, ws, id string, in TaskInput) (Task, error) {
	return scanTask(s.pool.QueryRow(ctx, `WITH t AS (
		UPDATE chores_tasks SET title = $3, category = $4, interval_days = $5,
			next_due_at = COALESCE($6, next_due_at), notes = $7, status = $8
		WHERE workspace_id = $1 AND id = $2 RETURNING *
	) `+taskQuery("t", ""), ws, id, in.Title, in.Category, in.IntervalDays, in.NextDueAt, in.Notes, in.Status))
}

func (s *Store) DeleteTask(ctx context.Context, ws, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM chores_tasks WHERE workspace_id = $1 AND id = $2", ws, id))
}

// CompleteTask records the completion and moves the task to its next state in one transaction.
func (s *Store) CompleteTask(ctx context.Context, ws, id string, at time.Time, next *time.Time) (Task, error) {
	var task Task
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		task, err = scanTask(tx.QueryRow(ctx, `WITH t AS (
			UPDATE chores_tasks SET last_completed_at = $3, next_due_at = $4,
				status = CASE WHEN $4::timestamptz IS NULL THEN 'archived' ELSE status END
			WHERE workspace_id = $1 AND id = $2 AND status = 'active' RETURNING *
		) `+taskQuery("t", ""), ws, id, at, next))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO chores_completions (workspace_id, task_id, completed_at) VALUES ($1, $2, $3)", ws, id, at)
		return err
	})
	return task, err
}

// OverdueTasks lists active interval chores that became due at or after since.
func (s *Store) OverdueTasks(ctx context.Context, ws string, since, now time.Time, limit int) ([]Task, error) {
	return collectTasks(s.pool.Query(ctx, taskQuery("chores_tasks", `WHERE t.workspace_id = $1
		AND t.status = 'active' AND t.interval_days IS NOT NULL
		AND t.next_due_at <= $3 AND t.next_due_at >= $2
		ORDER BY t.next_due_at, t.id LIMIT $4`), ws, since, now, limit))
}

const groceryColumns = `g.id, w.kind, w.owner_id::text, g.name, g.quantity, g.category, g.checked, g.created_at`

func groceryQuery(source, where string) string {
	return "SELECT " + groceryColumns + " FROM " + source + " g JOIN workspaces w ON w.id = g.workspace_id " + where
}

func scanGrocery(row pgx.Row) (GroceryItem, error) {
	var g GroceryItem
	err := row.Scan(&g.ID, &g.Scope, &g.OwnerID, &g.Name, &g.Quantity, &g.Category, &g.Checked, &g.CreatedAt)
	return g, err
}

func (s *Store) Grocery(ctx context.Context, ws string, page httpx.Page) ([]GroceryItem, error) {
	rows, err := s.pool.Query(ctx, groceryQuery("chores_grocery", `WHERE g.workspace_id = $1
		ORDER BY g.checked, g.created_at, g.id LIMIT $2 OFFSET $3`), ws, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]GroceryItem, 0), rows, func(row pgx.CollectableRow) (GroceryItem, error) { return scanGrocery(row) })
}

func (s *Store) CreateGrocery(ctx context.Context, ws string, in GroceryInput) (GroceryItem, error) {
	return scanGrocery(s.pool.QueryRow(ctx, `WITH g AS (
		INSERT INTO chores_grocery (workspace_id, name, quantity, category, checked)
		VALUES ($1, $2, $3, $4, $5) RETURNING *
	) `+groceryQuery("g", ""), ws, in.Name, string(in.Quantity), in.Category, in.Checked))
}

func (s *Store) PatchGrocery(ctx context.Context, ws, id string, p GroceryPatch) (GroceryItem, error) {
	var quantity *string
	if p.Quantity != nil {
		q := string(*p.Quantity)
		quantity = &q
	}
	return scanGrocery(s.pool.QueryRow(ctx, `WITH g AS (
		UPDATE chores_grocery SET name = COALESCE($3, name), quantity = COALESCE($4, quantity),
			category = COALESCE($5, category), checked = COALESCE($6, checked)
		WHERE workspace_id = $1 AND id = $2 RETURNING *
	) `+groceryQuery("g", ""), ws, id, p.Name, quantity, p.Category, p.Checked))
}

func (s *Store) DeleteGrocery(ctx context.Context, ws, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM chores_grocery WHERE workspace_id = $1 AND id = $2", ws, id))
}

func (s *Store) ClearChecked(ctx context.Context, ws string) (int64, error) {
	tag, err := s.pool.Exec(ctx, "DELETE FROM chores_grocery WHERE workspace_id = $1 AND checked", ws)
	return tag.RowsAffected(), err
}
