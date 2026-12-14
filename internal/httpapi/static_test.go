package httpapi

import (
	"io/fs"
	"net/http/httptest"
	"testing"

	"home-keep/web"
)

func TestEmbeddedPWAShell(t *testing.T) {
	files := web.Dist()
	if _, err := fs.Stat(files, "index.html"); err != nil {
		t.Skip("web bundle has not been built")
	}
	handler := spa(files)
	for path, mime := range map[string]string{
		"/manifest.webmanifest":        "application/manifest+json",
		"/sw.js":                       "text/javascript; charset=utf-8",
		"/icons/icon-192.png":          "image/png",
		"/icons/icon-512.png":          "image/png",
		"/icons/icon-maskable-512.png": "image/png",
		"/icons/apple-touch-icon.png":  "image/png",
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != mime || w.Body.Len() == 0 {
			t.Errorf("%s: got %d %q, %d bytes", path, w.Code, w.Header().Get("Content-Type"), w.Body.Len())
		}
	}
}
