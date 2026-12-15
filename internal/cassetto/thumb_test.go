package cassetto

import (
	"errors"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestVideoThumb(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	for _, duration := range []string{"2", "0.2"} {
		t.Run(duration, func(t *testing.T) {
			h := uploadHandler(t)
			src := filepath.Join(h.dir, "clip.bin")
			if b, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "color=blue:size=640x320:duration="+duration, "-c:v", "mpeg4", "-f", "mov", src).CombinedOutput(); err != nil {
				t.Fatal(err, string(b))
			}
			clip, err := os.Open(src)
			if err != nil {
				t.Fatal(err)
			}
			defer clip.Close()
			if !h.readableMedia(t.Context(), clip, "video") {
				t.Fatal("valid movie rejected")
			}
			f, err := os.CreateTemp(filepath.Join(h.dir, "tmp"), "thumb-")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := videoThumb(t.Context(), src, guarded{h, f}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			img, err := jpeg.Decode(f)
			if err != nil || img.Bounds().Dx() != 360 || img.Bounds().Dy() != 180 {
				t.Fatal("invalid poster", err)
			}
			if h.used == 0 || h.staged != 0 || h.pending != 0 {
				t.Fatal("incorrect poster accounting")
			}
			blocked, err := os.CreateTemp(filepath.Join(h.dir, "tmp"), "thumb-")
			if err != nil {
				t.Fatal(err)
			}
			defer blocked.Close()
			h.capacity = h.used
			if err := videoThumb(t.Context(), src, guarded{h, blocked}); !errors.Is(err, full) {
				t.Fatal("expected disk limit", err)
			}
		})
	}
}
