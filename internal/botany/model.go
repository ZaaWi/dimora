package botany

import (
	"strings"
	"time"

	"home-keep/internal/httpx"
)

type PlantInput struct {
	Name    string `json:"name"`
	Species string `json:"species"`
	Room    string `json:"room"`
	Notes   string `json:"notes"`
}

func (p *PlantInput) validate() bool {
	p.Name = strings.TrimSpace(p.Name)
	return httpx.ValidText(p.Name, 1, 120) && httpx.ValidText(p.Species, 0, 120) &&
		httpx.ValidText(p.Room, 0, 120) && httpx.ValidText(p.Notes, 0, 4000)
}

type Plant struct {
	ID string `json:"id"`
	PlantInput
	CreatedAt time.Time `json:"created_at"`
}

type ScheduleInput struct {
	Action       string    `json:"action"`
	IntervalDays int       `json:"interval_days"`
	NextDueAt    time.Time `json:"next_due_at"`
}

func (s *ScheduleInput) validate() bool {
	s.Action = strings.TrimSpace(s.Action)
	return httpx.ValidText(s.Action, 1, 120) && s.IntervalDays >= 1 && s.IntervalDays <= 3650 &&
		!s.NextDueAt.IsZero() && s.NextDueAt.Year() >= 1
}

type Schedule struct {
	ID      string `json:"id"`
	PlantID string `json:"plant_id"`
	ScheduleInput
	LastCompletedAt *time.Time `json:"last_completed_at"`
}

// PlantSchedule is a schedule annotated with the plant it belongs to.
type PlantSchedule struct {
	Schedule
	PlantName string `json:"plant_name"`
}

type ObservationInput struct {
	Kind       string     `json:"kind"`
	Notes      string     `json:"notes"`
	ObservedAt *time.Time `json:"observed_at"`
}

func (o *ObservationInput) validate() bool {
	o.Kind = strings.TrimSpace(o.Kind)
	return httpx.ValidText(o.Kind, 1, 120) && httpx.ValidText(o.Notes, 0, 4000) &&
		(o.ObservedAt == nil || (!o.ObservedAt.IsZero() && o.ObservedAt.Year() >= 1))
}

type Observation struct {
	ID         string    `json:"id"`
	PlantID    string    `json:"plant_id"`
	Kind       string    `json:"kind"`
	Notes      string    `json:"notes"`
	ObservedAt time.Time `json:"observed_at"`
}
