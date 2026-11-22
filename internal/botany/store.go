package botany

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

const plantFields = "id, name, species, room, notes, created_at"

func scanPlant(row pgx.Row) (Plant, error) {
	var p Plant
	err := row.Scan(&p.ID, &p.Name, &p.Species, &p.Room, &p.Notes, &p.CreatedAt)
	return p, err
}

func (s *Store) Plants(ctx context.Context, ws string, page httpx.Page) ([]Plant, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+plantFields+` FROM botany_plants
		WHERE workspace_id = $1 ORDER BY created_at DESC, id LIMIT $2 OFFSET $3`, ws, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Plant, 0), rows, func(row pgx.CollectableRow) (Plant, error) { return scanPlant(row) })
}

func (s *Store) Plant(ctx context.Context, ws, id string) (Plant, error) {
	return scanPlant(s.pool.QueryRow(ctx, "SELECT "+plantFields+" FROM botany_plants WHERE workspace_id = $1 AND id = $2", ws, id))
}

func (s *Store) CreatePlant(ctx context.Context, ws string, input PlantInput) (Plant, error) {
	return scanPlant(s.pool.QueryRow(ctx, `INSERT INTO botany_plants (workspace_id, name, species, room, notes)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+plantFields, ws, input.Name, input.Species, input.Room, input.Notes))
}

func (s *Store) UpdatePlant(ctx context.Context, ws, id string, input PlantInput) (Plant, error) {
	return scanPlant(s.pool.QueryRow(ctx, `UPDATE botany_plants SET name = $3, species = $4, room = $5, notes = $6
		WHERE workspace_id = $1 AND id = $2 RETURNING `+plantFields, ws, id, input.Name, input.Species, input.Room, input.Notes))
}

func (s *Store) DeletePlant(ctx context.Context, ws, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM botany_plants WHERE workspace_id = $1 AND id = $2", ws, id))
}

const scheduleFields = "id, plant_id, action, interval_days, next_due_at, last_completed_at"

func scanSchedule(row pgx.Row) (Schedule, error) {
	var s Schedule
	err := row.Scan(&s.ID, &s.PlantID, &s.Action, &s.IntervalDays, &s.NextDueAt, &s.LastCompletedAt)
	return s, err
}

func (s *Store) Schedules(ctx context.Context, ws, plant string, page httpx.Page) ([]Schedule, error) {
	if err := s.checkPlant(ctx, ws, plant); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+scheduleFields+` FROM botany_schedules
		WHERE workspace_id = $1 AND plant_id = $2 ORDER BY next_due_at, id LIMIT $3 OFFSET $4`,
		ws, plant, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Schedule, 0), rows, func(row pgx.CollectableRow) (Schedule, error) { return scanSchedule(row) })
}

func (s *Store) AllSchedules(ctx context.Context, ws string, dueBefore *time.Time, page httpx.Page) ([]PlantSchedule, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.plant_id, s.action, s.interval_days, s.next_due_at, s.last_completed_at, p.name
		FROM botany_schedules s JOIN botany_plants p ON p.workspace_id = s.workspace_id AND p.id = s.plant_id
		WHERE s.workspace_id = $1 AND ($2::timestamptz IS NULL OR s.next_due_at <= $2)
		ORDER BY s.next_due_at, s.id LIMIT $3 OFFSET $4`, ws, dueBefore, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]PlantSchedule, 0), rows, func(row pgx.CollectableRow) (PlantSchedule, error) {
		var p PlantSchedule
		err := row.Scan(&p.ID, &p.PlantID, &p.Action, &p.IntervalDays, &p.NextDueAt, &p.LastCompletedAt, &p.PlantName)
		return p, err
	})
}

func (s *Store) Schedule(ctx context.Context, ws, plant, id string) (Schedule, error) {
	return scanSchedule(s.pool.QueryRow(ctx, "SELECT "+scheduleFields+` FROM botany_schedules
		WHERE workspace_id = $1 AND plant_id = $2 AND id = $3`, ws, plant, id))
}

func (s *Store) CreateSchedule(ctx context.Context, ws, plant string, input ScheduleInput) (Schedule, error) {
	return scanSchedule(s.pool.QueryRow(ctx, `INSERT INTO botany_schedules (workspace_id, plant_id, action, interval_days, next_due_at)
		SELECT workspace_id, id, $3, $4, $5 FROM botany_plants WHERE workspace_id = $1 AND id = $2
		RETURNING `+scheduleFields, ws, plant, input.Action, input.IntervalDays, input.NextDueAt))
}

func (s *Store) UpdateSchedule(ctx context.Context, ws, plant, id string, input ScheduleInput) (Schedule, error) {
	return scanSchedule(s.pool.QueryRow(ctx, `UPDATE botany_schedules SET action = $4, interval_days = $5, next_due_at = $6
		WHERE workspace_id = $1 AND plant_id = $2 AND id = $3 RETURNING `+scheduleFields,
		ws, plant, id, input.Action, input.IntervalDays, input.NextDueAt))
}

func (s *Store) CompleteSchedule(ctx context.Context, ws, plant, id string) (Schedule, error) {
	return scanSchedule(s.pool.QueryRow(ctx, `WITH completion AS (
		UPDATE botany_schedules SET last_completed_at = now(), next_due_at = now() + interval_days * interval '24 hours'
		WHERE workspace_id = $1 AND plant_id = $2 AND id = $3 RETURNING *
	), observation AS (
		INSERT INTO botany_observations (workspace_id, plant_id, kind, observed_at)
		SELECT workspace_id, plant_id, action, last_completed_at FROM completion
	)
	SELECT `+scheduleFields+" FROM completion", ws, plant, id))
}

func (s *Store) DeleteSchedule(ctx context.Context, ws, plant, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM botany_schedules WHERE workspace_id = $1 AND plant_id = $2 AND id = $3", ws, plant, id))
}

const observationFields = "id, plant_id, kind, notes, observed_at"

func scanObservation(row pgx.Row) (Observation, error) {
	var o Observation
	err := row.Scan(&o.ID, &o.PlantID, &o.Kind, &o.Notes, &o.ObservedAt)
	return o, err
}

func (s *Store) Observations(ctx context.Context, ws, plant string, page httpx.Page) ([]Observation, error) {
	if err := s.checkPlant(ctx, ws, plant); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+observationFields+` FROM botany_observations
		WHERE workspace_id = $1 AND plant_id = $2 ORDER BY observed_at DESC, id LIMIT $3 OFFSET $4`,
		ws, plant, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Observation, 0), rows, func(row pgx.CollectableRow) (Observation, error) { return scanObservation(row) })
}

func (s *Store) Observation(ctx context.Context, ws, plant, id string) (Observation, error) {
	return scanObservation(s.pool.QueryRow(ctx, "SELECT "+observationFields+` FROM botany_observations
		WHERE workspace_id = $1 AND plant_id = $2 AND id = $3`, ws, plant, id))
}

func (s *Store) CreateObservation(ctx context.Context, ws, plant string, input ObservationInput) (Observation, error) {
	return scanObservation(s.pool.QueryRow(ctx, `INSERT INTO botany_observations (workspace_id, plant_id, kind, notes, observed_at)
		SELECT workspace_id, id, $3, $4, COALESCE($5, now()) FROM botany_plants WHERE workspace_id = $1 AND id = $2
		RETURNING `+observationFields, ws, plant, input.Kind, input.Notes, input.ObservedAt))
}

func (s *Store) UpdateObservation(ctx context.Context, ws, plant, id string, input ObservationInput) (Observation, error) {
	return scanObservation(s.pool.QueryRow(ctx, `UPDATE botany_observations SET kind = $4, notes = $5, observed_at = COALESCE($6, observed_at)
		WHERE workspace_id = $1 AND plant_id = $2 AND id = $3 RETURNING `+observationFields,
		ws, plant, id, input.Kind, input.Notes, input.ObservedAt))
}

func (s *Store) DeleteObservation(ctx context.Context, ws, plant, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM botany_observations WHERE workspace_id = $1 AND plant_id = $2 AND id = $3", ws, plant, id))
}

func (s *Store) checkPlant(ctx context.Context, ws, id string) error {
	var found int
	return s.pool.QueryRow(ctx, "SELECT 1 FROM botany_plants WHERE workspace_id = $1 AND id = $2", ws, id).Scan(&found)
}
