package cassetto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"home-keep/internal/httpx"
)

type selection struct {
	Op     string   `json:"op"`
	Target string   `json:"target,omitempty"`
	IDs    []string `json:"item_ids,omitempty"`
	Album  string   `json:"album_id,omitempty"`
}
type claims struct {
	WS  string `json:"ws"`
	Exp int64  `json:"exp"`
	selection
}

const lifetime = 10 * time.Minute

var encoding = base64.RawURLEncoding

func (h *Handler) sign(c claims) string {
	b, _ := json.Marshal(c)
	mac := hmac.New(sha256.New, h.secret)
	mac.Write(b)
	return encoding.EncodeToString(b) + "." + encoding.EncodeToString(mac.Sum(nil))
}

func (h *Handler) verify(raw, owner string, zip bool, now time.Time) (claims, bool) {
	var c claims
	payload, sig, _ := strings.Cut(raw, ".")
	b, err := encoding.Strict().DecodeString(payload)
	if err != nil || len(h.secret) < 32 {
		return c, false
	}
	mac := hmac.New(sha256.New, h.secret)
	mac.Write(b)
	valid := hmac.Equal([]byte(sig), []byte(encoding.EncodeToString(mac.Sum(nil)))) && json.Unmarshal(b, &c) == nil && c.Exp > now.Unix() && c.WS == owner && (c.Op == "zip") == zip
	return c, valid
}

func native(r *http.Request) bool {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false
	}
	for _, prefix := range []string{base + "media/", base + "zip/"} {
		if value, ok := strings.CutPrefix(r.URL.Path, prefix); ok && value != "" && !strings.Contains(value, "/") {
			return true
		}
	}
	return false
}

func Streaming(r *http.Request) bool {
	return native(r) || IsUpload(r) || (r.Method == "POST" && r.URL.Path == ops+"verify")
}

func IsUpload(r *http.Request) bool {
	return r.Method == "POST" && (r.URL.Path == base+"items/upload" || r.URL.Path == base+"upload")
}

func (h *Handler) ticket(w http.ResponseWriter, r *http.Request) {
	var s selection
	if !httpx.Decode(w, r, &s) {
		return
	}
	if len(h.secret) < 32 {
		httpx.Error(w, 503, "SESSION_SECRET required")
		return
	}
	if r.URL.Path == base+"zip" {
		s.Op = "zip"
	}
	prefix := "media/"
	switch s.Op {
	case "thumb", "stream":
		if !httpx.UUID(s.Target) || s.Album != "" || len(s.IDs) > 0 {
			httpx.Error(w, 400, "invalid target")
			return
		}
	case "zip":
		prefix = "zip/"
		if s.Target != "" {
			s.IDs = append(s.IDs, s.Target)
			s.Target = ""
		}
		if (s.Album == "") == (len(s.IDs) == 0) || len(s.IDs) > 100 || (s.Album != "" && !httpx.UUID(s.Album)) {
			httpx.Error(w, 400, "choose an album or 1–100 items")
			return
		}
		for _, id := range s.IDs {
			if !httpx.UUID(id) {
				httpx.Error(w, 400, "invalid item")
				return
			}
		}
	default:
		httpx.Error(w, 400, "invalid operation")
		return
	}
	if _, err := h.resources(r, s); err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	exp := time.Now().Add(lifetime)
	// Native Safari requests cannot set Authorization. Re-resolve this session on every GET.
	http.SetCookie(w, &http.Cookie{Name: "cassetto", Path: base, Value: strings.Fields(r.Header.Get("Authorization"))[1], HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", Expires: exp, MaxAge: int(lifetime.Seconds())})
	httpx.JSON(w, 200, map[string]any{"url": base + prefix + h.sign(claims{ws(r), exp.Unix(), s}), "exp": exp.Unix()})
}
