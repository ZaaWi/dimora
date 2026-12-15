package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	"slices"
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

func TestPostgresCassettoDedupIsolationAndLRU(t *testing.T) {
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
		m.WriteField("tags", " Trip,trip ")
		m.WriteField("note", " Archive ")
		m.Close()
		r := httptest.NewRequest("POST", "http://home-keep.pi"+root+"upload", &b)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("X-File-Sha256", fmt.Sprintf("%x", sha256.Sum256([]byte(value))))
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
	summary := call("GET", root+"summary", alice, "", 200).Body.String()
	if strings.Contains(summary, "server_disk") || !strings.Contains(summary, `"staging_used_bytes":9`) || !strings.Contains(summary, `"local_bytes":6`) {
		t.Fatal(summary)
	}

	var applied bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM schema_migrations WHERE version='migrations/009_cassetto_metadata.sql')").Scan(&applied); err != nil || !applied {
		t.Fatal("metadata migration", err)
	}
	check := func(query string, total int, expected string) {
		t.Helper()
		var page struct {
			Total int
			Items []struct{ ID string }
			Pages int `json:"total_pages"`
			Size  int `json:"page_size"`
		}
		raw := call("GET", root+"items?"+query, alice, "", 200).Body.Bytes()
		if json.Unmarshal(raw, &page) != nil || page.Total != total || page.Size < 1 || page.Size > 100 || page.Pages != (total+page.Size-1)/page.Size || expected != "" && (len(page.Items) != 1 || page.Items[0].ID != expected) {
			t.Fatalf("%s: %s", query, raw)
		}
	}
	check("storage=queued&kind=document&page_size=1&page=2", 2, first)
	check("tag=TRIP&q=arCH&page_size=101", 2, "")
	check("storage=cloud", 0, "")
	check("storage=server&page=4", 2, "")
	call("GET", root+"items?page=0", alice, "", 400)
	call("PATCH", root+"items/"+first, bob, `{"note":"forbidden"}`, 404)
	call("PATCH", root+"items/"+first, alice, `{"tags":["bad tag"]}`, 400)
	savedItem := call("PATCH", root+"items/"+first, alice, `{"note":" Invoice ","tags":[" Receipt ","RECEIPT"]}`, 200).Body.String()
	if !strings.Contains(savedItem, `"note":"Invoice"`) || !strings.Contains(savedItem, `"tags":["receipt"]`) {
		t.Fatal(savedItem)
	}
	check("q=voiCE", 1, first)
	check("q=CEIP", 1, first)
	batch := `{"item_ids":["` + first + `","` + second + `"],"add":[" Bill "],"remove":["trip"]}`
	call("POST", root+"items/batch-tags", alice, batch, 204)
	check("tag=bill", 2, "")
	check("tag=trip", 0, "")
	call("POST", root+"items/batch-tags", alice, strings.Replace(strings.Replace(batch, second, "11111111-1111-4111-8111-111111111111", 1), "Bill", "rollback", 1), 404)
	check("tag=rollback", 0, "")
	if !strings.Contains(call("GET", root+"summary", alice, "", 200).Body.String(), `"count":2`) {
		t.Fatal("tag counts")
	}

	type usage struct {
		Tag   string
		Count int
	}
	assertTags := func(token string, want ...usage) {
		t.Helper()
		var got []usage
		raw := call("GET", root+"tags", token, "", 200).Body.Bytes()
		if json.Unmarshal(raw, &got) != nil || got == nil || !slices.Equal(got, want) {
			t.Fatalf("tags %s, want %v", raw, want)
		}
	}
	assertTags(alice, usage{"bill", 2}, usage{"receipt", 1})
	call("PATCH", root+"tags/bill", alice, `{"tag":"bad tag"}`, 400)
	call("PATCH", root+"tags/bill", alice, `{"tag":" Receipt "}`, 204)
	assertTags(alice, usage{"receipt", 2})
	check("tag=receipt", 2, "")
	if strings.Contains(call("GET", root+"items?id="+first, alice, "", 200).Body.String(), `"receipt","receipt"`) {
		t.Fatal("duplicate after merge")
	}
	call("PATCH", root+"tags/receipt", alice, `{"tag":"trip"}`, 204)
	call("DELETE", root+"tags/trip", alice, "", 204)
	assertTags(alice)
	assertTags(bob, usage{"trip", 1})
	check("q=Invoice", 1, first)
	var album struct{ ID string }
	json.Unmarshal(call("POST", root+"albums", alice, `{"name":"Trip"}`, 201).Body.Bytes(), &album)
	call("GET", root+"albums", alice, "", 200)
	call("PATCH", root+"items/"+first, alice, `{"album_id":"`+album.ID+`"}`, 200)
	check("album_id="+album.ID, 1, first)
	call("DELETE", root+"albums/"+album.ID, alice, "", 204)
	body := `{"op":"stream","target":"` + first + `"}`
	call("POST", root+"tickets", bob, body, 404)
	call("PATCH", root+"items/"+first, alice, `{"shared_with_home":true}`, 200)
	call("GET", root+"items?scope=shared", bob, "", 400)
	call("POST", root+"tickets", bob, body, 404)
	ticket := call("POST", root+"tickets", alice, body, 200)
	var link struct{ URL string }
	json.Unmarshal(ticket.Body.Bytes(), &link)
	call("GET", link.URL, "", "", 401)
	call("GET", link.URL, bob, "", 403)
	r := httptest.NewRequest("GET", "http://home-keep.pi"+link.URL, nil)
	r.AddCookie(ticket.Result().Cookies()[0])
	r.Header.Set("Range", "bytes=1-2")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "bc" {
		t.Fatalf("range %d", w.Code)
	}
	for _, allowed := range []bool{false, true} {
		if _, err := pool.Exec(ctx, "UPDATE user_app_permissions SET allowed=$1 WHERE app_key='cassetto' AND user_id=(SELECT id FROM users WHERE username='alice')", allowed); err != nil {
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
	call("GET", link.URL, bob, "", 403)
	json.Unmarshal(call("POST", root+"zip", alice, `{"item_ids":["`+first+`","`+second+`"]}`, 200).Body.Bytes(), &link)
	data := call("GET", link.URL, alice, "", 200).Body.Bytes()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 2 {
		t.Fatal("bad zip", err)
	}
	saved := false
	op := func(method, path, body string, status int) []byte {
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
		return w.Body.Bytes()
	}
	if !bytes.Contains(op("GET", "status", "", 200), []byte(`"recent_runs":[]`)) {
		t.Fatal("missing empty run history")
	}
	op("POST", "verify", "", 503)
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

	check("storage=cloud", 2, "")
	check("storage=server", 1, second)
	check("storage=queued", 0, "")
	stats := call("GET", root+"summary", alice, "", 200).Body.String()
	for _, part := range []string{`"cloud_bytes":6`, `"local_items":1`, `"queued_items":0`, `"staging_used_bytes":6`, `"staging_available_bytes":0`, `"hot_cache_cap_bytes":6`} {
		if !strings.Contains(stats, part) {
			t.Fatal(stats)
		}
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
	// Stage a lower UUID after the first transfer, behind the worker's cursor.
	if err := os.WriteFile(filepath.Join(dir, "late.bin"), []byte("late"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
        INSERT INTO cassetto_sync_runs(trigger,status,started_at,finished_at)
        SELECT 'scheduled','ok',now()-i*interval '1 minute',now() FROM generate_series(1,100) i;
        CREATE FUNCTION stage_late() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN
            INSERT INTO cassetto_items(id,workspace_id,original_filename,mime_type,media_kind,size_bytes,sha256,local_rel_path)
            VALUES ('00000000-0000-0000-0000-000000000001',NEW.workspace_id,'late.txt','text/plain','document',4,'late','late.bin')
            ON CONFLICT DO NOTHING;
            RETURN NEW;
        END $$;
        CREATE TRIGGER late_upload AFTER UPDATE ON cassetto_items FOR EACH ROW
        WHEN (OLD.sync_state='syncing' AND NEW.sync_state='synced') EXECUTE FUNCTION stage_late()`); err != nil {
		t.Fatal(err)
	}
	var items, size int
	if err := pool.QueryRow(ctx, "SELECT count(*)+1,sum(size_bytes)+4 FROM cassetto_items WHERE sync_state='staged'").Scan(&items, &size); err != nil {
		t.Fatal(err)
	}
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
	var history struct {
		Runs []struct {
			Trigger, Status string
			Items           int        `json:"items_synced"`
			Bytes           int        `json:"bytes_synced"`
			Finished        *time.Time `json:"finished_at"`
		} `json:"recent_runs"`
	}
	if err := json.Unmarshal(op("GET", "status", "", 200), &history); err != nil || len(history.Runs) != 100 {
		t.Fatal("run retention", len(history.Runs), err)
	}
	run := history.Runs[0]
	if run.Trigger != "manual" || run.Status != "ok" || run.Finished == nil || run.Items != items || run.Bytes != size || history.Runs[1].Trigger != "scheduled" {
		t.Fatalf("expected one drained run of %d items and %d bytes, got %+v", items, size, run)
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
	// Rehydrate one original for a real cryptcheck against the local crypt remote.
	op("PUT", "config", `{"hot_cache_cap_gb":1}`, 200)
	if err := os.WriteFile(filepath.Join(dir, "restored.bin"), photo.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE cassetto_items SET sync_state='synced',local_rel_path='restored.bin' WHERE id=$1", photoID); err != nil {
		t.Fatal(err)
	}
	result := op("POST", "verify", "", 200)
	if !bytes.Contains(result, []byte(`"status":"ok"`)) || !bytes.Contains(result, []byte(`"matched_items":1`)) || !bytes.Contains(result, []byte(`"checked_items":1`)) {
		t.Fatal("invalid audit totals")
	}
	status := op("GET", "status", "", 200)
	if !bytes.Contains(status, []byte(`"last_verify_status":"ok"`)) || !bytes.Contains(status, []byte(`"last_verify_summary":{`)) {
		t.Fatal("missing audit summary")
	}

}

func TestCassettoStartupVideoBackfill(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is unset")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pool := migrationTestPool(t, ctx, dsn)
	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("CASSETTO_DATA_DIR", dir)
	if b, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "color=blue:size=320x240:duration=0.2", "-c:v", "mpeg4", "-f", "mov", filepath.Join(dir, "clip.bin")).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	var id, owner string
	if err := pool.QueryRow(ctx, `WITH member AS (
        INSERT INTO users(username,password_hash) VALUES('tester','test') RETURNING id
    ), workspace AS (
        INSERT INTO workspaces(kind,owner_id) SELECT 'personal',id FROM member RETURNING id
    )
    INSERT INTO cassetto_items(workspace_id,original_filename,mime_type,media_kind,size_bytes,sha256,local_rel_path)
    SELECT id,'clip.MOV','video/quicktime','video',1,'sample','clip.bin' FROM workspace
    RETURNING id::text,workspace_id::text`).Scan(&id, &owner); err != nil {
		t.Fatal(err)
	}
	if _, err := cassetto.New(ctx, pool, "test"); err != nil {
		t.Fatal(err)
	}
	var rel string
	for deadline := time.Now().Add(5 * time.Second); rel == ""; {
		if err := pool.QueryRow(ctx, "SELECT thumb_rel_path FROM cassetto_items WHERE id=$1", id).Scan(&rel); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("missing startup poster")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rel != filepath.Join("thumbs", owner, id+".jpg") {
		t.Fatal(rel)
	}
	f, err := os.Open(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := jpeg.Decode(f); err != nil {
		t.Fatal(err)
	}
}
