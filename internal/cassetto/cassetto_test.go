package cassetto

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"home-keep/internal/auth"
)

func TestPersonalOnly(t *testing.T) {
	m := http.NewServeMux()
	h := &Handler{}
	h.Register(m, auth.NewHandler(nil, true))
	for _, path := range []string{"summary", "items", "items/upload", "albums", "tickets", "zip", "media/fake", "zip/fake", "items/foo"} {
		for _, method := range []string{"GET", "POST", "PATCH", "DELETE"} {
			w := httptest.NewRecorder()
			m.ServeHTTP(w, httptest.NewRequest(method, base+path, nil))
			if w.Code != 401 || w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal(method, path, w.Code)
			}
		}
	}
}

func TestWindow(t *testing.T) {
	c := config{Connected: true, Enabled: true, Zone: "Africa/Tripoli", Start: "02:15", End: "07:00"}
	for _, tc := range []struct {
		hour, min int
		allowed   bool
	}{{0, 14, false}, {0, 15, true}, {4, 59, true}, {5, 0, false}} {
		now := time.Date(2026, 1, 2, tc.hour, tc.min, 0, 0, time.UTC)
		end, ok := c.until(now, false)
		if ok != tc.allowed || ok && end.Hour() != 5 {
			t.Fatal(tc, end, ok)
		}
	}
	c.Start = "23:00"
	if _, ok := c.until(time.Date(2026, 1, 1, 22, 1, 0, 0, time.UTC), false); !ok {
		t.Fatal("overnight")
	}
	c.Enabled = false
	if _, ok := c.until(time.Now(), false); ok {
		t.Fatal("disabled")
	}
	if _, ok := c.until(time.Now(), true); !ok {
		t.Fatal("manual")
	}
	c.Connected = false
	if _, ok := c.until(time.Now(), true); ok {
		t.Fatal("disconnected")
	}
}

func TestTickets(t *testing.T) {
	h := Handler{secret: random(32)}
	now := time.Now()
	for _, op := range []string{"thumb", "stream", "zip"} {
		zip := op == "zip"
		raw := h.sign(claims{"alice", now.Add(lifetime).Unix(), selection{Op: op, Target: "a"}})
		if c, ok := h.verify(raw, "alice", zip, now); !ok || c.Target != "a" {
			t.Fatal(op)
		}
		for _, tc := range []struct {
			token, ws string
			zip       bool
			at        time.Time
		}{{raw + "x", "alice", zip, now}, {raw, "bob", zip, now}, {raw, "alice", !zip, now}, {raw, "alice", zip, now.Add(lifetime)}} {
			if _, ok := h.verify(tc.token, tc.ws, tc.zip, tc.at); ok {
				t.Fatal(tc)
			}
		}
	}
}

func TestDigest(t *testing.T) {
	for range 2 {
		var buf bytes.Buffer
		sum, n, e := digest(&buf, strings.NewReader("abc"))
		if sum != fmt.Sprintf("%x", sha256.Sum256([]byte("abc"))) || n != 3 || e != nil || buf.String() != "abc" {
			t.Fatal(sum, n, e)
		}
	}
}

func TestCryptTransfer(t *testing.T) {
	if _, e := exec.LookPath("rclone"); e != nil {
		t.Skip("rclone unavailable")
	}
	root := t.TempDir()
	h := Handler{secret: random(32), dir: root}
	os.Mkdir(filepath.Join(root, "tmp"), 0700)
	local := filepath.Join(root, "original")
	os.WriteFile(local, []byte("original"), 0600)
	obscure := exec.Command("rclone", "obscure", "-")
	obscure.Stdin = bytes.NewReader([]byte(fmt.Sprintf("%x", random(32))))
	password, err := obscure.Output()
	if err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf("[cassetto-crypt]\ntype = crypt\nremote = %s/cloud\npassword = %s", root, password)
	if !cryptConfig(raw) {
		t.Fatal("config")
	}
	a, _ := h.aead()
	c := config{encrypted: a.Seal(nil, nil, []byte(raw), nil)}
	var temp string
	err = h.withConfig(c, func(path string) error {
		temp = path
		info, e := os.Stat(path)
		if e != nil || info.Mode().Perm() != 0600 {
			t.Fatal("permissions")
		}
		return h.transfer(context.Background(), path, 1500, local, "cassetto-crypt:owner", "id_photo.jpg")
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(temp); !os.IsNotExist(err) {
		t.Fatal("config cleanup")
	}
}

func TestWatermark(t *testing.T) {
	dir := t.TempDir()
	h := Handler{capacity: 10000, dir: dir, uploads: make(chan struct{}, 1)}
	file, e := os.CreateTemp(dir, "test-")
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	g := guarded{&h, file}
	if n, e := g.Write(make([]byte, 8500)); n != 8500 || e != nil {
		t.Fatal(n, e)
	}
	if n, e := g.Write([]byte{1}); n != 0 || e != full {
		t.Fatal(n, e)
	}
	w := httptest.NewRecorder()
	h.upload(w, httptest.NewRequest("POST", base+"items/upload", nil))
	if w.Code != 507 {
		t.Fatal(w.Code)
	}
}

func TestOpsGuard(t *testing.T) {
	h := Handler{hosts: []string{"svc:8080"}, token: "test"}
	m := http.NewServeMux()
	h.registerOps(m)
	for _, tt := range []struct{ host, token string }{{"svc:8080", ""}, {"public", "Bearer test"}, {"svc:8080", "Bearer invalid"}} {
		r := httptest.NewRequest("GET", "http://"+tt.host+ops+"config", nil)
		r.Header.Set("Authorization", tt.token)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal("ops guard")
		}
	}
}

func TestStreamingExceptions(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "media/ticket", true}, {"GET", "zip/ticket", true}, {"POST", "items/upload", true},
		{"GET", "summary", false}, {"GET", "items/upload", false}, {"POST", "zip", false}, {"POST", "media/ticket", false},
	} {
		if Streaming(httptest.NewRequest(tc.method, base+tc.path, nil)) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestRanges(t *testing.T) {
	for _, tc := range []struct {
		value          string
		offset, length int64
		valid          bool
	}{
		{"bytes=0-1", 0, 2, true}, {"bytes=9-", 9, 1, true}, {"bytes=-4", 6, 4, true}, {"bytes=9-20", 9, 1, true}, {"bytes=10-", 0, 0, false}, {"bytes=5-4", 0, 0, false},
	} {
		if start, count, ok := byteRange(tc.value, 10); ok != tc.valid || start != tc.offset || count != tc.length {
			t.Fatal(tc)
		}
	}
}

func TestMetadataLimits(t *testing.T) {
	note := " " + strings.Repeat("界", 1000) + " "
	tags, ok := normalize([]string{" ReceiptS ", "receipts", "a_2-"}, &note)
	if !ok || strings.Join(tags, ",") != "receipts,a_2-" || len(note) != 3000 {
		t.Fatal(tags, ok)
	}
	note += "x"
	if _, ok := normalize(nil, &note); ok {
		t.Fatal("long note accepted")
	}
	var many []string
	for v := 'a'; v <= 'u'; v++ {
		many = append(many, string(v))
	}
	for _, tags := range [][]string{many, {"a b"}, {""}, {strings.Repeat("a", 33)}, {"é"}} {
		if _, ok := normalize(tags, nil); ok {
			t.Fatal(tags)
		}
	}
}

func TestStagingAvailable(t *testing.T) {
	for _, tc := range []struct{ used, free, want int64 }{{30, 100, 70}, {30, 42, 42}, {100, 30, 0}, {110, 30, 0}, {20, -1, 0}} {
		if got := stagingAvailable(100, tc.used, tc.free); got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
}
