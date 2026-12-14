package cassetto

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"home-keep/internal/httpx"
)

type resource struct {
	ID, Name, Mime, Local, Thumb, Remote string
	Size                                 int64
}

func (h *Handler) resources(r *http.Request, s selection) ([]resource, error) {
	ids := s.IDs
	if s.Op != "zip" {
		ids = []string{s.Target}
	}
	rows, err := h.db.Query(r.Context(), `SELECT id::text,original_filename,mime_type,local_rel_path,thumb_rel_path,cloud_remote_path,size_bytes FROM cassetto_items WHERE workspace_id=$1 AND (id=ANY($2::text[]::uuid[]) OR album_id=nullif($3,'')::uuid) ORDER BY id`, ws(r), ids, s.Album)
	if err != nil {
		return nil, err
	}
	files, err := pgx.CollectRows(rows, pgx.RowToStructByPos[resource])
	if err == nil && (len(files) == 0 || (s.Album == "" && len(files) != len(ids))) {
		err = pgx.ErrNoRows
	}
	return files, err
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("/\\:*?\"<>|", r) {
			return '_'
		}
		return r
	}, s)
	return strings.Trim(s, ". ")
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	c, ok := h.verify(r.PathValue("ticket"), ws(r), strings.HasPrefix(r.URL.Path, base+"zip/"), time.Now())
	if !ok {
		httpx.Error(w, 403, "invalid or expired ticket")
		return
	}
	files, err := h.resources(r, c.selection)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if c.Op == "zip" {
		h.archive(w, r, files)
		return
	}
	f := files[0]
	if c.Op == "thumb" {
		if f.Thumb == "" {
			httpx.Error(w, 404, "no thumbnail")
			return
		}
		f.Local, f.Mime, f.Remote = f.Thumb, "image/jpeg", ""
	} else {
		h.touch(r, f.ID)
	}
	disposition := "attachment"
	switch f.Mime {
	case "image/jpeg", "image/png", "image/gif", "image/heic", "image/webp", "video/mp4", "video/quicktime", "video/webm":
		disposition = "inline"
	default:
		f.Mime = "application/octet-stream"
	}
	w.Header().Set("Content-Type", f.Mime)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": safeName(f.Name)}))
	if f.Local != "" {
		src, e := os.Open(filepath.Join(h.dir, f.Local))
		if e == nil {
			defer src.Close()
			http.ServeContent(w, r, f.Name, time.Time{}, src)
			return
		}
	}
	if f.Remote == "" {
		httpx.Error(w, 404, "file unavailable")
		return
	}
	// Safari probes video endpoints with a two-byte range before playback.
	w.Header().Set("Accept-Ranges", "bytes")
	start, count := int64(0), f.Size
	if raw := r.Header.Get("Range"); raw != "" {
		var valid bool
		start, count, valid = byteRange(raw, f.Size)
		if !valid {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", f.Size))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+count-1, f.Size))
		w.Header().Set("Content-Length", fmt.Sprint(count))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", fmt.Sprint(count))
	}
	if r.Method != "HEAD" && h.cat(r.Context(), f.Remote, w, start, count) != nil {
		panic(http.ErrAbortHandler)
	}
}

func byteRange(raw string, size int64) (int64, int64, bool) {
	value, ok := strings.CutPrefix(raw, "bytes=")
	left, right, split := strings.Cut(value, "-")
	if !ok || !split || size <= 0 {
		return 0, 0, false
	}
	if left == "" {
		n, e := strconv.ParseInt(right, 10, 64)
		n = min(n, size)
		return size - n, n, e == nil && n > 0
	}
	start, e := strconv.ParseInt(left, 10, 64)
	if e != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end := size - 1
	if right != "" {
		n, e := strconv.ParseInt(right, 10, 64)
		if e != nil || n < start {
			return 0, 0, false
		}
		end = min(end, n)
	}
	return start, end - start + 1, true
}

func (h *Handler) touch(r *http.Request, id string) {
	_, _ = h.db.Exec(r.Context(), "UPDATE cassetto_items SET last_accessed_at=now() WHERE id=$1 AND workspace_id=$2", id, ws(r))
}

func (h *Handler) archive(w http.ResponseWriter, r *http.Request, files []resource) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=cassetto.zip")
	if r.Method == "HEAD" {
		return
	}
	z := zip.NewWriter(w)
	for i, f := range files {
		h.touch(r, f.ID)
		dst, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%04d_%s", i+1, safeName(f.Name)), Method: zip.Store})
		if err != nil || h.copyFile(r, dst, f) != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if z.Close() != nil {
		panic(http.ErrAbortHandler)
	}
}

func (h *Handler) copyFile(r *http.Request, dst io.Writer, f resource) error {
	if f.Local != "" {
		src, err := os.Open(filepath.Join(h.dir, f.Local))
		if err == nil {
			defer src.Close()
			n, e := io.Copy(dst, src)
			if n != f.Size {
				return io.ErrUnexpectedEOF
			}
			return e
		}
	}
	if f.Remote == "" {
		return errors.New("missing original")
	}
	return h.cat(r.Context(), f.Remote, dst, 0, f.Size)
}
