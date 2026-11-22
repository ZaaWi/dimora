package vitals

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"home-keep/internal/auth"
	"home-keep/internal/httpx"
)

type resourceStore interface {
	Checkins(ctx context.Context, ws, from, to string, page httpx.Page) ([]Checkin, error)
	Checkin(ctx context.Context, ws, date string) (Checkin, error)
	UpsertCheckin(context.Context, string, CheckinInput) (Checkin, bool, error)
	DeleteCheckin(ctx context.Context, ws, date string) error
	Workouts(ctx context.Context, ws, kind string, page httpx.Page) ([]Workout, error)
	Workout(context.Context, string, string) (Workout, error)
	CreateWorkout(context.Context, string, WorkoutInput) (Workout, error)
	UpdateWorkout(context.Context, string, string, WorkoutInput) (Workout, error)
	DeleteWorkout(context.Context, string, string) error
	Summary(ctx context.Context, ws string, days int, today time.Time) (Summary, error)
}

type Handler struct {
	store resourceStore
	now   func() time.Time
}

func NewHandler(store resourceStore) *Handler { return &Handler{store: store, now: time.Now} }

// WithClock replaces the time source, for tests.
func (h *Handler) WithClock(now func() time.Time) *Handler { h.now = now; return h }

// personal admits only a signed-in user's Personal workspace. Shared Home
// requests get 401 so clients prompt for sign-in instead of seeing shared data.
func personal(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if auth.FromContext(r.Context()).Kind != auth.Personal {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.Error(w, http.StatusUnauthorized, "sign in to use Vitals")
			return
		}
		next(w, r)
	}
}

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	const checkins = "/api/v1/vitals/checkins"
	const checkin = checkins + "/{date}"
	mux.HandleFunc("GET "+checkins, personal(h.checkins))
	mux.HandleFunc("POST "+checkins, personal(h.writeCheckin))
	mux.HandleFunc("GET "+checkin, personal(h.getCheckin))
	mux.HandleFunc("PUT "+checkin, personal(h.writeCheckin))
	mux.HandleFunc("DELETE "+checkin, personal(h.deleteCheckin))

	const workouts = "/api/v1/vitals/workouts"
	const workout = workouts + "/{workout}"
	mux.HandleFunc("GET "+workouts, personal(h.workouts))
	mux.HandleFunc("POST "+workouts, personal(h.writeWorkout))
	mux.HandleFunc("GET "+workout, personal(h.getWorkout))
	mux.HandleFunc("PUT "+workout, personal(h.writeWorkout))
	mux.HandleFunc("DELETE "+workout, personal(h.deleteWorkout))

	mux.HandleFunc("GET /api/v1/vitals/summary", personal(h.summary))
}

func workspaceID(r *http.Request) string { return auth.FromContext(r.Context()).ID }

func (h *Handler) checkins(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if (from != "" && !validDate(from)) || (to != "" && !validDate(to)) {
		httpx.Error(w, http.StatusBadRequest, "from and to must be YYYY-MM-DD dates")
		return
	}
	items, err := h.store.Checkins(r.Context(), workspaceID(r), from, to, page)
	httpx.Result(w, r, http.StatusOK, items, err)
}

func (h *Handler) getCheckin(w http.ResponseWriter, r *http.Request) {
	date := r.PathValue("date")
	if !validDate(date) {
		httpx.Error(w, http.StatusBadRequest, "date must be YYYY-MM-DD")
		return
	}
	item, err := h.store.Checkin(r.Context(), workspaceID(r), date)
	httpx.Result(w, r, http.StatusOK, item, err)
}

// writeCheckin upserts the day's check-in: POST takes entry_date from the body
// (default today, UTC) and PUT takes it from the path. It returns 201 when the
// day is new and 200 when an existing check-in was replaced.
func (h *Handler) writeCheckin(w http.ResponseWriter, r *http.Request) {
	var input CheckinInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if date := r.PathValue("date"); date != "" {
		if input.EntryDate != "" && input.EntryDate != date {
			httpx.Error(w, http.StatusBadRequest, "entry_date does not match the path")
			return
		}
		input.EntryDate = date
	}
	if input.EntryDate == "" {
		input.EntryDate = h.now().UTC().Format(dateLayout)
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "invalid check-in: entry_date YYYY-MM-DD, energy_level and mood 1–5, plausible weight, sleep and water")
		return
	}
	item, created, err := h.store.UpsertCheckin(r.Context(), workspaceID(r), input)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.Result(w, r, status, item, err)
}

func (h *Handler) deleteCheckin(w http.ResponseWriter, r *http.Request) {
	date := r.PathValue("date")
	if !validDate(date) {
		httpx.Error(w, http.StatusBadRequest, "date must be YYYY-MM-DD")
		return
	}
	httpx.Deleted(w, r, h.store.DeleteCheckin(r.Context(), workspaceID(r), date))
}

func (h *Handler) workouts(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("workout_type")
	if kind != "" && !workoutTypes[kind] {
		httpx.Error(w, http.StatusBadRequest, "invalid workout_type")
		return
	}
	items, err := h.store.Workouts(r.Context(), workspaceID(r), kind, page)
	httpx.Result(w, r, http.StatusOK, items, err)
}

func (h *Handler) getWorkout(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "workout"); ok {
		item, err := h.store.Workout(r.Context(), workspaceID(r), id)
		httpx.Result(w, r, http.StatusOK, item, err)
	}
}

func (h *Handler) writeWorkout(w http.ResponseWriter, r *http.Request) {
	var input WorkoutInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "invalid workout: type, title, duration_min, intensity and exercises are required")
		return
	}
	if r.Method == http.MethodPost {
		item, err := h.store.CreateWorkout(r.Context(), workspaceID(r), input)
		httpx.Result(w, r, http.StatusCreated, item, err)
		return
	}
	if id, ok := httpx.PathID(w, r, "workout"); ok {
		item, err := h.store.UpdateWorkout(r.Context(), workspaceID(r), id, input)
		httpx.Result(w, r, http.StatusOK, item, err)
	}
}

func (h *Handler) deleteWorkout(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "workout"); ok {
		httpx.Deleted(w, r, h.store.DeleteWorkout(r.Context(), workspaceID(r), id))
	}
}

func (h *Handler) summary(w http.ResponseWriter, r *http.Request) {
	days := 30
	if raw := r.URL.Query().Get("days"); raw != "" {
		var err error
		if days, err = strconv.Atoi(raw); err != nil || days < 1 || days > 365 {
			httpx.Error(w, http.StatusBadRequest, "days must be 1–365")
			return
		}
	}
	sum, err := h.store.Summary(r.Context(), workspaceID(r), days, h.now())
	httpx.Result(w, r, http.StatusOK, sum, err)
}
