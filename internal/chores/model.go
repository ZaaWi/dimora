// Package chores implements interval maintenance tasks and the household
// grocery list. Records belong to a workspace, so the same code serves the
// shared Home scope and a user's Personal scope.
package chores

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"home-keep/internal/httpx"
)

const (
	ScopeHome     = "home"
	ScopePersonal = "personal"

	StatusActive   = "active"
	StatusArchived = "archived"
)

var categories = map[string]bool{"cleaning": true, "maintenance": true, "craft": true, "errand": true}

// NextDue is the due time after completing an interval chore: the interval is
// measured from completion in 24-hour days, as for Botany schedules.
func NextDue(completedAt time.Time, intervalDays int) time.Time {
	return completedAt.Add(time.Duration(intervalDays) * 24 * time.Hour)
}

type TaskInput struct {
	Title        string     `json:"title"`
	Category     string     `json:"category"`
	IntervalDays *int       `json:"interval_days"`
	NextDueAt    *time.Time `json:"next_due_at"`
	Notes        string     `json:"notes"`
	Status       string     `json:"status"`
}

func (t *TaskInput) validate() bool {
	t.Title = strings.TrimSpace(t.Title)
	if t.Status == "" {
		t.Status = StatusActive
	}
	return httpx.ValidText(t.Title, 1, 120) && categories[t.Category] &&
		(t.IntervalDays == nil || (*t.IntervalDays >= 1 && *t.IntervalDays <= 3650)) &&
		(t.NextDueAt == nil || (!t.NextDueAt.IsZero() && t.NextDueAt.Year() >= 1 && t.NextDueAt.Year() <= 9999)) &&
		httpx.ValidText(t.Notes, 0, 4000) && (t.Status == StatusActive || t.Status == StatusArchived)
}

// resolveDue fills in the first due time of a new interval chore.
func (t *TaskInput) resolveDue(now time.Time) {
	if t.NextDueAt == nil && t.IntervalDays != nil {
		next := NextDue(now, *t.IntervalDays)
		t.NextDueAt = &next
	}
}

type Task struct {
	ID              string     `json:"id"`
	Scope           string     `json:"scope"`
	OwnerID         *string    `json:"owner_id"`
	Title           string     `json:"title"`
	Category        string     `json:"category"`
	IntervalDays    *int       `json:"interval_days"`
	LastCompletedAt *time.Time `json:"last_completed_at"`
	NextDueAt       *time.Time `json:"next_due_at"`
	Notes           string     `json:"notes"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
}

type TaskFilter struct {
	Status   string
	Category string
	Overdue  bool
}

// Quantity accepts a JSON string or number so clients can send 2 or "2 L".
type Quantity string

func (q *Quantity) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*q = Quantity(strings.TrimSpace(s))
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	if _, err := strconv.ParseFloat(n.String(), 64); err != nil {
		return err
	}
	*q = Quantity(n.String())
	return nil
}

type GroceryInput struct {
	Name     string   `json:"name"`
	Quantity Quantity `json:"quantity"`
	Category string   `json:"category"`
	Checked  bool     `json:"checked"`
}

func (g *GroceryInput) validate() bool {
	g.Name = strings.TrimSpace(g.Name)
	g.Category = strings.TrimSpace(g.Category)
	if g.Quantity == "" {
		g.Quantity = "1"
	}
	return httpx.ValidText(g.Name, 1, 120) && httpx.ValidText(string(g.Quantity), 1, 40) &&
		httpx.ValidText(g.Category, 0, 40)
}

type GroceryPatch struct {
	Name     *string   `json:"name"`
	Quantity *Quantity `json:"quantity"`
	Category *string   `json:"category"`
	Checked  *bool     `json:"checked"`
}

func (g *GroceryPatch) validate() bool {
	if g.Name == nil && g.Quantity == nil && g.Category == nil && g.Checked == nil {
		return false
	}
	if g.Name != nil {
		name := strings.TrimSpace(*g.Name)
		g.Name = &name
		if !httpx.ValidText(name, 1, 120) {
			return false
		}
	}
	if g.Quantity != nil && !httpx.ValidText(string(*g.Quantity), 1, 40) {
		return false
	}
	if g.Category != nil {
		category := strings.TrimSpace(*g.Category)
		g.Category = &category
		if !httpx.ValidText(category, 0, 40) {
			return false
		}
	}
	return true
}

type GroceryItem struct {
	ID        string    `json:"id"`
	Scope     string    `json:"scope"`
	OwnerID   *string   `json:"owner_id"`
	Name      string    `json:"name"`
	Quantity  string    `json:"quantity"`
	Category  string    `json:"category"`
	Checked   bool      `json:"checked"`
	CreatedAt time.Time `json:"created_at"`
}

// AlertEvent follows the cursor envelope used by the cluster's alert pollers.
type AlertEvent struct {
	ID        string `json:"id"`
	RuleID    string `json:"rule_id"`
	Key       string `json:"key"`
	Domain    string `json:"domain"`
	Category  string `json:"category"`
	RuleName  string `json:"rule_name"`
	Severity  string `json:"severity"`
	Subject   string `json:"subject"`
	Summary   string `json:"summary"`
	Message   string `json:"message"`
	Timestamp int64  `json:"timestamp"`
}
