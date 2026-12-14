package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/chores"
	"home-keep/internal/db"
	"home-keep/internal/governance"
	"home-keep/internal/inventory"
	"home-keep/internal/vitals"
)

func TestPostgreSQLAPI(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is unset")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool := migrationTestPool(t, ctx, dsn)

	for range 2 {
		if err := db.Migrate(ctx, pool, nil); err != nil {
			t.Fatalf("apply embedded migrations: %v", err)
		}
	}
	var migrations int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&migrations); err != nil || migrations < 1 {
		t.Fatalf("missing migration ledger rows: %d, %v", migrations, err)
	}

	accounts, err := auth.NewStore(pool, "a session key just for integration tests")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO network_rules(label,kind,cidr) VALUES ('test','cidr','192.0.2.0/24')"); err != nil {
		t.Fatal(err)
	}
	router := New(Options{Policy: &governance.Cache{DB: pool}, PublicHost: "home-keep.pi", PublicOrigin: "http://home-keep.pi", CheckReady: pool.Ping},
		auth.NewHandler(accounts, true).PublicRegistration(true), botany.NewHandler(botany.NewStore(pool), nil),
		inventory.NewHandler(inventory.NewStore(pool)), chores.NewHandler(chores.NewStore(pool)),
		vitals.NewHandler(vitals.NewStore(pool)))

	call := func(method, path, token, body string, want int) []byte {
		t.Helper()
		res := apiRequest(router, method, path, token, body)
		if res.Code != want {
			t.Fatalf("%s %s got %d %s, want %d", method, path, res.Code, res.Body, want)
		}
		return res.Body.Bytes()
	}
	id := func(response []byte) string {
		t.Helper()
		var entity struct{ ID string }
		if err := json.Unmarshal(response, &entity); err != nil || entity.ID == "" {
			t.Fatalf("missing entity id: %s (%v)", response, err)
		}
		return entity.ID
	}
	var session auth.Session
	const credentials = `{"username":"gardener","password":"a test password"}`
	res := apiRequest(router, "POST", "/api/v1/auth/register", "", credentials)
	if res.Code != 201 || len(res.Result().Cookies()) != 1 || strings.Contains(res.Body.String(), "token") {
		t.Fatal("missing or exposed session")
	}
	session.Token = res.Result().Cookies()[0].Value
	call("POST", "/api/v1/auth/login", "", credentials, 200)

	const plants = "/api/v1/botany/plants"
	plant := plants + "/" + id(call("POST", plants, session.Token, `{"name":"Monstera","room":"Living room"}`, 201))
	call("GET", plant, "", "", 404)
	schedules := plant + "/schedules"
	schedule := schedules + "/" + id(call("POST", schedules, session.Token,
		`{"action":"watering","interval_days":7,"next_due_at":"2026-12-01T12:00:00Z"}`, 201))
	call("PUT", schedule, session.Token, `{"action":"watering","interval_days":5,"next_due_at":"2026-12-01T12:00:00Z"}`, 200)
	call("POST", schedule+"/complete", session.Token, "", 200)
	observations := plant + "/observations"
	log := call("GET", observations, session.Token, "", 200)
	if !strings.Contains(string(log), "watering") {
		t.Fatalf("completion missing from observations: %s", log)
	}
	observation := observations + "/" + id(call("POST", observations, session.Token, `{"kind":"growth","notes":"New leaf"}`, 201))
	call("PUT", observation, session.Token, `{"kind":"growth","notes":"Two new leaves"}`, 200)
	call("DELETE", observation, session.Token, "", 204)

	const locations = "/api/v1/inventory/locations"
	room := id(call("POST", locations, "", `{"kind":"room","name":"Garage"}`, 201))
	shelf := id(call("POST", locations, "", fmt.Sprintf(`{"kind":"shelf","name":"Shelf","parent_id":%q}`, room), 201))
	call("POST", locations, "", fmt.Sprintf(`{"kind":"bin","name":"Invalid","parent_id":%q}`, room), 400)
	call("POST", locations, session.Token, fmt.Sprintf(`{"kind":"shelf","name":"Cross-workspace","parent_id":%q}`, room), 404)
	bin := id(call("POST", locations, "", fmt.Sprintf(`{"kind":"bin","name":"Tool bin","parent_id":%q}`, shelf), 201))
	call("PUT", locations+"/"+bin, "", fmt.Sprintf(`{"kind":"bin","name":"Tool bin B","parent_id":%q}`, shelf), 200)

	const items = "/api/v1/inventory/items"
	itemBody := fmt.Sprintf(`{"name":"Machine bolts","location_id":%q,"quantity":3,"low_stock_threshold":2,"tags":["tools"]}`, bin)
	call("POST", items, session.Token, itemBody, 404)
	item := items + "/" + id(call("POST", items, "", itemBody, 201))
	call("PUT", item, "", itemBody, 200)
	call("GET", item, session.Token, "", 404)
	call("PATCH", item+"/quantity", "", `{"delta":-2}`, 200)
	call("PATCH", item+"/quantity", "", `{"delta":-2}`, 400)
	found := call("GET", items+"?q=bolts&tag=tools&low_stock=true&location_id="+bin, "", "", 200)
	if !strings.Contains(string(found), "Machine bolts") || !strings.Contains(string(found), `"quantity":1`) {
		t.Fatalf("low-stock search omitted adjusted item: %s", found)
	}
	call("DELETE", locations+"/"+shelf, "", "", 409)
	call("DELETE", locations+"/"+bin, "", "", 409)
	call("DELETE", item, "", "", 204)
	call("DELETE", locations+"/"+bin, "", "", 204)
	call("DELETE", plant, session.Token, "", 204)
	call("GET", "/api/v1/botany/schedules?due_before=2027-01-01T00:00:00Z", "", "", 200)

	// Chores: interval completion, scope isolation, grocery list and the alert feed.
	const tasks = "/api/v1/chores/tasks"
	overdue := time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339)
	homeTask := tasks + "/" + id(call("POST", tasks, "", fmt.Sprintf(`{"title":"Descale kettle","category":"cleaning","interval_days":30,"next_due_at":%q}`, overdue), 201))
	myTask := tasks + "/" + id(call("POST", tasks, session.Token, `{"title":"Sharpen knives","category":"maintenance","interval_days":90,"notes":"whetstone"}`, 201))
	call("GET", homeTask, session.Token, "", 404)
	call("GET", myTask, "", "", 404)
	call("PUT", homeTask, "", `{"title":"Descale kettle monthly","category":"cleaning","interval_days":30}`, 200)
	if feed := call("GET", "/api/alerts?since=0", "", "", 200); !strings.Contains(string(feed), "Descale kettle monthly") || strings.Contains(string(feed), "Sharpen") {
		t.Fatalf("alert feed should list only the overdue Home chore: %s", feed)
	}
	completed := call("POST", homeTask+"/complete", "", "", 200)
	var task chores.Task
	if err := json.Unmarshal(completed, &task); err != nil || task.LastCompletedAt == nil || task.NextDueAt == nil ||
		task.NextDueAt.Sub(*task.LastCompletedAt) != 30*24*time.Hour || task.Scope != "home" {
		t.Fatalf("interval completion in PostgreSQL: %s (%v)", completed, err)
	}
	if feed := call("GET", "/api/alerts?since=0", "", "", 200); strings.Contains(string(feed), "Descale") {
		t.Fatalf("completed chore is still alerting: %s", feed)
	}
	once := tasks + "/" + id(call("POST", tasks, "", `{"title":"Call plumber","category":"errand"}`, 201))
	call("POST", once+"/complete", "", "", 200)
	call("POST", once+"/complete", "", "", 404)
	if archived := call("GET", tasks+"?status=archived", "", "", 200); !strings.Contains(string(archived), "Call plumber") {
		t.Fatalf("one-off chore was not archived: %s", archived)
	}
	call("GET", tasks+"?category=bogus", "", "", 400)
	call("DELETE", myTask, session.Token, "", 204)

	const grocery = "/api/v1/chores/grocery"
	milk := grocery + "/" + id(call("POST", grocery, "", `{"name":"Milk","quantity":2}`, 201))
	call("POST", grocery, session.Token, `{"name":"Oat drink","category":"dairy"}`, 201)
	call("PATCH", milk, session.Token, `{"checked":true}`, 404)
	call("PATCH", milk, "", `{"checked":true}`, 200)
	if cleared := call("POST", grocery+"/clear-checked", "", "", 200); !strings.Contains(string(cleared), `"deleted":1`) {
		t.Fatalf("clear-checked removed the wrong rows: %s", cleared)
	}
	if mine := call("GET", grocery, session.Token, "", 200); !strings.Contains(string(mine), "Oat drink") {
		t.Fatalf("personal grocery list: %s", mine)
	}
	call("DELETE", milk, "", "", 404)

	// Vitals: Personal only, one check-in per day, summary and JSONB exercises.
	const checkins = "/api/v1/vitals/checkins"
	call("GET", checkins, "", "", 401)
	call("POST", checkins, "", `{"entry_date":"2026-11-20","mood":3}`, 401)
	call("POST", checkins, session.Token, `{"entry_date":"2026-11-20","weight_kg":82.4,"sleep_hours":7,"water_ml":2000,"energy_level":3,"mood":4,"supplements_taken":true}`, 201)
	call("POST", checkins, session.Token, `{"entry_date":"2026-11-20","weight_kg":82.0,"sleep_hours":8,"water_ml":2600,"energy_level":4,"mood":5,"supplements_taken":true}`, 200)
	call("POST", checkins, session.Token, `{"entry_date":"2026-11-22","weight_kg":81.5,"sleep_hours":6,"water_ml":1800}`, 201)
	if list := call("GET", checkins, session.Token, "", 200); strings.Count(string(list), `"entry_date"`) != 2 || !strings.Contains(string(list), `"water_ml":2600`) {
		t.Fatalf("check-in upsert did not keep one row per day: %s", list)
	}
	call("GET", checkins+"/2026-11-20", session.Token, "", 200)
	call("GET", checkins+"?from=2026-11-21", session.Token, "", 200)
	workout := "/api/v1/vitals/workouts/" + id(call("POST", "/api/v1/vitals/workouts", session.Token, `{"workout_type":"strength","title":"Push day","duration_min":50,"intensity":"hard","exercises":[{"name":"Bench","sets":4,"reps":8,"weight_kg":60}]}`, 201))
	call("POST", "/api/v1/vitals/workouts", session.Token, `{"workout_type":"walk","title":"Evening walk","duration_min":40,"intensity":"light","exercises":[{"name":"Walk","distance_km":3.2}]}`, 201)
	if got := call("GET", workout, session.Token, "", 200); !strings.Contains(string(got), `"weight_kg":60`) {
		t.Fatalf("exercises JSONB round trip: %s", got)
	}
	call("GET", workout, "", "", 401)
	call("PUT", workout, session.Token, `{"workout_type":"strength","title":"Push day 2","duration_min":55,"intensity":"hard"}`, 200)
	call("GET", "/api/v1/vitals/workouts?workout_type=walk", session.Token, "", 200)
	summary := call("GET", "/api/v1/vitals/summary?days=365", session.Token, "", 200)
	var sum vitals.Summary
	if err := json.Unmarshal(summary, &sum); err != nil || sum.CheckinsCount != 2 || sum.WorkoutsCount != 2 || sum.WorkoutMinutes != 95 ||
		sum.WeightDeltaKg == nil || *sum.WeightDeltaKg != -0.5 || sum.AvgSleepHours == nil || *sum.AvgSleepHours != 7 {
		t.Fatalf("summary: %s (%v)", summary, err)
	}
	call("DELETE", checkins+"/2026-11-22", session.Token, "", 204)
	call("DELETE", workout, session.Token, "", 204)
	call("GET", "/api/v1/auth/me", session.Token, "", 200)
	call("GET", "/api/v1/auth/me", "", "", 200)

	call(http.MethodDelete, "/api/v1/auth/session", session.Token, "", 204)
	call("GET", "/api/v1/workspace", session.Token, "", 401)
}

func migrationTestPool(t *testing.T, ctx context.Context, dsn string) *pgxpool.Pool {
	t.Helper()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("invalid DATABASE_URL")
	}
	t.Cleanup(admin.Close)

	schema := pgx.Identifier{fmt.Sprintf("home_keep_test_%d", time.Now().UnixNano())}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create isolated test schema: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	})

	cfg := admin.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
