package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/cassetto"
	"home-keep/internal/chores"
	"home-keep/internal/db"
	"home-keep/internal/governance"
	"home-keep/internal/inventory"
	"home-keep/internal/vitals"
)

func TestPostgresCassettoDedupSharingAndLRU(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is unset")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pool := migrationTestPool(t, ctx, dsn)
	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("CASSETTO_DATA_DIR", dir)
	t.Setenv("CASSETTO_OPS_HOSTS", "ops")
	t.Setenv("CASSETTO_OPS_TOKEN", "test")
	const secret = "test secret for signed http downloads"
	h, err := cassetto.New(ctx, pool, secret)
	if err != nil {
		t.Fatal(err)
	}
	store, err := auth.NewStore(pool, secret)
	if err != nil {
		t.Fatal(err)
	}
	policy := &governance.Cache{DB: pool}
	router := New(Options{Policy: policy, Cassetto: h, PublicHost: "home-keep.pi"}, auth.NewHandler(store, true).PublicRegistration(true), botany.NewHandler(nil, nil), inventory.NewHandler(nil), chores.NewHandler(nil), vitals.NewHandler(nil))
	const root = "/api/v1/cassetto/"
	call := func(method, path, token, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := apiRequest(router, method, path, token, body)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	register := func(name string) string {
		return call("POST", "/api/v1/auth/register", "", fmt.Sprintf(`{"username":"%s","password":"a test password"}`, name), 201).Result().Cookies()[0].Value
	}
	alice, bob := register("alice"), register("bob")
	upload := func(token, value string, status int) string {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		p, _ := m.CreateFormFile("file", "photo.txt")
		io.WriteString(p, value)
		m.Close()
		r := httptest.NewRequest("POST", "http://home-keep.pi"+root+"items/upload", &b)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		var result struct {
			Duplicate bool
			Item      struct{ ID string }
		}
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Duplicate != (status == 200) {
			t.Fatalf("upload %d: %s", w.Code, w.Body)
		}
		return result.Item.ID
	}
	first := upload(alice, "abc", 201)
	if upload(alice, "abc", 200) != first || upload(bob, "abc", 201) == first {
		t.Fatal("dedup isolation")
	}
	second := upload(alice, "xyz", 201)
	call("GET", root+"summary", alice, "", 200)
	call("GET", root+"items?media_kind=document", alice, "", 200)
	var album struct{ ID string }
	json.Unmarshal(call("POST", root+"albums", alice, `{"name":"Trip"}`, 201).Body.Bytes(), &album)
	call("GET", root+"albums", alice, "", 200)
	call("PATCH", root+"items/"+first, alice, `{"album_id":"`+album.ID+`"}`, 200)
	call("DELETE", root+"albums/"+album.ID, alice, "", 204)
	body := `{"op":"stream","target":"` + first + `"}`
	call("POST", root+"tickets", bob, body, 404)
	call("PATCH", root+"items/"+first, alice, `{"shared_with_home":true}`, 200)
	if !strings.Contains(call("GET", root+"items?scope=shared", bob, "", 200).Body.String(), first) {
		t.Fatal("missing shared item")
	}
	ticket := call("POST", root+"tickets", bob, body, 200)
	var link struct{ URL string }
	json.Unmarshal(ticket.Body.Bytes(), &link)
	call("GET", link.URL, "", "", 401)
	call("GET", link.URL, alice, "", 403)
	r := httptest.NewRequest("GET", "http://home-keep.pi"+link.URL, nil)
	r.AddCookie(ticket.Result().Cookies()[0])
	r.Header.Set("Range", "bytes=1-2")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "bc" {
		t.Fatalf("range %d", w.Code)
	}
	for _, allowed := range []bool{false, true} {
		if _, err := pool.Exec(ctx, "UPDATE user_app_permissions SET allowed=$1 WHERE app_key='cassetto' AND user_id=(SELECT id FROM users WHERE username='bob')", allowed); err != nil {
			t.Fatal(err)
		}
		policy.Invalidate()
		if !allowed {
			req := httptest.NewRequest("GET", "http://home-keep.pi"+link.URL, nil)
			req.AddCookie(ticket.Result().Cookies()[0])
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != 403 {
				t.Fatal("revoked cookie ticket", rec.Code)
			}
		}
	}
	call("PATCH", root+"items/"+first, alice, `{"shared_with_home":false}`, 200)
	call("GET", link.URL, bob, "", 404)
	json.Unmarshal(call("POST", root+"zip", alice, `{"item_ids":["`+first+`","`+second+`"]}`, 200).Body.Bytes(), &link)
	data := call("GET", link.URL, alice, "", 200).Body.Bytes()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 2 {
		t.Fatal("bad zip", err)
	}
	saved := false
	op := func(method, path, body string, status int) {
		r := httptest.NewRequest(method, "http://ops/api/internal/cassetto/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer test")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if method == "GET" && (!strings.Contains(w.Body.String(), fmt.Sprintf(`"has_saved_remote":%t`, saved)) || strings.Contains(w.Body.String(), "rclone_conf")) {
			t.Fatal("invalid remote status")
		}
		if w.Code != status || strings.Contains(w.Body.String(), "photo.txt") || strings.Contains(w.Body.String(), "[cassetto-crypt]") {
			t.Fatalf("ops %s: %d", path, w.Code)
		}
	}
	op("GET", "status", "", 200)
	op("GET", "config", "", 200)
	if _, err := pool.Exec(ctx, "UPDATE cassetto_ops_config SET encrypted_rclone_conf='sample'"); err != nil {
		t.Fatal(err)
	}
	saved = true
	op("GET", "status", "", 200)
	op("GET", "config", "", 200)
	op("PUT", "config", `{"sync_enabled":false}`, 200)
	var oldest, newest string
	for i, id := range []string{first, second} {
		path := &oldest
		if i == 1 {
			path = &newest
		}
		if err := pool.QueryRow(ctx, "UPDATE cassetto_items SET sync_state='synced',cloud_remote_path='verified',last_accessed_at=$2 WHERE id=$1 RETURNING local_rel_path", id, time.Unix(int64(i), 0)).Scan(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE cassetto_ops_config SET hot_cache_cap_bytes=6"); err != nil {
		t.Fatal(err)
	}
	op("POST", "actions", `{"action":"evict_cache"}`, 202)
	for deadline := time.Now().Add(3 * time.Second); ; {
		if _, e := os.Stat(filepath.Join(dir, oldest)); os.IsNotExist(e) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("oldest not evicted")
		}
		time.Sleep(time.Millisecond * 10)
	}
	if _, err := os.Stat(filepath.Join(dir, newest)); err != nil {
		t.Fatal("newest evicted")
	}

	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 720, 360)), nil); err != nil {
		t.Fatal(err)
	}
	photoID := upload(alice, photo.String(), 201)
	var pngData, gifData bytes.Buffer
	transparent := image.NewNRGBA(image.Rect(0, 0, 20, 40))
	if err := png.Encode(&pngData, transparent); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gifData, transparent, nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoEAAIAAgA0JaQAA3AA/vuUAAA=")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id            string
		width, height int
		alpha         bool
	}{
		{photoID, 360, 180, false}, {upload(alice, pngData.String(), 201), 20, 40, true},
		{upload(alice, gifData.String(), 201), 20, 40, false}, {upload(alice, string(webp), 201), 4, 2, false},
	} {
		var thumb string
		for deadline := time.Now().Add(5 * time.Second); thumb == ""; {
			if err := pool.QueryRow(ctx, "SELECT thumb_rel_path FROM cassetto_items WHERE id=$1", tc.id).Scan(&thumb); err != nil {
				t.Fatal(err)
			}
			if time.Now().After(deadline) {
				t.Fatal("thumbnail not generated", tc.width)
			}
			time.Sleep(10 * time.Millisecond)
		}
		json.Unmarshal(call("POST", root+"tickets", alice, `{"op":"thumb","target":"`+tc.id+`"}`, 200).Body.Bytes(), &link)
		res := call("GET", link.URL, alice, "", 200)
		img, err := jpeg.Decode(res.Body)
		if err != nil || res.Header().Get("Content-Type") != "image/jpeg" || img.Bounds().Dx() != tc.width || img.Bounds().Dy() != tc.height {
			t.Fatal("invalid JPEG thumbnail", tc.width, err)
		}
		if tc.alpha {
			r, g, b, _ := img.At(0, 0).RGBA()
			if r>>8 < 240 || g>>8 < 240 || b>>8 < 240 || r>>8 > 249 {
				t.Fatal("expected neutral background")
			}
		}
	}
	if _, err := exec.LookPath("rclone"); err != nil {
		return
	}
	// A disposable local crypt remote exercises the exact production command chain.
	password := make([]byte, 32)
	rand.Read(password)
	obscure := exec.Command("rclone", "obscure", "-")
	obscure.Stdin = strings.NewReader(fmt.Sprintf("%x", password))
	key, err := obscure.Output()
	if err != nil {
		t.Fatal(err)
	}
	conf := fmt.Sprintf("[cassetto-crypt]\ntype = crypt\nremote = %s/cloud\npassword = %s", t.TempDir(), key)
	payload, _ := json.Marshal(map[string]any{"rclone_conf": conf, "hot_cache_cap_gb": 0})
	op("PUT", "config", string(payload), 200)
	op("GET", "config", "", 200)
	op("POST", "actions", `{"action":"sync_now"}`, 202)
	for deadline := time.Now().Add(10 * time.Second); ; {
		var state string
		if err := pool.QueryRow(ctx, "SELECT sync_state FROM cassetto_items WHERE id=$1", photoID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state == "cloud_only" {
			break
		}
		if state == "error" || time.Now().After(deadline) {
			t.Fatal("sync state", state)
		}
		time.Sleep(25 * time.Millisecond)
	}
	for _, operation := range []string{"thumb", "stream"} {
		json.Unmarshal(call("POST", root+"tickets", alice, `{"op":"`+operation+`","target":"`+photoID+`"}`, 200).Body.Bytes(), &link)
		restored := call("GET", link.URL, alice, "", 200).Body.Bytes()
		if operation == "thumb" {
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(restored))
			if err != nil || cfg.Width != 360 || cfg.Height != 180 {
				t.Fatal("thumbnail dimensions")
			}
		} else if !bytes.Equal(photo.Bytes(), restored) {
			t.Fatal("cloud original mismatch")
		}
	}

	probe := httptest.NewRequest("GET", "http://home-keep.pi"+link.URL, nil)
	probe.Header.Set("Authorization", "Bearer "+alice)
	probe.Header.Set("Range", "bytes=1-2")
	part := httptest.NewRecorder()
	router.ServeHTTP(part, probe)
	if part.Code != 206 || !bytes.Equal(part.Body.Bytes(), photo.Bytes()[1:3]) {
		t.Fatal("cloud range")
	}
}
