package cassetto

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyVaultRoute(t *testing.T) {
	h := Handler{hosts: []string{"ops"}, token: "secret"}
	mux := http.NewServeMux()
	h.registerOps(mux)
	h.audit.Lock()
	defer h.audit.Unlock()
	for _, status := range []int{401, 409} {
		r := httptest.NewRequest("POST", "http://ops"+ops+"verify", nil)
		if status == 409 {
			r.Header.Set("Authorization", "Bearer secret")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || !Streaming(r) || IsUpload(r) {
			t.Fatal(w.Code)
		}
	}
}

func TestAuditReconciliation(t *testing.T) {
	h := uploadHandler(t)
	fake := t.TempDir()
	t.Setenv("PATH", fake)
	if err := os.WriteFile(filepath.Join(fake, "rclone"), []byte(`#!/bin/sh
test "$1" = cryptcheck && test "$3" = cassetto-crypt:folder || exit 2
for result in '=' '+' '*'; do
  IFS= read -r name || exit 2
  test -f "$2/$name" || exit 2
  echo "$result $name"
done
exit 1
`), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, "original"), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	items := []auditItem{{ID: "zero"}}
	for _, id := range []string{"a", "b", "c"} {
		items = append(items, auditItem{id, "original", "cassetto-crypt:folder/" + id + "_private photo.jpg", 3})
	}
	a := auditReport{Status: "ok"}
	if err := h.auditItems(t.Context(), "config", 1, items, &a); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(a)
	if a.Status != "issues" || a.Checked != 4 || a.Bytes != 9 || a.Matched != 1 || a.Missing != 1 || a.Corrupt != 1 || a.Zero != 1 || len(a.Issues) != 3 || a.Issues[1].ID != "b" || strings.Contains(string(data), "private") {
		t.Fatal(string(data))
	}
	if files, err := os.ReadDir(filepath.Join(h.dir, "tmp")); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestAuditRequiresCompleteReport(t *testing.T) {
	for _, output := range []string{"", "= unknown\n", "= a\n= a\n", "? a\n", "= a\n"} {
		var a auditReport
		if err := a.reconcile(map[string]string{"a": "id"}, output, errors.New("failed")); err == nil {
			t.Fatal(output)
		}
	}
	var a auditReport
	if err := a.reconcile(map[string]string{"a": "id"}, "= a\n", nil); err != nil || a.Matched != 1 {
		t.Fatal(err)
	}
}

func TestAuditRetriesPartialBatch(t *testing.T) {
	fake := t.TempDir()
	t.Setenv("PATH", fake)
	if err := os.WriteFile(filepath.Join(fake, "rclone"), []byte(`#!/bin/sh
IFS= read -r first
echo "= $first"
if IFS= read -r second; then exit 1; fi
`), 0700); err != nil {
		t.Fatal(err)
	}
	a := auditReport{Status: "ok"}
	items := []auditItem{{ID: "a", Remote: "one"}, {ID: "b", Remote: "two"}}
	if err := a.checkBatch(t.Context(), "conf", 1, "local", "remote", items); err != nil || a.Matched != 2 || a.Status != "ok" {
		t.Fatal(err, a)
	}
}
