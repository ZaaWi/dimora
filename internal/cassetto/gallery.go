package cassetto

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"home-keep/internal/httpx"
)

// The sync worker calls queued originals staged and evicted originals cloud_only.
const cloud = "sync_state IN ('synced','cloud_only')"
const local = "local_rel_path<>''"
const queued = "sync_state IN ('staged','syncing','error')"

const tagCounts = `SELECT tag,count(DISTINCT id) AS count FROM cassetto_items,unnest(tags) tag WHERE workspace_id=$1 GROUP BY tag`
const libraryTags = `SELECT coalesce(json_agg(t ORDER BY count DESC,tag),'[]') AS tags FROM (` + tagCounts + `) t`

func (h *Handler) tags(w http.ResponseWriter, r *http.Request) {
	data, err := one(r.Context(), h.db, libraryTags, ws(r))
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, data["tags"])
}

func (h *Handler) changeTag(w http.ResponseWriter, r *http.Request) {
	old := strings.ToLower(r.PathValue("tag"))
	if !validTag.MatchString(old) {
		httpx.Error(w, 400, "Invalid tag")
		return
	}
	var replacement *string
	if r.Method == "PATCH" {
		var in struct {
			Tag string `json:"tag"`
		}
		if !httpx.Decode(w, r, &in) {
			return
		}
		in.Tag = strings.ToLower(strings.TrimSpace(in.Tag))
		if !validTag.MatchString(in.Tag) {
			httpx.Error(w, 400, "Use 1–32 letters (a–z), digits, hyphens or underscores")
			return
		}
		replacement = &in.Tag
	}
	_, err := h.db.Exec(r.Context(), `UPDATE cassetto_items SET tags=CASE
 WHEN $3::text=$2 THEN tags
 WHEN $3 IS NULL OR $3=ANY(tags) THEN array_remove(tags,$2)
 ELSE array_replace(tags,$2,$3) END,updated_at=now()
 WHERE workspace_id=$1 AND tags @> ARRAY[$2]::text[]`, ws(r), old, replacement)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	w.WriteHeader(204)
}

func (h *Handler) summary(w http.ResponseWriter, r *http.Request) {
	data, err := one(r.Context(), h.db, `SELECT count(*) total_items,coalesce(sum(size_bytes),0)::bigint total_bytes,
 count(*) FILTER(WHERE `+cloud+`) cloud_items,coalesce(sum(size_bytes) FILTER(WHERE `+cloud+`),0)::bigint cloud_bytes,
 count(*) FILTER(WHERE `+local+`) local_items,coalesce(sum(size_bytes) FILTER(WHERE `+local+`),0)::bigint local_bytes,
 count(*) FILTER(WHERE `+queued+`) queued_items,coalesce(sum(size_bytes) FILTER(WHERE `+queued+`),0)::bigint queued_bytes,
 (SELECT cloud_connected FROM cassetto_ops_config) cloud_connected,
 (SELECT sync_enabled FROM cassetto_ops_config) sync_enabled,
 (SELECT hot_cache_cap_bytes FROM cassetto_ops_config) hot_cache_cap_bytes,
 (`+libraryTags+`) tags
 FROM cassetto_items WHERE workspace_id=$1`, ws(r))
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	h.disk.Lock()
	_, free, _, err := h.spaceLocked()
	used := h.staged
	h.disk.Unlock()
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	data["staging_used_bytes"] = used
	data["staging_available_bytes"] = stagingAvailable(data["hot_cache_cap_bytes"].(int64), used, free)
	httpx.JSON(w, 200, data)
}

var validTag = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

func normalize(tags []string, note *string) ([]string, bool) {
	if note != nil {
		*note = strings.TrimSpace(*note)
		if !utf8.ValidString(*note) || !httpx.ValidText(*note, 0, 1000) {
			return nil, false
		}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, v := range tags {
		v = strings.ToLower(strings.TrimSpace(v))
		if !validTag.MatchString(v) {
			return nil, false
		}
		if !seen[v] {
			out = append(out, v)
			seen[v] = true
		}
	}
	return out, len(out) <= 20
}

func (h *Handler) items(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, size := 1, 36
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if q.Has("page_size") {
		size, _ = strconv.Atoi(q.Get("page_size"))
	}
	size = min(size, 100)
	storage, kind := q.Get("storage"), q.Get("kind")
	album, id := q.Get("album_id"), q.Get("id")
	tag := strings.ToLower(strings.TrimSpace(q.Get("tag")))
	locations := map[string]string{"": "", "all": "", "cloud": cloud, "server": local, "queued": queued}
	condition, ok := locations[storage]
	if !ok || page < 1 || page > 2147483647 || size < 1 || (album != "" && !httpx.UUID(album)) || (id != "" && !httpx.UUID(id)) ||
		(tag != "" && !validTag.MatchString(tag)) || (kind != "" && kind != "all" && kind != "photo" && kind != "video" && kind != "document") ||
		(q.Get("scope") != "" && q.Get("scope") != "mine") {
		httpx.Error(w, 400, "invalid gallery filter or page")
		return
	}
	if kind == "all" {
		kind = ""
	}
	where := ` FROM cassetto_items WHERE workspace_id=$1
 AND ($2='' OR media_kind=$2) AND ($3='' OR album_id=nullif($3,'')::uuid)
 AND ($4='' OR tags @> ARRAY[$4]::text[])
 AND ($5='' OR strpos(lower(original_filename),lower($5))>0 OR strpos(lower(note),lower($5))>0
 OR EXISTS (SELECT FROM unnest(tags) t WHERE strpos(lower(t),lower($5))>0))
 AND ($6='' OR id=nullif($6,'')::uuid)`
	if condition != "" {
		where += " AND " + condition
	}
	// One snapshot, including totals for an empty or out-of-range page.
	data, err := one(r.Context(), h.db, `SELECT (SELECT count(*)`+where+`) total,
 (SELECT coalesce(json_agg(p),'[]') FROM (SELECT `+fields+where+`
 ORDER BY created_at DESC,id DESC LIMIT $7 OFFSET $8) p) items`, ws(r), kind, album, tag, strings.TrimSpace(q.Get("q")), id, size, int64(page-1)*int64(size))
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	data["page"] = page
	data["page_size"] = size
	data["total_pages"] = (data["total"].(int64) + int64(size) - 1) / int64(size)
	httpx.JSON(w, 200, data)
}

func (h *Handler) batchTags(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs    []string `json:"item_ids"`
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	add, a := normalize(in.Add, nil)
	remove, b := normalize(in.Remove, nil)
	if !a || !b || len(add)+len(remove) == 0 || len(in.IDs) < 1 || len(in.IDs) > 100 {
		httpx.Error(w, 400, "expected valid tags and 1–100 items")
		return
	}
	for _, id := range in.IDs {
		if !httpx.UUID(id) {
			httpx.Error(w, 400, "invalid item")
			return
		}
	}
	ctx := r.Context()
	tx, err := h.db.Begin(ctx)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `UPDATE cassetto_items SET tags=ARRAY(
 SELECT DISTINCT tag FROM unnest(tags || $3::text[]) tag WHERE tag<>ALL($4::text[]) ORDER BY tag),
 updated_at=now() WHERE workspace_id=$1 AND id=ANY($2::text[]::uuid[]) RETURNING cardinality(tags)`, ws(r), in.IDs, add, remove)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	counts, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	if len(counts) != len(in.IDs) {
		httpx.Error(w, 404, "item unavailable")
		return
	}
	for _, n := range counts {
		if n > 20 {
			httpx.Error(w, 400, "maximum 20 tags per item")
			return
		}
	}
	if err = tx.Commit(ctx); err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	w.WriteHeader(204)
}
