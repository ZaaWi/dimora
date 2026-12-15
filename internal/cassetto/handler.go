package cassetto

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"home-keep/internal/auth"
	"home-keep/internal/httpx"
)

const base = "/api/v1/cassetto/"

type Handler struct {
	db                     *pgxpool.Pool
	dir, token             string
	secret                 []byte
	hosts                  []string
	files                  sync.RWMutex
	disk, decode, audit    sync.Mutex
	used, staged, capacity int64
	pending                int64 // reserved writes that Statfs may not reflect yet
	uploads, thumbs        chan struct{}
	jobs                   chan string
	policy                 sync.Mutex
	cancel                 context.CancelFunc
}

func personal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.FromContext(r.Context()).Kind != auth.Personal {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.Error(w, 401, "sign in to use Cassetto")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func ws(r *http.Request) string { return auth.FromContext(r.Context()).ID }

func (h *Handler) Register(api *http.ServeMux, accounts *auth.Handler) {
	m := http.NewServeMux()
	m.HandleFunc("GET "+base+"summary", h.summary)
	m.HandleFunc("GET "+base+"tags", h.tags)
	m.HandleFunc("PATCH "+base+"tags/{tag}", h.changeTag)
	m.HandleFunc("DELETE "+base+"tags/{tag}", h.changeTag)
	m.HandleFunc("POST "+base+"items/upload", h.upload)
	m.HandleFunc("POST "+base+"upload", h.upload)
	m.HandleFunc("POST "+base+"items/batch-tags", h.batchTags)
	m.HandleFunc("GET "+base+"items", h.items)
	m.HandleFunc("GET "+base+"albums", h.list)
	for _, name := range []string{"items", "albums"} {

		for _, method := range []string{"PATCH", "DELETE"} {
			m.HandleFunc(method+" "+base+name+"/{id}", h.change)
		}
	}
	m.HandleFunc("POST "+base+"albums", h.change)
	m.HandleFunc("POST "+base+"tickets", h.ticket)
	m.HandleFunc("POST "+base+"zip", h.ticket)
	m.HandleFunc("GET "+base+"media/{ticket}", h.download)
	m.HandleFunc("GET "+base+"zip/{ticket}", h.download)
	protected := accounts.Workspace(auth.RequireApp("cassetto", personal(m)))
	api.HandleFunc(base, func(w http.ResponseWriter, r *http.Request) {
		if !accounts.PersonalEnabled() || r.Header.Get("X-Workspace") == auth.Home {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.Error(w, 401, "sign in to use Cassetto")
			return
		}
		if native(r) && len(r.Header.Values("Authorization")) == 0 {
			if c, e := r.Cookie("cassetto"); e == nil {
				r.Header.Set("Authorization", "Bearer "+c.Value)
			}
		}
		protected.ServeHTTP(w, r)
	})
	h.registerOps(api)
}

const fields = `id::text,album_id::text,original_filename,mime_type,media_kind,size_bytes,taken_at,sync_state,shared_with_home,created_at,thumb_rel_path<>'' AS has_thumb,local_rel_path<>'' AS on_server,note,tags`
const albumFields = `id::text,name,description,shared_with_home,created_at`

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	page, ok := httpx.Pagination(w, r)
	if !ok {
		return
	}
	rows, err := h.db.Query(r.Context(), "SELECT "+albumFields+" FROM cassetto_albums WHERE workspace_id=$1 AND name ILIKE '%'||$2||'%' ORDER BY created_at DESC,id LIMIT $3 OFFSET $4", ws(r), r.URL.Query().Get("q"), page.Limit, page.Offset)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	data, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, data)
}

type edit struct {
	Note        *string   `json:"note"`
	Tags        *[]string `json:"tags"`
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	Album       *string   `json:"album_id"`
	Share       *bool     `json:"shared_with_home"`
}

func (h *Handler) change(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.Method != "POST" && !httpx.UUID(id) {
		httpx.Error(w, 400, "invalid id")
		return
	}
	album := strings.HasPrefix(r.URL.Path, base+"albums")
	if r.Method == "DELETE" {
		if !album {
			h.remove(w, r, id)
			return
		}
		var deleted string
		err := h.db.QueryRow(r.Context(), "DELETE FROM cassetto_albums WHERE workspace_id=$1 AND id=$2 RETURNING id::text", ws(r), id).Scan(&deleted)
		if err != nil {
			httpx.StoreError(w, r, err)
			return
		}
		w.WriteHeader(204)
		return
	}
	var in edit
	if !httpx.Decode(w, r, &in) {
		return
	}
	if in.Name != nil {
		*in.Name = strings.TrimSpace(*in.Name)
	}
	if (r.Method == "POST" && in.Name == nil) || (in.Name != nil && !httpx.ValidText(*in.Name, 1, 160)) || (in.Album != nil && *in.Album != "" && !httpx.UUID(*in.Album)) {
		httpx.Error(w, 400, "invalid name or album")
		return
	}
	var tags []string
	if in.Tags != nil {
		tags = *in.Tags
	}
	normalized, valid := normalize(tags, in.Note)
	if !valid || album && (in.Note != nil || in.Tags != nil) {
		httpx.Error(w, 400, "invalid note or tags")
		return
	}
	if in.Tags != nil {
		in.Tags = &normalized
	}
	status := 200
	query := `UPDATE cassetto_items SET album_id=CASE WHEN $3::text IS NULL THEN album_id ELSE nullif($3,'')::uuid END,shared_with_home=coalesce($4,shared_with_home),note=coalesce($5,note),tags=coalesce($6,tags),updated_at=now() WHERE workspace_id=$1 AND id=$2 RETURNING ` + fields
	args := []any{ws(r), id, in.Album, in.Share, in.Note, in.Tags}
	if album {
		query = `UPDATE cassetto_albums SET name=coalesce($3,name),description=coalesce($4,description),shared_with_home=coalesce($5,shared_with_home),updated_at=now() WHERE workspace_id=$1 AND id=$2 RETURNING ` + albumFields
		args = []any{ws(r), id, in.Name, in.Description, in.Share}
		if r.Method == "POST" {
			status = 201
			query = `INSERT INTO cassetto_albums(workspace_id,name,description,shared_with_home) VALUES($1,$2,coalesce($3,''),coalesce($4,false)) RETURNING ` + albumFields
			args = []any{ws(r), in.Name, in.Description, in.Share}
		}
	}
	data, err := one(r.Context(), h.db, query, args...)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, status, data)
}

func one(ctx context.Context, db *pgxpool.Pool, query string, args ...any) (map[string]any, error) {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToMap)
}
