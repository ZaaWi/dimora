package botany

import (
	"context"
	"net/http"
	"time"

	"home-keep/internal/auth"
	"home-keep/internal/httpx"
)

type resourceStore interface {
	Plants(context.Context, string, httpx.Page) ([]Plant, error)
	Plant(context.Context, string, string) (Plant, error)
	CreatePlant(context.Context, string, PlantInput) (Plant, error)
	UpdatePlant(context.Context, string, string, PlantInput) (Plant, error)
	DeletePlant(context.Context, string, string) error
	Schedules(context.Context, string, string, httpx.Page) ([]Schedule, error)
	Schedule(context.Context, string, string, string) (Schedule, error)
	CreateSchedule(context.Context, string, string, ScheduleInput) (Schedule, error)
	UpdateSchedule(context.Context, string, string, string, ScheduleInput) (Schedule, error)
	CompleteSchedule(context.Context, string, string, string) (Schedule, error)
	AllSchedules(ctx context.Context, ws string, dueBefore *time.Time, page httpx.Page) ([]PlantSchedule, error)
	DeleteSchedule(context.Context, string, string, string) error
	Observations(context.Context, string, string, httpx.Page) ([]Observation, error)
	Observation(context.Context, string, string, string) (Observation, error)
	CreateObservation(context.Context, string, string, ObservationInput) (Observation, error)
	UpdateObservation(context.Context, string, string, string, ObservationInput) (Observation, error)
	DeleteObservation(context.Context, string, string, string) error
}

type Handler struct {
	store   resourceStore
	climate *ClimateClient
}

func NewHandler(store resourceStore, climate *ClimateClient) *Handler {
	return &Handler{store: store, climate: climate}
}

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	const plants = "/api/v1/botany/plants"
	const plant = plants + "/{plant}"
	mux.HandleFunc("GET "+plants, h.plants)
	mux.HandleFunc("POST "+plants, h.writePlant)
	mux.HandleFunc("GET "+plant, h.getPlant)
	mux.HandleFunc("PUT "+plant, h.writePlant)
	mux.HandleFunc("DELETE "+plant, h.deletePlant)

	const schedules = plant + "/schedules"
	const schedule = schedules + "/{schedule}"
	mux.HandleFunc("GET "+schedules, h.schedules)
	mux.HandleFunc("POST "+schedules, h.writeSchedule)
	mux.HandleFunc("GET "+schedule, h.getSchedule)
	mux.HandleFunc("PUT "+schedule, h.writeSchedule)
	mux.HandleFunc("DELETE "+schedule, h.deleteSchedule)
	mux.HandleFunc("POST "+schedule+"/complete", h.completeSchedule)

	const observations = plant + "/observations"
	const observation = observations + "/{observation}"
	mux.HandleFunc("GET "+observations, h.observations)
	mux.HandleFunc("POST "+observations, h.writeObservation)
	mux.HandleFunc("GET "+observation, h.getObservation)
	mux.HandleFunc("PUT "+observation, h.writeObservation)
	mux.HandleFunc("DELETE "+observation, h.deleteObservation)

	mux.HandleFunc("GET /api/v1/botany/schedules", h.allSchedules)
	mux.HandleFunc("GET /api/v1/botany/environment", h.climateState)
	mux.HandleFunc("GET /api/v1/botany/climate/state", h.climateState)
	mux.HandleFunc("GET /api/v1/botany/climate/history", h.climateHistory)
}

func workspaceID(r *http.Request) string { return auth.FromContext(r.Context()).ID }

func (h *Handler) plants(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	plants, err := h.store.Plants(r.Context(), workspaceID(r), page)
	httpx.Result(w, r, http.StatusOK, plants, err)
}

func (h *Handler) getPlant(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "plant"); ok {
		plant, err := h.store.Plant(r.Context(), workspaceID(r), id)
		httpx.Result(w, r, http.StatusOK, plant, err)
	}
}

func (h *Handler) writePlant(w http.ResponseWriter, r *http.Request) {
	var input PlantInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "invalid plant name, species, room or notes")
		return
	}
	if r.Method == http.MethodPost {
		plant, err := h.store.CreatePlant(r.Context(), workspaceID(r), input)
		httpx.Result(w, r, http.StatusCreated, plant, err)
		return
	}
	if id, ok := httpx.PathID(w, r, "plant"); ok {
		plant, err := h.store.UpdatePlant(r.Context(), workspaceID(r), id, input)
		httpx.Result(w, r, http.StatusOK, plant, err)
	}
}

func (h *Handler) deletePlant(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "plant"); ok {
		httpx.Deleted(w, r, h.store.DeletePlant(r.Context(), workspaceID(r), id))
	}
}

func (h *Handler) schedules(w http.ResponseWriter, r *http.Request) {
	plant, ok := httpx.PathID(w, r, "plant")
	if !ok {
		return
	}
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	schedules, err := h.store.Schedules(r.Context(), workspaceID(r), plant, page)
	httpx.Result(w, r, http.StatusOK, schedules, err)
}

func (h *Handler) getSchedule(w http.ResponseWriter, r *http.Request) {
	plant, id, ok := childIDs(w, r, "schedule")
	if ok {
		schedule, err := h.store.Schedule(r.Context(), workspaceID(r), plant, id)
		httpx.Result(w, r, http.StatusOK, schedule, err)
	}
}

func (h *Handler) writeSchedule(w http.ResponseWriter, r *http.Request) {
	plant, ok := httpx.PathID(w, r, "plant")
	if !ok {
		return
	}
	var input ScheduleInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "expected an action, interval_days between 1 and 3650, and next_due_at")
		return
	}
	if r.Method == http.MethodPost {
		schedule, err := h.store.CreateSchedule(r.Context(), workspaceID(r), plant, input)
		httpx.Result(w, r, http.StatusCreated, schedule, err)
		return
	}
	if id, ok := httpx.PathID(w, r, "schedule"); ok {
		schedule, err := h.store.UpdateSchedule(r.Context(), workspaceID(r), plant, id, input)
		httpx.Result(w, r, http.StatusOK, schedule, err)
	}
}

func (h *Handler) completeSchedule(w http.ResponseWriter, r *http.Request) {
	plant, id, ok := childIDs(w, r, "schedule")
	if ok {
		schedule, err := h.store.CompleteSchedule(r.Context(), workspaceID(r), plant, id)
		httpx.Result(w, r, http.StatusOK, schedule, err)
	}
}

func (h *Handler) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	plant, id, ok := childIDs(w, r, "schedule")
	if ok {
		httpx.Deleted(w, r, h.store.DeleteSchedule(r.Context(), workspaceID(r), plant, id))
	}
}

func (h *Handler) observations(w http.ResponseWriter, r *http.Request) {
	plant, ok := httpx.PathID(w, r, "plant")
	if !ok {
		return
	}
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	log, err := h.store.Observations(r.Context(), workspaceID(r), plant, page)
	httpx.Result(w, r, http.StatusOK, log, err)
}

func (h *Handler) getObservation(w http.ResponseWriter, r *http.Request) {
	plant, id, ok := childIDs(w, r, "observation")
	if ok {
		observation, err := h.store.Observation(r.Context(), workspaceID(r), plant, id)
		httpx.Result(w, r, http.StatusOK, observation, err)
	}
}

func (h *Handler) writeObservation(w http.ResponseWriter, r *http.Request) {
	plant, ok := httpx.PathID(w, r, "plant")
	if !ok {
		return
	}
	var input ObservationInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "invalid observation kind, notes or timestamp")
		return
	}
	if r.Method == http.MethodPost {
		observation, err := h.store.CreateObservation(r.Context(), workspaceID(r), plant, input)
		httpx.Result(w, r, http.StatusCreated, observation, err)
		return
	}
	if id, ok := httpx.PathID(w, r, "observation"); ok {
		observation, err := h.store.UpdateObservation(r.Context(), workspaceID(r), plant, id, input)
		httpx.Result(w, r, http.StatusOK, observation, err)
	}
}

func (h *Handler) deleteObservation(w http.ResponseWriter, r *http.Request) {
	plant, id, ok := childIDs(w, r, "observation")
	if ok {
		httpx.Deleted(w, r, h.store.DeleteObservation(r.Context(), workspaceID(r), plant, id))
	}
}

func childIDs(w http.ResponseWriter, r *http.Request, field string) (plant, id string, ok bool) {
	plant, ok = httpx.PathID(w, r, "plant")
	if !ok {
		return
	}
	id, ok = httpx.PathID(w, r, field)
	return
}

// allSchedules lists every care schedule in the workspace with its plant's name,
// soonest first, so clients can show what is due without one request per plant.
func (h *Handler) allSchedules(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	var dueBefore *time.Time
	if raw := r.URL.Query().Get("due_before"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "due_before must be an RFC 3339 timestamp")
			return
		}
		dueBefore = &t
	}
	schedules, err := h.store.AllSchedules(r.Context(), workspaceID(r), dueBefore, page)
	httpx.Result(w, r, http.StatusOK, schedules, err)
}

func (h *Handler) climateState(w http.ResponseWriter, r *http.Request) {
	state, err := h.climate.State(r.Context())
	if err != nil {
		httpx.Error(w, http.StatusBadGateway, "room climate source unavailable")
		return
	}
	httpx.JSON(w, http.StatusOK, state)
}

func (h *Handler) climateHistory(w http.ResponseWriter, r *http.Request) {
	query, ok := parseHistoryQuery(r.URL.Query())
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "expected a climate metric, Unix start/end up to 90 days apart, and avg, min, max or last")
		return
	}
	history, err := h.climate.History(r.Context(), query)
	if err != nil {
		httpx.Error(w, http.StatusBadGateway, "room climate history unavailable")
		return
	}
	if history.Source != "" {
		w.Header().Set("X-History-Source", history.Source)
	}
	if history.Complete != "" {
		w.Header().Set("X-History-Complete", history.Complete)
	}
	httpx.JSON(w, http.StatusOK, history.Data)
}
