package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/chores"
	"home-keep/internal/httpx"
	"home-keep/internal/inventory"
	"home-keep/internal/vitals"
)

func fakeID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func scopeOf(ws string) (string, *string) {
	if ws == auth.HomeWorkspaceID {
		return chores.ScopeHome, nil
	}
	return chores.ScopePersonal, &ws
}

// choreFake keeps chores per workspace, as the PostgreSQL store does.
type choreFake struct {
	next    int
	tasks   map[string][]chores.Task
	grocery map[string][]chores.GroceryItem
}

func newChoreFake() *choreFake {
	return &choreFake{tasks: map[string][]chores.Task{}, grocery: map[string][]chores.GroceryItem{}}
}

func (f *choreFake) id() string { f.next++; return fakeID(f.next) }

func (f *choreFake) Tasks(_ context.Context, ws string, filter chores.TaskFilter, _ httpx.Page) ([]chores.Task, error) {
	out := []chores.Task{}
	for _, t := range f.tasks[ws] {
		if filter.Status == "" || t.Status == filter.Status {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *choreFake) find(ws, id string) (*chores.Task, error) {
	for i := range f.tasks[ws] {
		if f.tasks[ws][i].ID == id {
			return &f.tasks[ws][i], nil
		}
	}
	return nil, pgx.ErrNoRows
}

func (f *choreFake) Task(_ context.Context, ws, id string) (chores.Task, error) {
	t, err := f.find(ws, id)
	if err != nil {
		return chores.Task{}, err
	}
	return *t, nil
}

func (f *choreFake) CreateTask(_ context.Context, ws string, in chores.TaskInput) (chores.Task, error) {
	scope, owner := scopeOf(ws)
	t := chores.Task{ID: f.id(), Scope: scope, OwnerID: owner, Title: in.Title, Category: in.Category,
		IntervalDays: in.IntervalDays, NextDueAt: in.NextDueAt, Notes: in.Notes, Status: in.Status}
	f.tasks[ws] = append(f.tasks[ws], t)
	return t, nil
}

func (f *choreFake) UpdateTask(_ context.Context, ws, id string, in chores.TaskInput) (chores.Task, error) {
	t, err := f.find(ws, id)
	if err != nil {
		return chores.Task{}, err
	}
	t.Title = in.Title
	return *t, nil
}

func (f *choreFake) DeleteTask(_ context.Context, ws, id string) error {
	for i, t := range f.tasks[ws] {
		if t.ID == id {
			f.tasks[ws] = append(f.tasks[ws][:i], f.tasks[ws][i+1:]...)
			return nil
		}
	}
	return pgx.ErrNoRows
}

func (f *choreFake) CompleteTask(_ context.Context, ws, id string, at time.Time, next *time.Time) (chores.Task, error) {
	t, err := f.find(ws, id)
	if err != nil || t.Status != chores.StatusActive {
		return chores.Task{}, pgx.ErrNoRows
	}
	t.LastCompletedAt, t.NextDueAt = &at, next
	if next == nil {
		t.Status = chores.StatusArchived
	}
	return *t, nil
}

func (f *choreFake) OverdueTasks(_ context.Context, ws string, since, now time.Time, limit int) ([]chores.Task, error) {
	out := []chores.Task{}
	for _, t := range f.tasks[ws] {
		if t.Status == chores.StatusActive && t.IntervalDays != nil && t.NextDueAt != nil &&
			!t.NextDueAt.After(now) && !t.NextDueAt.Before(since) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NextDueAt.Before(*out[j].NextDueAt) })
	return out, nil
}

func (f *choreFake) Grocery(_ context.Context, ws string, _ httpx.Page) ([]chores.GroceryItem, error) {
	return append([]chores.GroceryItem{}, f.grocery[ws]...), nil
}

func (f *choreFake) CreateGrocery(_ context.Context, ws string, in chores.GroceryInput) (chores.GroceryItem, error) {
	scope, owner := scopeOf(ws)
	g := chores.GroceryItem{ID: f.id(), Scope: scope, OwnerID: owner, Name: in.Name, Quantity: string(in.Quantity),
		Category: in.Category, Checked: in.Checked}
	f.grocery[ws] = append(f.grocery[ws], g)
	return g, nil
}

func (f *choreFake) PatchGrocery(_ context.Context, ws, id string, p chores.GroceryPatch) (chores.GroceryItem, error) {
	for i := range f.grocery[ws] {
		if g := &f.grocery[ws][i]; g.ID == id {
			if p.Checked != nil {
				g.Checked = *p.Checked
			}
			if p.Name != nil {
				g.Name = *p.Name
			}
			return *g, nil
		}
	}
	return chores.GroceryItem{}, pgx.ErrNoRows
}

func (f *choreFake) DeleteGrocery(_ context.Context, ws, id string) error {
	for i, g := range f.grocery[ws] {
		if g.ID == id {
			f.grocery[ws] = append(f.grocery[ws][:i], f.grocery[ws][i+1:]...)
			return nil
		}
	}
	return pgx.ErrNoRows
}

func (f *choreFake) ClearChecked(_ context.Context, ws string) (int64, error) {
	kept, removed := []chores.GroceryItem{}, int64(0)
	for _, g := range f.grocery[ws] {
		if g.Checked {
			removed++
		} else {
			kept = append(kept, g)
		}
	}
	f.grocery[ws] = kept
	return removed, nil
}

// vitalFake records the workspace of every call and stores check-ins by day.
type vitalFake struct {
	checkins map[string]map[string]vitals.Checkin
	calls    []string
}

func (f *vitalFake) Checkins(_ context.Context, ws, _, _ string, _ httpx.Page) ([]vitals.Checkin, error) {
	f.calls = append(f.calls, ws)
	out := []vitals.Checkin{}
	for _, c := range f.checkins[ws] {
		out = append(out, c)
	}
	return out, nil
}

func (f *vitalFake) Checkin(_ context.Context, ws, date string) (vitals.Checkin, error) {
	if c, ok := f.checkins[ws][date]; ok {
		return c, nil
	}
	return vitals.Checkin{}, pgx.ErrNoRows
}

func (f *vitalFake) UpsertCheckin(_ context.Context, ws string, in vitals.CheckinInput) (vitals.Checkin, bool, error) {
	f.calls = append(f.calls, ws)
	if f.checkins[ws] == nil {
		f.checkins[ws] = map[string]vitals.Checkin{}
	}
	_, existed := f.checkins[ws][in.EntryDate]
	c := vitals.Checkin{CheckinInput: in, ID: fakeID(1)}
	f.checkins[ws][in.EntryDate] = c
	return c, !existed, nil
}

func (f *vitalFake) DeleteCheckin(context.Context, string, string) error { return nil }
func (f *vitalFake) Workouts(context.Context, string, string, httpx.Page) ([]vitals.Workout, error) {
	return []vitals.Workout{}, nil
}
func (f *vitalFake) Workout(context.Context, string, string) (vitals.Workout, error) {
	return vitals.Workout{}, pgx.ErrNoRows
}
func (f *vitalFake) CreateWorkout(_ context.Context, _ string, in vitals.WorkoutInput) (vitals.Workout, error) {
	return vitals.Workout{ID: fakeID(2), Title: in.Title, WorkoutType: in.WorkoutType, Exercises: in.Exercises}, nil
}
func (f *vitalFake) UpdateWorkout(context.Context, string, string, vitals.WorkoutInput) (vitals.Workout, error) {
	return vitals.Workout{}, pgx.ErrNoRows
}
func (f *vitalFake) DeleteWorkout(context.Context, string, string) error { return nil }
func (f *vitalFake) Summary(_ context.Context, _ string, days int, _ time.Time) (vitals.Summary, error) {
	return vitals.Summary{Days: days}, nil
}

type phase2 struct {
	router      http.Handler
	chores      *choreFake
	vitals      *vitalFake
	now         time.Time
	alice, bob  string
	aliceWSName string
}

func newPhase2(t *testing.T) *phase2 {
	t.Helper()
	p := &phase2{chores: newChoreFake(), vitals: &vitalFake{checkins: map[string]map[string]vitals.Checkin{}},
		now: time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)}
	sessions := sessionFake{workspaces: make(map[[32]byte]auth.Workspace)}
	issue := func(workspace string) string {
		raw := sha256.Sum256([]byte(workspace))
		sessions.workspaces[sha256.Sum256(raw[:])] = auth.Workspace{ID: workspace, Kind: auth.Personal, UserID: workspace, Username: "user"}
		return base64.RawURLEncoding.EncodeToString(raw[:])
	}
	p.alice, p.bob = issue(testAliceID), issue(testBobID)
	clock := func() time.Time { return p.now }
	p.router = New(Options{Policy: familyFixture{}, PublicOrigin: "http://home-keep.pi", PublicHost: "home-keep.pi",
		AlertHosts: []string{"home-keep.home-keep.svc.cluster.local:8080"}},
		auth.NewHandler(sessions, true), botany.NewHandler(nil, nil), inventory.NewHandler(nil),
		chores.NewHandler(p.chores).WithClock(clock), vitals.NewHandler(p.vitals).WithClock(clock))
	return p
}

func (p *phase2) call(method, path, token, workspace, body string, want int) []byte {
	return p.callHost("home-keep.pi", method, path, token, workspace, body, want)
}

func (p *phase2) callHost(host, method, path, token, workspace, body string, want int) []byte {
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if workspace != "" {
		r.Header.Set("X-Workspace", workspace)
	}
	w := httptest.NewRecorder()
	p.router.ServeHTTP(w, r)
	if w.Code != want {
		panic(fmt.Sprintf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body, want))
	}
	return w.Body.Bytes()
}

func TestChoreIntervalResetAndScopeIsolation(t *testing.T) {
	p := newPhase2(t)
	const tasks = "/api/v1/chores/tasks"
	var home chores.Task
	if err := json.Unmarshal(p.call("POST", tasks, "", "", `{"title":" Descale kettle ","category":"cleaning","interval_days":30}`, 201), &home); err != nil {
		t.Fatal(err)
	}
	if home.Scope != "home" || home.OwnerID != nil || home.Title != "Descale kettle" ||
		home.NextDueAt == nil || !home.NextDueAt.Equal(p.now.AddDate(0, 0, 30)) {
		t.Fatalf("unexpected new home chore: %+v", home)
	}

	// Completing eight days later restarts the 30 day interval from completion.
	p.now = p.now.AddDate(0, 0, 8)
	var done chores.Task
	if err := json.Unmarshal(p.call("POST", tasks+"/"+home.ID+"/complete", "", "", "", 200), &done); err != nil {
		t.Fatal(err)
	}
	if done.LastCompletedAt == nil || !done.LastCompletedAt.Equal(p.now) || !done.NextDueAt.Equal(p.now.AddDate(0, 0, 30)) || done.Status != "active" {
		t.Fatalf("interval completion did not reset next_due_at: %+v", done)
	}

	// A one-off chore completes into the archive with no next due time.
	var once chores.Task
	_ = json.Unmarshal(p.call("POST", tasks, "", "", `{"title":"Call plumber","category":"errand"}`, 201), &once)
	if once.NextDueAt != nil {
		t.Fatalf("one-off chore got a due time: %+v", once)
	}
	_ = json.Unmarshal(p.call("POST", tasks+"/"+once.ID+"/complete", "", "", "", 200), &once)
	if once.Status != "archived" || once.NextDueAt != nil || once.LastCompletedAt == nil {
		t.Fatalf("one-off completion: %+v", once)
	}
	p.call("POST", tasks+"/"+once.ID+"/complete", "", "", "", 404)

	// Personal chores are invisible to Home and to other users, and vice versa.
	var mine chores.Task
	_ = json.Unmarshal(p.call("POST", tasks, p.alice, "", `{"title":"Sharpen knives","category":"maintenance","interval_days":90}`, 201), &mine)
	if mine.Scope != "personal" || mine.OwnerID == nil || *mine.OwnerID != testAliceID {
		t.Fatalf("personal chore scope/owner wrong: %+v", mine)
	}
	p.call("GET", tasks+"/"+mine.ID, "", "", "", 404)
	p.call("GET", tasks+"/"+mine.ID, p.bob, "", "", 404)
	p.call("GET", tasks+"/"+mine.ID, p.alice, "", "", 200)
	p.call("GET", tasks+"/"+home.ID, p.alice, "", "", 404)
	p.call("GET", tasks+"/"+home.ID, p.alice, "home", "", 200)
	p.call("POST", tasks+"/"+mine.ID+"/complete", p.bob, "", "", 404)
	p.call("DELETE", tasks+"/"+mine.ID, "", "", "", 404)

	for _, body := range []string{
		`{"title":"x","category":"hobby"}`, `{"title":"","category":"craft"}`,
		`{"title":"x","category":"craft","interval_days":0}`, `{"title":"x","category":"craft","status":"gone"}`,
		`{"title":"x","category":"craft","owner_id":"someone"}`,
	} {
		p.call("POST", tasks, "", "", body, 400)
	}
}

func TestGroceryScopesAndClearChecked(t *testing.T) {
	p := newPhase2(t)
	const grocery = "/api/v1/chores/grocery"
	var milk, eggs chores.GroceryItem
	_ = json.Unmarshal(p.call("POST", grocery, "", "", `{"name":"Milk","quantity":2,"category":"dairy"}`, 201), &milk)
	_ = json.Unmarshal(p.call("POST", grocery, "", "", `{"name":"Eggs","quantity":"1 dozen"}`, 201), &eggs)
	if milk.Quantity != "2" || eggs.Quantity != "1 dozen" || milk.Scope != "home" {
		t.Fatalf("unexpected items %+v %+v", milk, eggs)
	}
	p.call("POST", grocery, p.alice, "", `{"name":"Oat drink"}`, 201)

	p.call("PATCH", grocery+"/"+milk.ID, "", "", `{"checked":true}`, 200)
	p.call("PATCH", grocery+"/"+milk.ID, p.alice, "", `{"checked":true}`, 404)
	p.call("PATCH", grocery+"/"+milk.ID, "", "", `{}`, 400)
	p.call("PATCH", grocery+"/"+milk.ID, "", "", `{"name":""}`, 400)
	p.call("POST", grocery+"/clear-checked", p.alice, "", "", 200)
	if got := string(p.call("POST", grocery+"/clear-checked", "", "", "", 200)); !strings.Contains(got, `"deleted":1`) {
		t.Fatalf("clear-checked: %s", got)
	}
	var left []chores.GroceryItem
	_ = json.Unmarshal(p.call("GET", grocery, "", "", "", 200), &left)
	if len(left) != 1 || left[0].Name != "Eggs" {
		t.Fatalf("home list after clearing: %+v", left)
	}
	var personal []chores.GroceryItem
	_ = json.Unmarshal(p.call("GET", grocery, p.alice, "", "", 200), &personal)
	if len(personal) != 1 || personal[0].Name != "Oat drink" || personal[0].Scope != "personal" {
		t.Fatalf("personal list: %+v", personal)
	}
	p.call("DELETE", grocery+"/"+eggs.ID, p.alice, "", "", 404)
	p.call("DELETE", grocery+"/"+eggs.ID, "", "", "", 204)
}

func TestAlertsExposeOnlyOverdueHomeIntervalChores(t *testing.T) {
	p := newPhase2(t)
	const tasks = "/api/v1/chores/tasks"
	due := p.now.Add(-48 * time.Hour).Format(time.RFC3339)
	future := p.now.Add(48 * time.Hour).Format(time.RFC3339)
	p.call("POST", tasks, "", "", `{"title":"Clean oven","category":"cleaning","interval_days":14,"next_due_at":"`+due+`"}`, 201)
	p.call("POST", tasks, "", "", `{"title":"Water filter","category":"maintenance","interval_days":60,"next_due_at":"`+future+`"}`, 201)
	p.call("POST", tasks, "", "", `{"title":"One-off overdue","category":"errand","next_due_at":"`+due+`"}`, 201)
	p.call("POST", tasks, p.alice, "", `{"title":"Private overdue","category":"craft","interval_days":7,"next_due_at":"`+due+`"}`, 201)

	var feed struct {
		Alerts []chores.AlertEvent `json:"alerts"`
		Cursor struct {
			Timestamp int64    `json:"timestamp"`
			IDs       []string `json:"ids"`
		} `json:"cursor"`
	}
	body := p.call("GET", "/api/alerts?since=0", "", "", "", 200)
	if err := json.Unmarshal(body, &feed); err != nil || len(feed.Alerts) != 1 || feed.Alerts[0].Subject != "Clean oven" ||
		feed.Alerts[0].Domain != "chores" || feed.Cursor.Timestamp != feed.Alerts[0].Timestamp ||
		len(feed.Cursor.IDs) != 1 || strings.Contains(string(body), "Private") {
		t.Fatalf("unexpected alert feed: %s (%v)", body, err)
	}
	// The same alert is still reported at its own cursor second but not after it.
	body = p.call("GET", fmt.Sprintf("/api/alerts?since=%d", feed.Cursor.Timestamp+1), "", "", "", 200)
	if !strings.Contains(string(body), `"alerts":[]`) {
		t.Fatalf("alert replayed after cursor: %s", body)
	}
	p.call("GET", "/api/alerts?since=-1", "", "", "", 400)

	// In-cluster pollers use the Service host; other hosts remain rejected.
	p.callHost("home-keep.home-keep.svc.cluster.local:8080", "GET", "/api/alerts", "", "", "", 200)
	p.callHost("home-keep.home-keep.svc.cluster.local:8080", "GET", tasks, "", "", "", 421)
	p.callHost("evil.test", "GET", "/api/alerts", "", "", "", 421)
}

func TestVitalsRequirePersonalSession(t *testing.T) {
	p := newPhase2(t)
	const checkins = "/api/v1/vitals/checkins"
	for _, path := range []string{checkins, "/api/v1/vitals/workouts", "/api/v1/vitals/summary?days=30"} {
		p.call("GET", path, "", "", "", 401)
		p.call("GET", path, p.alice, "home", "", 401)
	}
	p.call("POST", checkins, "", "", `{"entry_date":"2026-11-22","mood":3}`, 401)
	p.call("POST", "/api/v1/vitals/workouts", "", "", `{"workout_type":"walk","title":"Walk","duration_min":30,"intensity":"light"}`, 401)
	p.call("GET", checkins, "forged-token", "", "", 401)
	if len(p.vitals.calls) != 0 {
		t.Fatalf("unauthenticated requests reached the store: %v", p.vitals.calls)
	}

	p.call("GET", checkins, p.alice, "", "", 200)
	p.call("POST", checkins, p.alice, "", `{"entry_date":"2026-11-22","weight_kg":81.5,"sleep_hours":7.5,"water_ml":2400,"energy_level":4,"mood":5,"supplements_taken":true}`, 201)
	p.call("POST", checkins, p.alice, "", `{"entry_date":"2026-11-22","mood":2}`, 200)
	p.call("POST", checkins, p.alice, "", `{"mood":3}`, 200) // defaults to today, which already has a check-in
	if got := p.vitals.checkins[testAliceID]["2026-11-22"]; got.Mood == nil || *got.Mood != 3 || len(p.vitals.checkins[testBobID]) != 0 {
		t.Fatal("check-ins were not kept in the owner's workspace")
	}
	p.call("GET", checkins, p.bob, "", "", 200)
	p.call("GET", checkins+"/2026-11-22", p.bob, "", "", 404)
	p.call("GET", checkins+"/2026-11-22", p.alice, "", "", 200)
	p.call("PUT", checkins+"/2026-11-22", p.alice, "", `{"entry_date":"2026-11-21"}`, 400)

	for _, body := range []string{
		`{"entry_date":"22-11-2026"}`, `{"mood":6}`, `{"energy_level":0}`, `{"weight_kg":5}`, `{"sleep_hours":25}`,
		`{"water_ml":-1}`, `{"notes":"ok","unknown":1}`,
	} {
		p.call("POST", checkins, p.alice, "", body, 400)
	}

	const workouts = "/api/v1/vitals/workouts"
	p.call("POST", workouts, p.alice, "", `{"workout_type":"strength","title":"Push day","duration_min":55,"intensity":"hard","exercises":[{"name":"Bench","sets":4,"reps":8,"weight_kg":60},{"name":"Run","distance_km":2.5}]}`, 201)
	for _, body := range []string{
		`{"workout_type":"yoga","title":"x","duration_min":5,"intensity":"light"}`,
		`{"workout_type":"walk","title":"x","duration_min":0,"intensity":"light"}`,
		`{"workout_type":"walk","title":"x","duration_min":5,"intensity":"extreme"}`,
		`{"workout_type":"walk","title":"x","duration_min":5,"intensity":"light","exercises":[{"name":""}]}`,
	} {
		p.call("POST", workouts, p.alice, "", body, 400)
	}
	p.call("GET", "/api/v1/vitals/summary?days=7", p.alice, "", "", 200)
	p.call("GET", "/api/v1/vitals/summary?days=0", p.alice, "", "", 400)
	p.call("GET", "/api/v1/vitals/summary?days=366", p.alice, "", "", 400)
}
