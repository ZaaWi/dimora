package cassetto

import (
	"context"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

func (h *Handler) queueThumb() {
	select {
	case h.thumbs <- struct{}{}:
	default:
	}
}

// A single worker drains a persistent queue. Skip malformed images without blocking later photos.
func (h *Handler) thumbnailWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.thumbs:
		}
		after := ""
		for {
			var id, owner, local string
			err := h.db.QueryRow(ctx, `SELECT id::text,workspace_id::text,local_rel_path FROM cassetto_items WHERE mime_type='image/jpeg' AND thumb_rel_path='' AND local_rel_path<>'' AND id>coalesce(nullif($1,'')::uuid,'00000000-0000-0000-0000-000000000000') ORDER BY id LIMIT 1`, after).Scan(&id, &owner, &local)
			if err != nil {
				break
			}
			after = id
			h.thumbnail(ctx, id, owner, local)
		}
	}
}

func (h *Handler) thumbnail(ctx context.Context, id, owner, local string) {
	src, err := os.Open(filepath.Join(h.dir, local))
	if err != nil {
		return
	}
	defer src.Close()
	c, err := jpeg.DecodeConfig(src)
	if err != nil || c.Width*c.Height > 50_000_000 {
		return
	}
	if _, err = src.Seek(0, 0); err != nil {
		return
	}
	img, err := jpeg.Decode(src)
	if err != nil {
		return
	}
	edge := max(360, c.Width, c.Height)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, c.Width*360/edge), max(1, c.Height*360/edge)))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	rel := filepath.Join("thumbs", owner, id+".jpg")
	path := filepath.Join(h.dir, rel)
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	f, err := os.CreateTemp(filepath.Join(h.dir, "tmp"), "thumb-")
	if err != nil {
		return
	}
	defer h.unlink(f.Name())
	err = jpeg.Encode(guarded{h, f}, dst, &jpeg.Options{Quality: 78})
	if f.Close() != nil || err != nil || os.Rename(f.Name(), path) != nil {
		return
	}
	tag, err := h.db.Exec(ctx, "UPDATE cassetto_items SET thumb_rel_path=$2 WHERE id=$1", id, rel)
	if err != nil || tag.RowsAffected() == 0 {
		h.unlink(path)
	}
}
