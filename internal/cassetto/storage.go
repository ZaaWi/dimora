package cassetto

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"home-keep/internal/httpx"
)

const (
	gib               = 1 << 30
	uploadSlots       = 2
	UploadIdleTimeout = 60 * time.Second
)

var full = errors.New("Not enough space. Try a smaller upload after sync")

func New(ctx context.Context, db *pgxpool.Pool, secret string) (*Handler, error) {
	dir := os.Getenv("CASSETTO_DATA_DIR")
	if dir == "" {
		dir = "/data/cassetto"
	}
	h := &Handler{
		dir: dir, db: db, secret: []byte(secret), capacity: 40 * gib,
		hosts:   strings.Split(os.Getenv("CASSETTO_OPS_HOSTS"), ","),
		token:   os.Getenv("CASSETTO_OPS_TOKEN"),
		uploads: make(chan struct{}, uploadSlots),
		thumbs:  make(chan struct{}, 1),
		jobs:    make(chan string, 1),
	}
	if raw := os.Getenv("CASSETTO_PVC_BYTES"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			return nil, errors.New("invalid CASSETTO_PVC_BYTES")
		}
		h.capacity = n
	}
	for _, sub := range []string{"hot", "thumbs", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
			return nil, err
		}
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filepath.Dir(path) == filepath.Join(dir, "tmp") {
			if !d.IsDir() && (strings.HasPrefix(d.Name(), "upload-") || strings.HasPrefix(d.Name(), "thumb-")) {
				return os.Remove(path)
			}
			if d.IsDir() && strings.HasPrefix(d.Name(), "check-") {
				if err := os.RemoveAll(path); err != nil {
					return err
				}
				return filepath.SkipDir
			}
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err == nil {
			h.account(path, info.Size())
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if _, err = db.Exec(ctx, `WITH interrupted AS (
        UPDATE cassetto_sync_runs SET finished_at=now(),status='paused' WHERE status='running'
    ), reset AS (
        UPDATE cassetto_items SET sync_state='staged' WHERE sync_state='syncing'
    )
    UPDATE cassetto_ops_config SET last_sync_finished_at=now(),last_sync_status='paused' WHERE last_sync_status='running'`); err != nil {
		return nil, err
	}
	go h.thumbnailWorker(ctx)
	go h.worker(ctx)
	h.queueThumb()
	return h, nil
}

// local-path reports the host filesystem. Enforce both budgets, including in-flight writes.
func (h *Handler) space() (total, free, room int64, err error) {
	h.disk.Lock()
	defer h.disk.Unlock()
	return h.spaceLocked()
}

func (h *Handler) spaceLocked() (total, free, room int64, err error) {
	physical, available, err := h.diskSpace()
	if err != nil {
		return
	}
	available -= h.pending
	total = min(physical, h.capacity)
	free = min(available, total-h.used)
	room = min(available-physical/100*15, total-total/100*15-h.used)
	return
}
func (h *Handler) diskSpace() (total, free int64, err error) {
	var s syscall.Statfs_t
	if err = syscall.Statfs(h.dir, &s); err != nil {
		return
	}
	return int64(s.Blocks) * int64(s.Bsize), int64(s.Bavail) * int64(s.Bsize), nil
}

// Called at startup or under disk. An upload stays in the staging budget
// when its temporary file is renamed into hot. Thumbnails only use volume space.
func (h *Handler) account(path string, delta int64) {
	h.used += delta
	if strings.HasPrefix(path, filepath.Join(h.dir, "hot")+string(filepath.Separator)) ||
		strings.HasPrefix(path, filepath.Join(h.dir, "tmp", "upload-")) {
		h.staged += delta
	}
}

func stagingAvailable(capacity, used, free int64) int64 {
	return max(0, min(capacity-used, free))
}

type guarded struct {
	h *Handler
	f *os.File
}

func (g guarded) Write(b []byte) (int, error) {
	h, size := g.h, int64(len(b))
	h.disk.Lock()
	_, _, room, err := h.spaceLocked()
	if err != nil || room < size {
		h.disk.Unlock()
		return 0, full
	}
	// Reserve both budgets before letting another writer check headroom.
	h.pending += size
	h.account(g.f.Name(), size)
	h.disk.Unlock()

	n, err := g.f.Write(b)

	h.disk.Lock()
	h.pending -= size
	if n != len(b) {
		h.account(g.f.Name(), int64(n)-size)
	}
	h.disk.Unlock()
	if errors.Is(err, syscall.ENOSPC) {
		err = full
	}
	return n, err
}

func (h *Handler) unlink(path string) error {
	h.disk.Lock()
	defer h.disk.Unlock()
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = os.Remove(path); err == nil {
		h.account(path, -info.Size())
	}
	return err
}

func digest(dst io.Writer, src io.Reader) (string, int64, error) {
	sum := sha256.New()
	n, err := io.Copy(dst, io.TeeReader(src, sum))
	return hex.EncodeToString(sum.Sum(nil)), n, err
}

func (h *Handler) readableMedia(ctx context.Context, file *os.File, kind string) bool {
	if kind != "photo" && kind != "video" {
		return true
	}
	// Limit simultaneous decodes on the 768 MiB pod.
	h.decode.Lock()
	defer h.decode.Unlock()
	if kind == "photo" {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return false
		}
		cfg, _, err := image.DecodeConfig(file)
		if err == nil {
			// A complete header can still precede a truncated pixel stream.
			if cfg.Width < 1 || cfg.Height < 1 {
				return false
			}
			// Above the thumbnail decoder budget, validate only the header.
			if cfg.Width > 50_000_000/cfg.Height {
				return true
			}
			if _, err = file.Seek(0, io.SeekStart); err != nil {
				return false
			}
			_, _, err = image.Decode(file)
			return err == nil
		}
		if !errors.Is(err, image.ErrFormat) {
			return false
		}
	}
	// Restrict demuxers and protocols so playlists cannot fetch other resources.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-threads", "1",
		"-protocol_whitelist", "file", "-format_whitelist", "mov,matroska,webm,avi,mpeg,mpegts,flv,asf,ogg,heif,bmp_pipe,tiff_pipe",
		"-i", file.Name(), "-map", "0:v:0", "-frames:v", "1", "-abort_on", "empty_output", "-f", "null", "-")
	return cmd.Run() == nil
}

func classify(m string) string {
	switch {
	case strings.HasPrefix(m, "image/"):
		return "photo"
	case strings.HasPrefix(m, "video/"):
		return "video"
	case strings.HasPrefix(m, "text/"), m == "application/pdf", strings.Contains(m, "office"), strings.Contains(m, "msword"):
		return "document"
	}
	return "other"
}

type uploadReader struct {
	io.Reader
	controller *http.ResponseController
}

func (r uploadReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if n > 0 {
		_ = r.controller.SetReadDeadline(time.Now().Add(UploadIdleTimeout))
	}
	return n, err
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	var expected string
	if values := r.Header.Values("X-File-Sha256"); len(values) > 0 {
		expected = strings.ToLower(values[0])
		if _, err := hex.DecodeString(expected); len(values) != 1 || len(expected) != sha256.Size*2 || err != nil {
			httpx.Error(w, 400, "invalid X-File-Sha256")
			return
		}
	}
	// Bound concurrent streams and their 256 KiB write buffers.
	select {
	case h.uploads <- struct{}{}:
		defer func() { <-h.uploads }()
	case <-r.Context().Done():
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(UploadIdleTimeout))
	_, _, room, err := h.space()
	if err != nil || room <= 0 || r.ContentLength > room {
		httpx.Error(w, 507, full.Error())
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		httpx.Error(w, 400, "expected multipart upload")
		return
	}
	tmp, err := os.CreateTemp(filepath.Join(h.dir, "tmp"), "upload-")
	if err != nil {
		httpx.Error(w, 507, "cannot create file")
		return
	}
	defer func() { tmp.Close(); h.unlink(tmp.Name()) }()
	var name, album, mime, sum, note string
	tags := []string{}
	var n int64
	var taken *time.Time
	for {
		p, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			httpx.Error(w, 400, "incomplete upload")
			return
		}
		part := uploadReader{p, controller}
		switch p.FormName() {
		case "file":
			if name != "" || !httpx.ValidText(p.FileName(), 1, 512) {
				httpx.Error(w, 400, "expected one file")
				return
			}
			name = p.FileName()
			reader := bufio.NewReader(part)
			head, _ := reader.Peek(512)
			mime = http.DetectContentType(head)
			hint := strings.ToLower(strings.TrimSpace(strings.SplitN(p.Header.Get("Content-Type"), ";", 2)[0]))
			// A truncated media header may sniff as plain text.
			hintedMedia := classify(hint) == "photo" || classify(hint) == "video"
			detectedMedia := classify(mime) == "photo" || classify(mime) == "video"
			if hint != "" && (mime == "application/octet-stream" || mime == "application/zip" || (hintedMedia && !detectedMedia)) {
				mime = hint
			}
			out := bufio.NewWriterSize(guarded{h, tmp}, 256<<10)
			sum, n, e = digest(out, reader)
			if e == nil {
				e = out.Flush()
			}
			if e != nil {
				if errors.Is(e, full) {
					httpx.Error(w, 507, full.Error())
				} else {
					httpx.Error(w, 400, "upload interrupted")
				}
				return
			}
		case "tags", "note":
			b, e := io.ReadAll(io.LimitReader(part, 8193))
			if e != nil || len(b) > 8192 {
				httpx.Error(w, 400, "invalid metadata")
				return
			}
			if p.FormName() == "note" {
				note = string(b)
			} else if len(b) > 0 {
				tags = append(tags, strings.Split(string(b), ",")...)
				var valid bool
				tags, valid = normalize(tags, nil)
				if !valid {
					httpx.Error(w, 400, "invalid tags")
					return
				}
			}
		case "album_id", "taken_at":
			b, e := io.ReadAll(io.LimitReader(part, 100))
			if e != nil || len(b) >= 100 {
				httpx.Error(w, 400, "invalid metadata")
				return
			}
			if p.FormName() == "album_id" {
				album = string(b)
			} else if len(b) > 0 {
				t, e := time.Parse(time.RFC3339, string(b))
				if e != nil {
					httpx.Error(w, 400, "invalid taken_at")
					return
				}
				taken = &t
			}
		default:
			httpx.Error(w, 400, "unexpected part")
			return
		}
	}
	if _, ok := normalize(nil, &note); !ok {
		httpx.Error(w, 400, "invalid note")
		return
	}
	if name == "" || (album != "" && !httpx.UUID(album)) {
		httpx.Error(w, 400, "invalid file or album")
		return
	}
	if expected != "" && sum != expected {
		httpx.Error(w, 422, "upload checksum mismatch — file corrupted in transit")
		return
	}
	if n == 0 {
		httpx.Error(w, 400, "empty file cannot be uploaded")
		return
	}
	if !h.readableMedia(r.Context(), tmp, classify(mime)) {
		httpx.Error(w, 422, "truncated or unreadable media")
		return
	}
	if tmp.Sync() != nil || tmp.Close() != nil {
		httpx.Error(w, 507, "cannot persist file")
		return
	}
	owner := ws(r)
	h.files.RLock()
	defer h.files.RUnlock()
	if !h.workspaceExists(r.Context(), owner) {
		httpx.Error(w, 409, "workspace unavailable")
		return
	}
	raw := random(16)
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
	rel := filepath.Join("hot", owner, id+".bin")
	path := filepath.Join(h.dir, rel)
	if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.Rename(tmp.Name(), path) != nil {
		httpx.Error(w, 507, "cannot store upload")
		return
	}
	// Persist the directory entry before the database can acknowledge a backup.
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		h.unlink(path)
		httpx.Error(w, 507, "cannot persist original")
		return
	}
	ctx := r.Context()
	item, err := one(ctx, h.db, `INSERT INTO cassetto_items(workspace_id,id,album_id,original_filename,mime_type,media_kind,size_bytes,sha256,taken_at,local_rel_path,note,tags)
 VALUES($1,$2,nullif($3,'')::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (workspace_id,sha256) DO NOTHING RETURNING `+fields, owner, id, album, name, mime, classify(mime), n, sum, taken, rel, note, tags)
	duplicate := errors.Is(err, pgx.ErrNoRows)
	status := 201
	if err != nil {
		// A lost database response may hide a successful commit. Never remove that original.
		var pgErr *pgconn.PgError
		if duplicate || errors.As(err, &pgErr) {
			h.unlink(path)
		}
		if duplicate {
			status = 200
			item, err = one(ctx, h.db, "SELECT "+fields+",local_rel_path,cloud_remote_path FROM cassetto_items WHERE workspace_id=$1 AND sha256=$2", owner, sum)
			if err == nil {
				// A restored DB can outlive its PVC. Never acknowledge a missing
				// staged original just because its digest still exists.
				if item["cloud_remote_path"] == "" {
					local, _ := item["local_rel_path"].(string)
					info, e := os.Stat(filepath.Join(h.dir, local))
					if e != nil || !info.Mode().IsRegular() || info.Size() != n {
						httpx.Error(w, 409, "existing backup unavailable; keep the original")
						return
					}
				}
				delete(item, "local_rel_path")
				delete(item, "cloud_remote_path")
			}
		}
		if err != nil {
			httpx.StoreError(w, r, err)
			return
		}
	}
	if !duplicate && (mime == "image/jpeg" || mime == "image/png" || mime == "image/gif" || mime == "image/webp" ||
		mime == "video/quicktime" || mime == "video/mp4" || mime == "video/webm" || mime == "video/x-m4v") {
		h.queueThumb()
	}
	httpx.JSON(w, status, map[string]any{"duplicate": duplicate, "item": item})
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

func (h *Handler) remove(w http.ResponseWriter, r *http.Request, id string) {
	var local, thumb string
	err := h.db.QueryRow(r.Context(), `DELETE FROM cassetto_items WHERE workspace_id=$1 AND id=$2 AND sync_state<>'syncing' RETURNING local_rel_path,thumb_rel_path`, ws(r), id).Scan(&local, &thumb)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	for _, rel := range []string{local, thumb} {
		if rel != "" {
			h.unlink(filepath.Join(h.dir, rel))
		}
	}
	w.WriteHeader(204)
}

// Finalization and deletion serialize so a late upload or thumbnail cannot
// recreate a removed workspace after its database transaction commits.
func (h *Handler) workspaceExists(ctx context.Context, id string) bool {
	var exists bool
	return h.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM workspaces WHERE id=$1 AND kind='personal')", id).Scan(&exists) == nil && exists
}

func (h *Handler) RemoveWorkspace(id string) error {
	if !httpx.UUID(id) {
		return errors.New("invalid workspace")
	}
	h.files.Lock()
	defer h.files.Unlock()
	var result error
	for _, sub := range []string{"hot", "thumbs"} {
		dir := filepath.Join(h.dir, sub, id)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		for _, entry := range entries {
			result = errors.Join(result, h.unlink(filepath.Join(dir, entry.Name())))
		}
		result = errors.Join(result, os.Remove(dir))
	}
	return result
}

func (h *Handler) Disk() (int64, int64, error) {
	total, free, _, err := h.space()
	return total, free, err
}
