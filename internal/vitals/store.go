package vitals

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"home-keep/internal/httpx"
)

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

const checkinColumns = `id, entry_date::text, weight_kg::float8, sleep_hours::float8, water_ml,
	energy_level::int, mood::int, supplements_taken, notes, updated_at`

func scanCheckin(row pgx.Row) (Checkin, error) {
	var c Checkin
	err := row.Scan(&c.ID, &c.EntryDate, &c.WeightKg, &c.SleepHours, &c.WaterML,
		&c.EnergyLevel, &c.Mood, &c.SupplementsTaken, &c.Notes, &c.UpdatedAt)
	return c, err
}

func (s *Store) Checkins(ctx context.Context, ws, from, to string, page httpx.Page) ([]Checkin, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+checkinColumns+` FROM vitals_checkins
		WHERE workspace_id = $1 AND ($2 = '' OR entry_date >= $2::date) AND ($3 = '' OR entry_date <= $3::date)
		ORDER BY entry_date DESC LIMIT $4 OFFSET $5`, ws, from, to, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Checkin, 0), rows, func(row pgx.CollectableRow) (Checkin, error) { return scanCheckin(row) })
}

func (s *Store) Checkin(ctx context.Context, ws, date string) (Checkin, error) {
	return scanCheckin(s.pool.QueryRow(ctx, "SELECT "+checkinColumns+" FROM vitals_checkins WHERE workspace_id = $1 AND entry_date = $2::date", ws, date))
}

// UpsertCheckin writes the single check-in for a day and reports whether it was created.
func (s *Store) UpsertCheckin(ctx context.Context, ws string, in CheckinInput) (Checkin, bool, error) {
	var c Checkin
	var created bool
	err := s.pool.QueryRow(ctx, `INSERT INTO vitals_checkins
		(workspace_id, entry_date, weight_kg, sleep_hours, water_ml, energy_level, mood, supplements_taken, notes)
		VALUES ($1, $2::date, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (workspace_id, entry_date) DO UPDATE SET weight_kg = EXCLUDED.weight_kg,
			sleep_hours = EXCLUDED.sleep_hours, water_ml = EXCLUDED.water_ml, energy_level = EXCLUDED.energy_level,
			mood = EXCLUDED.mood, supplements_taken = EXCLUDED.supplements_taken, notes = EXCLUDED.notes, updated_at = now()
		RETURNING `+checkinColumns+`, (xmax = 0)`, ws, in.EntryDate, in.WeightKg, in.SleepHours, in.WaterML,
		in.EnergyLevel, in.Mood, in.SupplementsTaken, in.Notes).
		Scan(&c.ID, &c.EntryDate, &c.WeightKg, &c.SleepHours, &c.WaterML,
			&c.EnergyLevel, &c.Mood, &c.SupplementsTaken, &c.Notes, &c.UpdatedAt, &created)
	return c, created, err
}

func (s *Store) DeleteCheckin(ctx context.Context, ws, date string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM vitals_checkins WHERE workspace_id = $1 AND entry_date = $2::date", ws, date))
}

const workoutColumns = "id, performed_at, workout_type, title, duration_min, intensity, exercises, notes"

func scanWorkout(row pgx.Row) (Workout, error) {
	var w Workout
	var exercises []byte
	if err := row.Scan(&w.ID, &w.PerformedAt, &w.WorkoutType, &w.Title, &w.DurationMin, &w.Intensity, &exercises, &w.Notes); err != nil {
		return w, err
	}
	w.Exercises = []Exercise{}
	return w, json.Unmarshal(exercises, &w.Exercises)
}

func (s *Store) Workouts(ctx context.Context, ws, kind string, page httpx.Page) ([]Workout, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+workoutColumns+` FROM vitals_workouts
		WHERE workspace_id = $1 AND ($2 = '' OR workout_type = $2)
		ORDER BY performed_at DESC, id LIMIT $3 OFFSET $4`, ws, kind, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Workout, 0), rows, func(row pgx.CollectableRow) (Workout, error) { return scanWorkout(row) })
}

func (s *Store) Workout(ctx context.Context, ws, id string) (Workout, error) {
	return scanWorkout(s.pool.QueryRow(ctx, "SELECT "+workoutColumns+" FROM vitals_workouts WHERE workspace_id = $1 AND id = $2", ws, id))
}

func (s *Store) CreateWorkout(ctx context.Context, ws string, in WorkoutInput) (Workout, error) {
	exercises, err := json.Marshal(in.Exercises)
	if err != nil {
		return Workout{}, err
	}
	return scanWorkout(s.pool.QueryRow(ctx, `INSERT INTO vitals_workouts
		(workspace_id, performed_at, workout_type, title, duration_min, intensity, exercises, notes)
		VALUES ($1, COALESCE($2, now()), $3, $4, $5, $6, $7::jsonb, $8) RETURNING `+workoutColumns,
		ws, in.PerformedAt, in.WorkoutType, in.Title, in.DurationMin, in.Intensity, string(exercises), in.Notes))
}

func (s *Store) UpdateWorkout(ctx context.Context, ws, id string, in WorkoutInput) (Workout, error) {
	exercises, err := json.Marshal(in.Exercises)
	if err != nil {
		return Workout{}, err
	}
	return scanWorkout(s.pool.QueryRow(ctx, `UPDATE vitals_workouts SET performed_at = COALESCE($3, performed_at),
		workout_type = $4, title = $5, duration_min = $6, intensity = $7, exercises = $8::jsonb, notes = $9
		WHERE workspace_id = $1 AND id = $2 RETURNING `+workoutColumns,
		ws, id, in.PerformedAt, in.WorkoutType, in.Title, in.DurationMin, in.Intensity, string(exercises), in.Notes))
}

func (s *Store) DeleteWorkout(ctx context.Context, ws, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM vitals_workouts WHERE workspace_id = $1 AND id = $2", ws, id))
}

func round(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := math.Round(*v*100) / 100
	return &r
}

// Summary aggregates the last `days` calendar days (UTC), today included.
func (s *Store) Summary(ctx context.Context, ws string, days int, today time.Time) (Summary, error) {
	to := today.UTC().Truncate(24 * time.Hour)
	from := to.AddDate(0, 0, -(days - 1))
	sum := Summary{Days: days, From: from.Format(dateLayout), To: to.Format(dateLayout)}
	err := s.pool.QueryRow(ctx, `SELECT count(*)::int, avg(sleep_hours)::float8, avg(water_ml)::float8,
			avg(energy_level)::float8, avg(mood)::float8, count(*) FILTER (WHERE supplements_taken)::int
		FROM vitals_checkins WHERE workspace_id = $1 AND entry_date BETWEEN $2::date AND $3::date`,
		ws, sum.From, sum.To).Scan(&sum.CheckinsCount, &sum.AvgSleepHours, &sum.AvgWaterML, &sum.AvgEnergy, &sum.AvgMood, &sum.SupplementsDays)
	if err != nil {
		return sum, err
	}
	err = s.pool.QueryRow(ctx, `SELECT
		(SELECT weight_kg::float8 FROM vitals_checkins WHERE workspace_id = $1 AND weight_kg IS NOT NULL
			AND entry_date BETWEEN $2::date AND $3::date ORDER BY entry_date ASC LIMIT 1),
		(SELECT weight_kg::float8 FROM vitals_checkins WHERE workspace_id = $1 AND weight_kg IS NOT NULL
			AND entry_date BETWEEN $2::date AND $3::date ORDER BY entry_date DESC LIMIT 1)`,
		ws, sum.From, sum.To).Scan(&sum.WeightStartKg, &sum.WeightEndKg)
	if err != nil {
		return sum, err
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*)::int, COALESCE(sum(duration_min), 0)::int FROM vitals_workouts
		WHERE workspace_id = $1 AND performed_at >= $2::timestamptz AND performed_at < $3::timestamptz`,
		ws, from, to.AddDate(0, 0, 1)).Scan(&sum.WorkoutsCount, &sum.WorkoutMinutes)
	if err != nil {
		return sum, err
	}
	Finish(&sum)
	return sum, nil
}

// Finish derives the weight delta and rounds averages for presentation.
func Finish(sum *Summary) {
	if sum.WeightStartKg != nil && sum.WeightEndKg != nil {
		delta := *sum.WeightEndKg - *sum.WeightStartKg
		sum.WeightDeltaKg = &delta
	}
	sum.AvgSleepHours, sum.AvgWaterML, sum.AvgEnergy, sum.AvgMood =
		round(sum.AvgSleepHours), round(sum.AvgWaterML), round(sum.AvgEnergy), round(sum.AvgMood)
	sum.WeightStartKg, sum.WeightEndKg, sum.WeightDeltaKg = round(sum.WeightStartKg), round(sum.WeightEndKg), round(sum.WeightDeltaKg)
}
