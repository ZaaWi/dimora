package inventory

import (
	"context"
	"net/http"
	"strings"

	"home-keep/internal/auth"
	"home-keep/internal/httpx"
)

type resourceStore interface {
	Locations(context.Context, string, httpx.Page) ([]Location, error)
	Location(context.Context, string, string) (Location, error)
	CreateLocation(context.Context, string, LocationInput) (Location, error)
	UpdateLocation(context.Context, string, string, LocationInput) (Location, error)
	DeleteLocation(context.Context, string, string) error
	Items(context.Context, string, ItemFilter, httpx.Page) ([]Item, error)
	Item(context.Context, string, string) (Item, error)
	CreateItem(context.Context, string, ItemInput) (Item, error)
	UpdateItem(context.Context, string, string, ItemInput) (Item, error)
	AdjustQuantity(context.Context, string, string, int32) (Item, error)
	DeleteItem(context.Context, string, string) error
}

type Handler struct {
	store resourceStore
}

func NewHandler(store resourceStore) *Handler { return &Handler{store: store} }

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	const locations = "/api/v1/inventory/locations"
	const location = locations + "/{location}"
	mux.HandleFunc("GET "+locations, h.locations)
	mux.HandleFunc("POST "+locations, h.writeLocation)
	mux.HandleFunc("GET "+location, h.getLocation)
	mux.HandleFunc("PUT "+location, h.writeLocation)
	mux.HandleFunc("DELETE "+location, h.deleteLocation)

	const items = "/api/v1/inventory/items"
	const item = items + "/{item}"
	mux.HandleFunc("GET "+items, h.items)
	mux.HandleFunc("POST "+items, h.writeItem)
	mux.HandleFunc("GET "+item, h.getItem)
	mux.HandleFunc("PUT "+item, h.writeItem)
	mux.HandleFunc("DELETE "+item, h.deleteItem)
	mux.HandleFunc("PATCH "+item+"/quantity", h.adjustQuantity)
}

func workspaceID(r *http.Request) string { return auth.FromContext(r.Context()).ID }

func (h *Handler) locations(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	locations, err := h.store.Locations(r.Context(), workspaceID(r), page)
	httpx.Result(w, r, http.StatusOK, locations, err)
}

func (h *Handler) getLocation(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "location"); ok {
		location, err := h.store.Location(r.Context(), workspaceID(r), id)
		httpx.Result(w, r, http.StatusOK, location, err)
	}
}

func (h *Handler) writeLocation(w http.ResponseWriter, r *http.Request) {
	var input LocationInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "expected a location name and kind, with parent_id for non-room locations")
		return
	}
	if r.Method == http.MethodPost {
		location, err := h.store.CreateLocation(r.Context(), workspaceID(r), input)
		httpx.Result(w, r, http.StatusCreated, location, err)
		return
	}
	if id, ok := httpx.PathID(w, r, "location"); ok {
		location, err := h.store.UpdateLocation(r.Context(), workspaceID(r), id, input)
		httpx.Result(w, r, http.StatusOK, location, err)
	}
}

func (h *Handler) deleteLocation(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "location"); ok {
		httpx.Deleted(w, r, h.store.DeleteLocation(r.Context(), workspaceID(r), id))
	}
}

func (h *Handler) items(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	filter := ItemFilter{
		Query:      strings.TrimSpace(query.Get("q")),
		Tag:        normalizeTag(query.Get("tag")),
		LocationID: query.Get("location_id"),
		LowStock:   query.Get("low_stock") == "true",
	}
	lowStock := query.Get("low_stock")
	if !httpx.ValidText(filter.Query, 0, 120) || !httpx.ValidText(filter.Tag, 0, 40) ||
		(filter.LocationID != "" && !httpx.UUID(filter.LocationID)) ||
		(lowStock != "" && lowStock != "true" && lowStock != "false") {
		httpx.Error(w, http.StatusBadRequest, "invalid item search filters")
		return
	}
	items, err := h.store.Items(r.Context(), workspaceID(r), filter, page)
	httpx.Result(w, r, http.StatusOK, items, err)
}

func (h *Handler) getItem(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "item"); ok {
		item, err := h.store.Item(r.Context(), workspaceID(r), id)
		httpx.Result(w, r, http.StatusOK, item, err)
	}
}

func (h *Handler) writeItem(w http.ResponseWriter, r *http.Request) {
	var input ItemInput
	if !httpx.Decode(w, r, &input) {
		return
	}
	if !input.validate() {
		httpx.Error(w, http.StatusBadRequest, "expected a name, location_id, nonnegative quantity and valid item fields")
		return
	}
	if r.Method == http.MethodPost {
		item, err := h.store.CreateItem(r.Context(), workspaceID(r), input)
		httpx.Result(w, r, http.StatusCreated, item, err)
		return
	}
	if id, ok := httpx.PathID(w, r, "item"); ok {
		item, err := h.store.UpdateItem(r.Context(), workspaceID(r), id, input)
		httpx.Result(w, r, http.StatusOK, item, err)
	}
}

func (h *Handler) adjustQuantity(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r, "item")
	if !ok {
		return
	}
	var input struct {
		Delta int32 `json:"delta"`
	}
	if !httpx.Decode(w, r, &input) {
		return
	}
	if input.Delta == 0 {
		httpx.Error(w, http.StatusBadRequest, "delta must be a nonzero integer")
		return
	}
	item, err := h.store.AdjustQuantity(r.Context(), workspaceID(r), id, input.Delta)
	httpx.Result(w, r, http.StatusOK, item, err)
}

func (h *Handler) deleteItem(w http.ResponseWriter, r *http.Request) {
	if id, ok := httpx.PathID(w, r, "item"); ok {
		httpx.Deleted(w, r, h.store.DeleteItem(r.Context(), workspaceID(r), id))
	}
}
