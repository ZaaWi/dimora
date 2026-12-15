package cassetto

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"home-keep/internal/chores"
	"home-keep/internal/httpx"
)

const ops = "/api/internal/cassetto/"

type config struct {
	HasSavedRemote bool   `json:"has_saved_remote"`
	Connected      bool   `json:"cloud_connected"`
	Enabled        bool   `json:"sync_enabled"`
	Zone           string `json:"timezone"`
	Start          string `json:"window_start"`
	End            string `json:"window_end"`
	Rate           int    `json:"bwlimit_kbps"`
	Cap            int64  `json:"hot_cache_cap_gb"`
	Payload        string `json:"rclone_conf,omitempty"`
	Sealed         []byte `json:"encrypted_rclone_conf,omitempty"`
	capBytes       int64
	encrypted      []byte
}

func (h *Handler) config(ctx context.Context) (config, error) {
	var c config
	err := h.db.QueryRow(ctx, `SELECT cloud_connected,sync_enabled,timezone,window_start,window_end,bwlimit_kbps,hot_cache_cap_bytes,encrypted_rclone_conf FROM cassetto_ops_config WHERE id=1`).Scan(&c.Connected, &c.Enabled, &c.Zone, &c.Start, &c.End, &c.Rate, &c.capBytes, &c.encrypted)
	c.Cap = c.capBytes / gib
	return c, err
}

func (h *Handler) aead() (cipher.AEAD, error) {
	if len(h.secret) < 32 {
		return nil, errors.New("missing session key")
	}
	key := sha256.Sum256(append([]byte("cassetto:rclone:v1:"), h.secret...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (h *Handler) OpsHost(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, ops) || r.Host == "" {
		return false
	}
	for _, host := range h.hosts {
		if strings.EqualFold(strings.TrimSpace(host), r.Host) {
			return true
		}
	}
	return false
}

func (h *Handler) registerOps(api *http.ServeMux) {
	m := http.NewServeMux()
	m.HandleFunc("GET "+ops+"status", h.status)
	m.HandleFunc("GET "+ops+"config", h.settings)
	m.HandleFunc("PUT "+ops+"config", h.settings)
	m.HandleFunc("POST "+ops+"verify", h.verifyVault)
	m.HandleFunc("POST "+ops+"actions", h.action)
	api.HandleFunc(ops, func(w http.ResponseWriter, r *http.Request) {
		if !h.OpsHost(r) || h.token == "" || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.Error(w, 401, "invalid credentials")
			return
		}
		m.ServeHTTP(w, r)
	})
}

func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	h.policy.Lock()
	defer h.policy.Unlock()
	c, err := h.config(r.Context())
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	if r.Method == "PUT" {
		if !httpx.Decode(w, r, &c) {
			return
		}
		_, zoneErr := time.LoadLocation(c.Zone)
		if c.Zone == "" || zoneErr != nil || !validClock(c.Start) || !validClock(c.End) || c.Start == c.End || c.Rate < 1 || c.Rate > 1000000 || c.Cap < 0 || c.Cap > h.capacity/gib {
			httpx.Error(w, 400, "invalid storage or sync policy")
			return
		}
		if c.Payload != "" || len(c.Sealed) > 0 {
			a, e := h.aead()
			if e != nil {
				httpx.Error(w, 503, "missing session key")
				return
			}
			if len(c.Sealed) > 0 {
				if c.Payload != "" || len(c.Sealed) < a.Overhead() {
					httpx.Error(w, 400, "invalid remote payload")
					return
				}
				plain, err := a.Open(nil, nil, c.Sealed, nil)
				if err != nil {
					httpx.Error(w, 400, "invalid remote payload")
					return
				}
				c.Payload = string(plain)
				c.Sealed = nil
			}
			if !cryptConfig(c.Payload) {
				httpx.Error(w, 400, "expected cassetto-crypt remote")
				return
			}
			c.encrypted = a.Seal(nil, nil, []byte(c.Payload), nil)
			c.Payload = ""
			c.Connected = true
		}
		if c.Connected && len(c.encrypted) == 0 {
			httpx.Error(w, 400, "missing remote")
			return
		}
		_, err = h.db.Exec(r.Context(), `UPDATE cassetto_ops_config SET cloud_connected=$1,sync_enabled=$2,timezone=$3,window_start=$4,window_end=$5,bwlimit_kbps=$6,hot_cache_cap_bytes=$7,encrypted_rclone_conf=$8,updated_at=now() WHERE id=1`, c.Connected, c.Enabled, c.Zone, c.Start, c.End, c.Rate, c.Cap*gib, c.encrypted)
		if err != nil {
			httpx.StoreError(w, r, err)
			return
		}
		if h.cancel != nil {
			h.cancel()
		}
	}
	c.HasSavedRemote = len(c.encrypted) > 0
	c.Payload = ""
	c.Sealed = nil
	httpx.JSON(w, 200, c)
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	data, err := one(r.Context(), h.db, `SELECT cloud_connected,sync_enabled,timezone,window_start,window_end,bwlimit_kbps,hot_cache_cap_bytes,coalesce(octet_length(encrypted_rclone_conf),0)>0 AS has_saved_remote,last_sync_started_at,last_sync_finished_at,last_sync_status,last_sync_error,last_verify_at,last_verify_status,last_verify_summary,
 (SELECT coalesce(jsonb_agg(r ORDER BY started_at DESC,id DESC),'[]'::jsonb) FROM cassetto_sync_runs r) recent_runs,
 (SELECT count(*) FROM cassetto_items WHERE sync_state='staged') staged,
 (SELECT min(created_at) FROM cassetto_items WHERE sync_state='staged') oldest_staged_at,
 (SELECT count(*) FROM cassetto_items WHERE sync_state='error') errors,
 (SELECT count(*) FROM cassetto_items WHERE sync_state='syncing') syncing,
 (SELECT coalesce(sum(size_bytes),0)::bigint FROM cassetto_items WHERE sync_state IN ('staged','error')) staged_bytes,
 (SELECT coalesce(sum(size_bytes),0)::bigint FROM cassetto_items WHERE local_rel_path<>'') hot_bytes FROM cassetto_ops_config`)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	total, free, _, err := h.space()
	if err != nil {
		httpx.Error(w, 503, "storage unavailable")
		return
	}
	data["pvc_total_bytes"] = total
	data["pvc_free_bytes"] = free
	httpx.JSON(w, 200, data)
}

func (h *Handler) action(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	switch in.Action {
	case "test_remote":
		c, e := h.config(r.Context())
		if e != nil || !c.Connected || h.withConfig(c, func(path string) error { return command(r.Context(), path, c.Rate, "lsd", "cassetto-crypt:").Run() }) != nil {
			httpx.Error(w, 502, "remote unavailable")
			return
		}
		httpx.JSON(w, 200, map[string]bool{"ok": true})
	case "sync_now", "evict_cache":
		select {
		case h.jobs <- in.Action:
			httpx.JSON(w, 202, map[string]bool{"queued": true})
		default:
			httpx.Error(w, 409, "busy")
		}
	default:
		httpx.Error(w, 400, "unknown action")
	}
}

func (h *Handler) Alerts(ctx context.Context, since int64) []chores.AlertEvent {
	var connected bool
	var status string
	var stamp time.Time
	err := h.db.QueryRow(ctx, "SELECT cloud_connected,last_sync_status,coalesce(last_sync_finished_at,updated_at) FROM cassetto_ops_config").Scan(&connected, &status, &stamp)
	if err != nil || !connected {
		return nil
	}
	var events []chores.AlertEvent
	add := func(key, message string, at int64) {
		if at <= since {
			return
		}
		events = append(events, chores.AlertEvent{ID: "cassetto-" + key, RuleID: "cassetto_" + key, Key: key, Domain: "cassetto", Category: "storage", RuleName: message, Severity: "warning", Subject: "Cassetto", Summary: message, Message: message, Timestamp: at})
	}
	if status == "error" {
		add("sync", "Cassetto cloud sync failed", stamp.Unix())
	}
	if _, _, room, e := h.space(); e == nil && room <= 0 {
		add("capacity", "Cassetto storage reached 85%", time.Now().Unix())
	}
	return events
}
