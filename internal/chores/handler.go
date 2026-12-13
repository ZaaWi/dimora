package chores

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"time"

	"home-keep/internal/auth"
	"home-keep/internal/httpx"
)

type resourceStore interface {
	Tasks(context.Context, string, TaskFilter, httpx.Page) ([]Task, error)
	Task(context.Context, string, string) (Task, error)
	CreateTask(context.Context, string, TaskInput) (Task, error)
	UpdateTask(context.Context, string, string, TaskInput) (Task, error)
	DeleteTask(context.Context, string, string) error
	CompleteTask(ctx context.Context, ws, id string, at time.Time, next *time.Time) (Task, error)
	OverdueTasks(ctx context.Context, ws string, since, now time.Time, limit int) ([]Task, error)
	Grocery(context.Context, string, httpx.Page) ([]GroceryItem, error)
	CreateGrocery(context.Context, string, GroceryInput) (GroceryItem, error)
	PatchGrocery(context.Context, string, string, GroceryPatch) (GroceryItem, error)
	DeleteGrocery(context.Context, string, string) error
	ClearChecked(context.Context, string) (int64, error)
}

type Handler struct {
	ExtraAlerts func(context.Context, int64) []AlertEvent
	store       resourceStore
	now         func() time.Time
}

func NewHandler(store resourceStore) *Handler { return &Handler{store: store, now: time.Now} }

// WithClock replaces the time source, for tests.
func (h *Handler) WithClock(now func() time.Time) *Handler { h.now = now; return h }

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	const tasks = "/api/v1/chores/tasks"
	const task = tasks + "/{task}"
	mux.HandleFunc("GET "+tasks, h.tasks)
	mux.HandleFunc("POST "+tasks, h.writeTask)
	mux.HandleFunc("GET "+task, h.getTask)
	mux.HandleFunc("PUT "+task, h.writeTask)
	mux.HandleFunc("DELETE "+task, h.deleteTask)
	mux.HandleFunc("POST "+task+"/complete", h.completeTask)

	const grocery = "/api/v1/chores/grocery"
	mux.HandleFunc("GET "+grocery, h.grocery)
	mux.HandleFunc("POST "+grocery, h.createGrocery)
	mux.HandleFunc("POST "+grocery+"/clear-checked", h.clearChecked)
	mux.HandleFunc("PATCH "+grocery+"/{item}", h.patchGrocery)
	mux.HandleFunc("DELETE "+grocery+"/{item}", h.deleteGrocery)
}

func workspaceID(r *http.Request) string { return auth.FromContext(r.Context()).ID }

func (h *Handler) tasks(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	filter := TaskFilter{Status: query.Get("status"), Category: query.Get("category"), Overdue: query.Get("overdue") == "true"}
	if filter.Status == "" {
		filter.Status = StatusActive
	}
	if filter.Status == "all" {
		filter.Status = ""
	}
	if overdue := query.Get("overdue"); (overdue != "" && overdue != "true" && overdue != "false") ||
		(filter.Status != "" && filter.Status != StatusActive && filter.Status != StatusArchived) ||
		(filter.Category != "" && !categories[filter.Category]) {
		httpx.Error(w, http.StatusBadRequest, "invalid chore filters")
		return
	}
	tasks, err := h.store.Tasks(r.Context(), workspaceID(r), filter, page)
	httpx.Result(w, r, http.StatusOK, tasks, err)
}

func (h *Handler) getTask(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "task"); ok {
		task, err := h.store.Task(r.Context(), workspaceID(r), id)
		httpx.Result(w, r, http.StatusOK, task, err)
	}
}

func (h *Handler) writeTask(w http.ResponseWriter, r *http.Request) {
	var input TaskInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "expected a title, a category (cleaning, maintenance, craft or errand), interval_days of 1–3650 or null, and valid task fields")
		return
	}
	if r.Method == http.MethodPost {
		input.resolveDue(h.now())
		task, err := h.store.CreateTask(r.Context(), workspaceID(r), input)
		httpx.Result(w, r, http.StatusCreated, task, err)
		return
	}
	if id, ok := httpx.PathID(w, r, "task"); ok {
		task, err := h.store.UpdateTask(r.Context(), workspaceID(r), id, input)
		httpx.Result(w, r, http.StatusOK, task, err)
	}
}

func (h *Handler) deleteTask(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "task"); ok {
		httpx.Deleted(w, r, h.store.DeleteTask(r.Context(), workspaceID(r), id))
	}
}

// completeTask logs a completion. Interval chores restart their countdown from
// the completion time; one-off chores have no next due time and are archived.
func (h *Handler) completeTask(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r, "task")
	if !ok {
		return
	}
	task, err := h.store.Task(r.Context(), workspaceID(r), id)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	at := h.now().UTC().Truncate(time.Microsecond)
	var next *time.Time
	if task.IntervalDays != nil && *task.IntervalDays > 0 {
		due := NextDue(at, *task.IntervalDays)
		next = &due
	}
	task, err = h.store.CompleteTask(r.Context(), workspaceID(r), id, at, next)
	httpx.Result(w, r, http.StatusOK, task, err)
}

func (h *Handler) grocery(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	items, err := h.store.Grocery(r.Context(), workspaceID(r), page)
	httpx.Result(w, r, http.StatusOK, items, err)
}

func (h *Handler) createGrocery(w http.ResponseWriter, r *http.Request) {
	var input GroceryInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "expected a name and valid quantity and category")
		return
	}
	item, err := h.store.CreateGrocery(r.Context(), workspaceID(r), input)
	httpx.Result(w, r, http.StatusCreated, item, err)
}

func (h *Handler) patchGrocery(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r, "item")
	if !ok {
		return
	}
	var patch GroceryPatch
	if !httpx.Decode(w, r, &patch) {
		return
	}
	if !patch.validate() {
		httpx.Error(w, http.StatusBadRequest, "expected at least one valid name, quantity, category or checked field")
		return
	}
	item, err := h.store.PatchGrocery(r.Context(), workspaceID(r), id, patch)
	httpx.Result(w, r, http.StatusOK, item, err)
}

func (h *Handler) deleteGrocery(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "item"); ok {
		httpx.Deleted(w, r, h.store.DeleteGrocery(r.Context(), workspaceID(r), id))
	}
}

func (h *Handler) clearChecked(w http.ResponseWriter, r *http.Request) {
	n, err := h.store.ClearChecked(r.Context(), workspaceID(r))
	httpx.Result(w, r, http.StatusOK, map[string]int64{"deleted": n}, err)
}

type alertCursor struct {
	Timestamp int64    `json:"timestamp"`
	IDs       []string `json:"ids"`
}

// Alerts serves GET /api/alerts?since=<unix seconds>. It reports overdue
// interval chores from the shared Home workspace only; Personal chores never
// leave their owner. Each alert is stamped with the moment the chore became due.
func (h *Handler) Alerts(w http.ResponseWriter, r *http.Request) {
	since := int64(0)
	if raw := r.URL.Query().Get("since"); raw != "" {
		var err error
		since, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || since < 0 {
			httpx.Error(w, http.StatusBadRequest, "invalid since")
			return
		}
	}
	now := h.now()
	tasks, err := h.store.OverdueTasks(r.Context(), auth.HomeWorkspaceID, time.Unix(since, 0), now, 100)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	alerts := make([]AlertEvent, 0, len(tasks))
	for _, task := range tasks {
		if task.NextDueAt == nil {
			continue
		}
		due := task.NextDueAt.Unix()
		alerts = append(alerts, AlertEvent{
			ID:     "chore-overdue:" + task.ID + ":" + strconv.FormatInt(due, 10),
			RuleID: "chore_overdue", Key: task.ID, Domain: "chores", Category: task.Category,
			RuleName: "Chore overdue", Severity: "warning", Subject: task.Title,
			Summary:   task.Title + " is overdue",
			Message:   "Chore \"" + task.Title + "\" was due " + task.NextDueAt.UTC().Format(time.RFC3339) + " and is still open",
			Timestamp: due,
		})
	}
	if h.ExtraAlerts != nil {
		alerts = append(alerts, h.ExtraAlerts(r.Context(), since)...)
	}
	sort.Slice(alerts, func(i, j int) bool {
		if alerts[i].Timestamp != alerts[j].Timestamp {
			return alerts[i].Timestamp < alerts[j].Timestamp
		}
		return alerts[i].ID < alerts[j].ID
	})
	cursor := alertCursor{IDs: []string{}}
	for _, a := range alerts {
		if a.Timestamp > cursor.Timestamp {
			cursor = alertCursor{Timestamp: a.Timestamp, IDs: []string{}}
		}
		cursor.IDs = append(cursor.IDs, a.ID)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"alerts": alerts, "cursor": cursor, "generated_at": now.Unix()})
}
