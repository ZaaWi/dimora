package cassetto

import (
	"context"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

func (h *Handler) queueThumb() {
	select {
	case h.thumbs <- struct{}{}:
	default:
	}
}

// A single worker drains a persistent queue. Skip malformed files without blocking later items.
func (h *Handler) thumbnailWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.thumbs:
		}
		after := ""
		for {
			var id, owner, local, kind string
			err := h.db.QueryRow(ctx, `SELECT id::text,workspace_id::text,local_rel_path,media_kind FROM cassetto_items
 WHERE (mime_type IN ('image/jpeg','image/png','image/gif','image/webp')
 OR (media_kind='video' AND mime_type IN ('video/quicktime','video/mp4','video/webm','video/x-m4v')))
 AND thumb_rel_path='' AND local_rel_path<>'' AND id>coalesce(nullif($1,'')::uuid,'00000000-0000-0000-0000-000000000000') ORDER BY id LIMIT 1`, after).Scan(&id, &owner, &local, &kind)
			if err != nil {
				break
			}
			after = id
			h.decode.Lock()
			h.thumbnail(ctx, id, owner, local, kind)
			h.decode.Unlock()
		}
	}
}

func imageThumb(srcPath string, out guarded) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	c, _, err := image.DecodeConfig(src)
	if err != nil || c.Width < 1 || c.Height < 1 || int64(c.Width)*int64(c.Height) > 50_000_000 {
		return image.ErrFormat
	}
	if _, err = src.Seek(0, 0); err != nil {
		return err
	}
	img, _, err := image.Decode(src)
	if err != nil {
		return err
	}
	edge := max(360, c.Width, c.Height)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, c.Width*360/edge), max(1, c.Height*360/edge)))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{0xf4, 0xf5, 0xf7, 255}), image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Over, nil)
	return jpeg.Encode(out, dst, &jpeg.Options{Quality: 78})
}

// Pipe into the same guarded temporary file as image thumbnails so concurrent
// uploads see the reservation before each write, including on failed decodes.
func videoThumb(ctx context.Context, src string, out guarded) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, seek := range []string{"1", "0"} {
		cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
			"-threads", "1", "-ss", seek, "-protocol_whitelist", "file", "-format_whitelist", "mov,matroska,webm", "-i", src,
			"-frames:v", "1", "-vf", "scale=360:360:force_original_aspect_ratio=decrease", "-q:v", "5", "-f", "mjpeg", "pipe:1")
		cmd.Stdout = out
		err := cmd.Run()
		info, statErr := out.f.Stat()
		if statErr != nil {
			return statErr
		}
		if info.Size() > 0 || ctx.Err() != nil || errors.Is(err, full) {
			return err
		}
		if seek == "0" && err != nil {
			return err
		}
	}
	return image.ErrFormat
}

func (h *Handler) thumbnail(ctx context.Context, id, owner, local, kind string) {
	rel := filepath.Join("thumbs", owner, id+".jpg")
	path := filepath.Join(h.dir, rel)

	f, err := os.CreateTemp(filepath.Join(h.dir, "tmp"), "thumb-")
	if err != nil {
		return
	}
	defer h.unlink(f.Name())
	src := filepath.Join(h.dir, local)
	if kind == "video" {
		err = videoThumb(ctx, src, guarded{h, f})
	} else {
		err = imageThumb(src, guarded{h, f})
	}
	if f.Close() != nil || err != nil {
		return
	}
	h.files.RLock()
	defer h.files.RUnlock()
	if !h.workspaceExists(ctx, owner) || os.MkdirAll(filepath.Dir(path), 0700) != nil || os.Rename(f.Name(), path) != nil {
		return
	}
	tag, err := h.db.Exec(ctx, "UPDATE cassetto_items SET thumb_rel_path=$2 WHERE id=$1", id, rel)
	if err != nil || tag.RowsAffected() == 0 {
		h.unlink(path)
	}
}
