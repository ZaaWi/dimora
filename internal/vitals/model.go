// Package vitals implements private daily check-ins, workouts and summaries.
// Every route requires a Personal session; the shared Home workspace has no access.
package vitals

import (
	"strings"
	"time"

	"home-keep/internal/httpx"
)

const dateLayout = "2006-01-02"

var (
	workoutTypes = map[string]bool{"strength": true, "cardio": true, "mobility": true, "sport": true, "walk": true}
	intensities  = map[string]bool{"light": true, "moderate": true, "hard": true}
)

func validDate(s string) bool {
	d, err := time.Parse(dateLayout, s)
	return err == nil && d.Year() >= 2000 && d.Year() <= 2100
}

type CheckinInput struct {
	EntryDate        string   `json:"entry_date"`
	WeightKg         *float64 `json:"weight_kg"`
	SleepHours       *float64 `json:"sleep_hours"`
	WaterML          *int     `json:"water_ml"`
	EnergyLevel      *int     `json:"energy_level"`
	Mood             *int     `json:"mood"`
	SupplementsTaken bool     `json:"supplements_taken"`
	Notes            string   `json:"notes"`
}

func inRange(v *float64, min, max float64) bool { return v == nil || (*v >= min && *v <= max) }
func inInts(v *int, min, max int) bool          { return v == nil || (*v >= min && *v <= max) }

func (c *CheckinInput) validate() bool {
	return validDate(c.EntryDate) && inRange(c.WeightKg, 20, 500) && inRange(c.SleepHours, 0, 24) &&
		inInts(c.WaterML, 0, 20000) && inInts(c.EnergyLevel, 1, 5) && inInts(c.Mood, 1, 5) &&
		httpx.ValidText(c.Notes, 0, 4000)
}

type Checkin struct {
	CheckinInput
	ID        string    `json:"id"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Exercise struct {
	Name       string   `json:"name"`
	Sets       *int     `json:"sets,omitempty"`
	Reps       *int     `json:"reps,omitempty"`
	WeightKg   *float64 `json:"weight_kg,omitempty"`
	DistanceKm *float64 `json:"distance_km,omitempty"`
}

type WorkoutInput struct {
	PerformedAt *time.Time `json:"performed_at"`
	WorkoutType string     `json:"workout_type"`
	Title       string     `json:"title"`
	DurationMin int        `json:"duration_min"`
	Intensity   string     `json:"intensity"`
	Exercises   []Exercise `json:"exercises"`
	Notes       string     `json:"notes"`
}

func (w *WorkoutInput) validate() bool {
	w.Title = strings.TrimSpace(w.Title)
	if w.Exercises == nil {
		w.Exercises = []Exercise{}
	}
	if !workoutTypes[w.WorkoutType] || !intensities[w.Intensity] || !httpx.ValidText(w.Title, 1, 120) ||
		w.DurationMin < 1 || w.DurationMin > 1440 || !httpx.ValidText(w.Notes, 0, 4000) || len(w.Exercises) > 50 ||
		(w.PerformedAt != nil && (w.PerformedAt.IsZero() || w.PerformedAt.Year() < 2000 || w.PerformedAt.Year() > 2100)) {
		return false
	}
	for i := range w.Exercises {
		e := &w.Exercises[i]
		e.Name = strings.TrimSpace(e.Name)
		if !httpx.ValidText(e.Name, 1, 120) || !inInts(e.Sets, 0, 1000) || !inInts(e.Reps, 0, 10000) ||
			!inRange(e.WeightKg, 0, 2000) || !inRange(e.DistanceKm, 0, 10000) {
			return false
		}
	}
	return true
}

type Workout struct {
	ID          string     `json:"id"`
	PerformedAt time.Time  `json:"performed_at"`
	WorkoutType string     `json:"workout_type"`
	Title       string     `json:"title"`
	DurationMin int        `json:"duration_min"`
	Intensity   string     `json:"intensity"`
	Exercises   []Exercise `json:"exercises"`
	Notes       string     `json:"notes"`
}

type Summary struct {
	Days            int      `json:"days"`
	From            string   `json:"from"`
	To              string   `json:"to"`
	CheckinsCount   int      `json:"checkins_count"`
	AvgSleepHours   *float64 `json:"avg_sleep_hours"`
	AvgWaterML      *float64 `json:"avg_water_ml"`
	AvgEnergy       *float64 `json:"avg_energy"`
	AvgMood         *float64 `json:"avg_mood"`
	SupplementsDays int      `json:"supplements_days"`
	WeightStartKg   *float64 `json:"weight_start_kg"`
	WeightEndKg     *float64 `json:"weight_end_kg"`
	WeightDeltaKg   *float64 `json:"weight_delta_kg"`
	WorkoutsCount   int      `json:"workouts_count"`
	WorkoutMinutes  int      `json:"workout_minutes"`
}
