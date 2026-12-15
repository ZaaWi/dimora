package cassetto

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise real blocking reads with a shorter clock than the production socket.
type uploadResponse struct {
	*httptest.ResponseRecorder
	conn      net.Conn
	deadlines chan time.Time
}

const testIdle = 500 * time.Millisecond

func (w *uploadResponse) SetReadDeadline(deadline time.Time) error {
	w.deadlines <- deadline
	return w.conn.SetReadDeadline(time.Now().Add(testIdle))
}

func uploadHandler(t *testing.T) *Handler {
	t.Helper()
	h := &Handler{dir: t.TempDir(), capacity: 10 << 20, uploads: make(chan struct{}, uploadSlots)}
	if err := os.Mkdir(filepath.Join(h.dir, "tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	return h
}

func streamUpload(t *testing.T, h *Handler) (net.Conn, *uploadResponse, <-chan struct{}) {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	if err := client.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	w := &uploadResponse{httptest.NewRecorder(), server, make(chan time.Time, 64)}
	r := httptest.NewRequest("POST", base+"upload", server)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		h.upload(w, r)
	}()
	select {
	case d := <-w.deadlines:
		if left := time.Until(d); left < 59*time.Second || left > 60*time.Second {
			t.Fatalf("initial deadline %v", left)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("upload did not acquire slot")
	}
	return client, w, done
}

const fileStart = "--test\r\nContent-Disposition: form-data; name=\"file\"; filename=\"clip.mp4\"\r\n\r\n"

func TestUploadSlidingDeadline(t *testing.T) {
	h := uploadHandler(t)
	client, w, done := streamUpload(t, h)
	start := time.Now()
	for i := 0; i < 5; i++ {
		if i > 0 {
			time.Sleep(testIdle / 3)
		}
		chunk := strings.Repeat("a", 1024)
		if i == 0 {
			chunk = fileStart + chunk
		}
		before := time.Now()
		if _, err := io.WriteString(client, chunk); err != nil {
			t.Fatal(err)
		}
		select {
		case d := <-w.deadlines:
			if d.Before(before.Add(60*time.Second)) || d.After(time.Now().Add(60*time.Second)) {
				t.Fatalf("deadline %v", d)
			}
		case <-time.After(testIdle):
			t.Fatal("missing renewal")
		}
	}
	if time.Since(start) <= testIdle {
		t.Fatal("stream did not span initial deadline")
	}
	client.Close()
	<-done
	if len(w.deadlines) != 0 {
		t.Fatal("empty read renewed deadline")
	}
}

func TestStalledUploadsReleaseBothSlots(t *testing.T) {
	h := uploadHandler(t)
	first, w1, done1 := streamUpload(t, h)
	_, w2, done2 := streamUpload(t, h)
	if len(h.uploads) != 2 || cap(h.uploads) != 2 {
		t.Fatal("expected two active slots")
	}
	if _, err := io.WriteString(first, fileStart+strings.Repeat("x", 1024)); err != nil {
		t.Fatal(err)
	}
	for _, done := range []<-chan struct{}{done1, done2} {
		select {
		case <-done:
		case <-time.After(3 * testIdle):
			t.Fatal("stalled upload kept its slot")
		}
	}
	if len(h.uploads) != 0 || w1.Code != 400 || w2.Code != 400 {
		t.Fatalf("slots %d, responses %d, %d", len(h.uploads), w1.Code, w2.Code)
	}
	if files, err := os.ReadDir(filepath.Join(h.dir, "tmp")); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestFailedWriteReleasesReservation(t *testing.T) {
	h := uploadHandler(t)
	f, err := os.CreateTemp(filepath.Join(h.dir, "tmp"), "upload-")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = (guarded{h, f}).Write([]byte("test")); err == nil {
		t.Fatal("write to closed file succeeded")
	}
	if h.used != 0 || h.staged != 0 || h.pending != 0 {
		t.Fatal("leaked write reservation")
	}
}

func TestBlockedWriteDoesNotBlockSpace(t *testing.T) {
	h := uploadHandler(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	const size = 2 << 20 // larger than the pipe, so Write waits for a reader
	written := make(chan error, 1)
	go func() {
		_, err := (guarded{h, writer}).Write(make([]byte, size))
		written <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for {
		if h.disk.TryLock() {
			pending := h.pending
			h.disk.Unlock()
			if pending == size {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("could not observe reservation while write blocked")
		case err := <-written:
			t.Fatalf("expected a blocked write, got %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	_, free, _, err := h.space()
	if err != nil || free != h.capacity-size {
		t.Fatalf("reserved space: free=%d err=%v", free, err)
	}
	if _, err := io.CopyN(io.Discard, reader, size); err != nil {
		t.Fatal(err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if h.pending != 0 || h.used != size {
		t.Fatal("write reservation was not reconciled")
	}
}

func TestEmptyUpload(t *testing.T) {
	h := uploadHandler(t)
	r := httptest.NewRequest("POST", base+"upload", strings.NewReader(fileStart+"\r\n--test--\r\n"))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	w := httptest.NewRecorder()
	h.upload(w, r)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "empty file cannot be uploaded") {
		t.Fatal(w.Code, w.Body.String())
	}
	if files, err := os.ReadDir(filepath.Join(h.dir, "tmp")); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestUploadIntegrity(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	truncated := pngData.String()[:pngData.Len()-10]
	valid := fmt.Sprintf("%x", sha256.Sum256([]byte(truncated)))
	for _, tc := range []struct {
		name, body, mime, header string
		status                   int
		message                  string
	}{
		{"invalid", "abc", "text/plain", strings.Repeat("g", 64), 400, "invalid X-File-Sha256"},
		{"empty header", "abc", "text/plain", "", 400, "invalid X-File-Sha256"},
		{"mismatch", "abc", "text/plain", strings.Repeat("0", 64), 422, "upload checksum mismatch — file corrupted in transit"},
		{"matching digest reaches image validation", truncated, "image/png", valid, 422, "truncated or unreadable media"},
		{"uppercase", truncated, "image/png", strings.ToUpper(valid), 422, "truncated or unreadable media"},
		{"truncated movie", "broken", "video/mp4", "absent", 422, "truncated or unreadable media"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := uploadHandler(t)
			start := strings.TrimSuffix(fileStart, "\r\n") + "Content-Type: " + tc.mime + "\r\n\r\n"
			r := httptest.NewRequest("POST", base+"upload", strings.NewReader(start+tc.body+"\r\n--test--\r\n"))
			r.Header.Set("Content-Type", "multipart/form-data; boundary=test")
			if tc.header != "absent" {
				r.Header.Set("X-File-Sha256", tc.header)
			}
			w := httptest.NewRecorder()
			h.upload(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.message) {
				t.Fatal(w.Code, w.Body.String())
			}
			if files, err := os.ReadDir(filepath.Join(h.dir, "tmp")); err != nil || len(files) != 0 || h.used != 0 || h.staged != 0 {
				t.Fatal("leaked upload", files, err)
			}
		})
	}
}
