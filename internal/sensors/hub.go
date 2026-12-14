package sensors

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/httpx"
)

type Hub struct {
	DB      *pgxpool.Pool
	Climate *botany.ClimateClient
}
type Config struct {
	Field      string `json:"field,omitempty"`
	Metric     string `json:"metric,omitempty"`
	URL        string `json:"url,omitempty"`
	Timestamp  string `json:"timestamp_field,omitempty"`
	HistoryURL string `json:"history_url,omitempty"`
}
type Display struct {
	ID       string `json:"id,omitempty"`
	Slug     string `json:"slug"`
	Label    string `json:"label"`
	Room     string `json:"room"`
	Kind     string `json:"kind"`
	Unit     string `json:"unit"`
	Decimals int    `json:"decimals"`
	Location string `json:"linked_location_id,omitempty"`
	Linked   string `json:"linked_module,omitempty"`
}
type Source struct {
	Display
	Adapter    string   `json:"adapter"`
	Config     Config   `json:"config"`
	Stale      int64    `json:"stale_after_sec"`
	Visibility string   `json:"visibility"`
	Users      []string `json:"user_ids"`
	Groups     []string `json:"group_ids"`
	Order      int      `json:"sort_order"`
	Enabled    bool     `json:"enabled"`
}
type Reading struct {
	Display
	Value  *float64 `json:"value"`
	TS     int64    `json:"ts"`
	Status string   `json:"status"`
}
type Point struct {
	TS    int64   `json:"ts"`
	Value float64 `json:"value"`
}

var fields = map[string]string{"dht11.temp_c": "sensor_temp_c", "dht11.humidity_pct": "sensor_humidity_pct", "ldr.analog": "sensor_analog"}

func (s Source) Valid() bool {
	c := s.Config
	switch s.Adapter {
	case "http_json":
		return validURL(c.URL) && c.Field != "" && (c.HistoryURL == "" || validURL(c.HistoryURL))
	case "pimix_state":
		return fields[c.Field] != "" && (c.Metric == "" || c.Metric == fields[c.Field])
	case "pimix_metric":
		return slices.Contains([]string{"sensor_temp_c", "sensor_humidity_pct", "sensor_analog", "sensor_weight_kg"}, c.Metric)
	}
	return false
}
func (s Source) visible(c auth.Caller) bool {
	if !s.Enabled {
		return false
	}
	if c.User != nil && c.User.IsAdmin {
		return true
	}
	switch s.Visibility {
	case "specific_users":
		if c.User == nil {
			return false
		}
		for _, id := range s.Groups {
			if slices.Contains(c.Groups, id) {
				return true
			}
		}
		return slices.Contains(s.Users, c.User.ID)
	case "family_lan":
		return c.Tier == "family_lan" || c.Tier == "authenticated_member"
	}
	return false
}
func (h *Hub) Sources(ctx context.Context) ([]Source, error) { return h.sources(ctx, "") }
func (h *Hub) sources(ctx context.Context, workspace string) ([]Source, error) {
	var out []Source
	err := h.DB.QueryRow(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(s)||jsonb_build_object('group_ids',ARRAY(SELECT group_id FROM sensor_source_groups WHERE source_id=s.id),'user_ids',ARRAY(SELECT user_id FROM sensor_source_users WHERE source_id=s.id)) ORDER BY room,sort_order,slug),'[]') FROM sensor_sources s
 WHERE $1='' OR linked_module='botany' OR (linked_module='inventory' AND EXISTS (
 SELECT FROM inventory_locations WHERE id=s.linked_location_id AND workspace_id=nullif($1,'')::uuid))`, workspace).Scan(&out)
	return out, err
}
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}
func field(v any, path string) (float64, bool) {
	for _, k := range strings.Split(path, ".") {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return number(v)
}
func (h *Hub) Read(ctx context.Context, s Source) Reading {
	r := Reading{Display: s.Display, Status: "offline"}
	if !s.Valid() {
		return r
	}
	c := s.Config
	var v float64
	var ok bool
	switch s.Adapter {
	case "pimix_state":
		state, err := h.Climate.State(ctx)
		if err != nil {
			return r
		}
		if c.Field == "ldr.analog" {
			if state.LDR == nil || state.LDR.Analog == nil {
				return r
			}
			v = float64(*state.LDR.Analog)
			r.TS = state.LDR.Timestamp
		} else {
			if state.DHT11 == nil {
				return r
			}
			p := state.DHT11.Temperature
			if c.Field == "dht11.humidity_pct" {
				p = state.DHT11.Humidity
			}
			if p == nil {
				return r
			}
			v = *p
			r.TS = state.DHT11.Timestamp
		}
	case "pimix_metric":
		points, err := h.history(ctx, s, 30*86400, "last")
		if err != nil || len(points) == 0 {
			return r
		}
		last := points[len(points)-1]
		v = last.Value
		r.TS = last.TS
	case "http_json":
		var data map[string]any
		if get(ctx, c.URL, &data) != nil {
			return r
		}
		v, ok = field(data, c.Field)
		if !ok {
			return r
		}
		r.TS = time.Now().Unix()
		if c.Timestamp != "" {
			t, ok := field(data, c.Timestamp)
			if !ok {
				return r
			}
			r.TS = int64(t)
		}
	}
	r.Value = &v
	r.Status = "live"
	if age := time.Now().Unix() - r.TS; r.TS <= 0 || age < -30 || (s.Stale > 0 && age > s.Stale) {
		r.Status = "stale"
	}
	return r
}
func (h *Hub) history(ctx context.Context, s Source, seconds int64, agg string) ([]Point, error) {
	if !s.Valid() {
		return nil, blocked
	}
	end := time.Now().Unix()
	start := end - seconds
	points := []Point{}
	if s.Adapter == "http_json" {
		if s.Config.HistoryURL == "" {
			return points, nil
		}
		u, _ := url.Parse(s.Config.HistoryURL)
		q := u.Query()
		q.Set("start", strconv.FormatInt(start, 10))
		q.Set("end", strconv.FormatInt(end, 10))
		u.RawQuery = q.Encode()
		var raw []struct {
			TS    int64    `json:"ts"`
			Value *float64 `json:"value"`
		}
		if err := get(ctx, u.String(), &raw); err != nil {
			return nil, err
		}
		for _, p := range raw {
			if p.Value != nil {
				points = append(points, Point{p.TS, *p.Value})
			}
		}
	} else {
		metric := s.Config.Metric
		if s.Adapter == "pimix_state" {
			metric = fields[s.Config.Field]
		}
		hist, err := h.Climate.History(ctx, botany.HistoryQuery{Metric: metric, Start: start, End: end, Agg: agg})
		if err != nil {
			return nil, err
		}
		var env struct {
			Data struct{ Result []struct{ Values [][]any } }
		}
		if err := json.Unmarshal(hist.Data, &env); err != nil {
			return nil, err
		}
		for _, series := range env.Data.Result {
			for _, pair := range series.Values {
				if len(pair) != 2 {
					continue
				}
				t, a := number(pair[0])
				v, b := number(pair[1])
				if a && b {
					points = append(points, Point{int64(t), v})
				}
			}
		}
	}
	points = slices.DeleteFunc(points, func(p Point) bool { return p.TS < start || p.TS > end })
	sort.Slice(points, func(i, j int) bool { return points[i].TS < points[j].TS })
	return points, nil
}
func (h *Hub) Register(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/botany/sensors", h.list)
	m.HandleFunc("GET /api/v1/inventory/sensors", h.list)
	m.HandleFunc("GET /api/v1/inventory/locations/{id}/sensors", h.list)
	m.HandleFunc("GET /api/v1/sensors/sources/{id}/history", h.series)
	m.HandleFunc("GET /api/v1/botany/environment", h.list)
	m.HandleFunc("GET /api/v1/botany/climate/state", h.list)
}
func (h *Hub) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sources, err := h.sources(ctx, auth.FromContext(ctx).ID)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	app := "botany"
	loc := r.PathValue("id")
	if strings.HasPrefix(r.URL.Path, "/api/v1/inventory/") {
		app = "inventory"
		if loc != "" && !httpx.UUID(loc) {
			httpx.Error(w, 400, "invalid location")
			return
		}
	}
	visible := []Source{}
	for _, s := range sources {
		if s.Linked == app && (loc == "" || s.Location == loc) && s.visible(auth.Current(ctx)) {
			visible = append(visible, s)
		}
	}
	readings := make([]Reading, len(visible))
	var group errgroup.Group
	group.SetLimit(6)
	for i, s := range visible {
		group.Go(func() error { readings[i] = h.Read(ctx, s); return nil })
	}
	_ = group.Wait()
	httpx.JSON(w, 200, readings)
}
func (h *Hub) series(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r, "id")
	if !ok {
		return
	}
	seconds := map[string]int64{"24h": 86400, "7d": 604800, "30d": 2592000}[r.URL.Query().Get("range")]
	if seconds == 0 {
		httpx.Error(w, 400, "select 24h, 7d or 30d")
		return
	}
	ctx := r.Context()
	sources, err := h.sources(ctx, auth.FromContext(ctx).ID)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	for _, s := range sources {
		if s.ID != id || !s.visible(auth.Current(ctx)) {
			continue
		}
		auth.RequireApp(s.Linked, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			points, err := h.history(ctx, s, seconds, "avg")
			if err != nil {
				httpx.Error(w, 502, "sensor history unavailable")
				return
			}
			httpx.JSON(w, 200, points)
		})).ServeHTTP(w, r)
		return
	}
	httpx.Error(w, 404, "source unavailable")
}
