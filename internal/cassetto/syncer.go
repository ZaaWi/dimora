package cassetto

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func validClock(s string) bool { _, e := time.Parse("15:04", s); return e == nil && len(s) == 5 }

// Find the first excluded minute in local civil time, including overnight windows.
func (c config) until(now time.Time, manual bool) (time.Time, bool) {
	if !c.Connected {
		return time.Time{}, false
	}
	if manual {
		return time.Time{}, true
	}
	loc, e := time.LoadLocation(c.Zone)
	if e != nil || !c.Enabled || !validClock(c.Start) || !validClock(c.End) || c.Start == c.End {
		return time.Time{}, false
	}
	inside := func(t time.Time) bool {
		clock := t.In(loc).Format("15:04")
		if c.Start < c.End {
			return clock >= c.Start && clock < c.End
		}
		return clock >= c.Start || clock < c.End
	}
	if !inside(now) {
		return time.Time{}, false
	}
	end := now.Truncate(time.Minute).Add(time.Minute)
	for inside(end) {
		end = end.Add(time.Minute)
	}
	return end, true
}

func cryptConfig(raw string) bool {
	found, active, crypt, remote := false, false, false, false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			active = line == "[cassetto-crypt]"
			if active && found {
				return false
			}
			found = found || active
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if strings.Contains(key, "command") || key == "shell_type" || key == "ssh" {
			return false
		}
		if active {
			switch key {
			case "type":
				crypt = value == "crypt"
			case "remote":
				remote = value != ""
			case "no_data_encryption":
				if value != "false" {
					return false
				}
			case "filename_encryption":
				if value != "standard" {
					return false
				}
			}
		}
	}
	return found && crypt && remote
}

func (h *Handler) withConfig(c config, run func(string) error) error {
	a, err := h.aead()
	if err != nil {
		return err
	}
	if len(c.encrypted) < a.Overhead() {
		return errors.New("missing config")
	}
	raw, err := a.Open(nil, nil, c.encrypted, nil)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("/tmp", "cassetto-rclone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir) // Includes any token-refresh backups.
	path := filepath.Join(dir, "rclone.conf")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		return err
	}
	return run(path)
}

func command(ctx context.Context, path string, rate int, args ...string) *exec.Cmd {
	args = append(args, "--config", path, "--bwlimit", fmt.Sprintf("%dk", rate), "--transfers", "1", "--multi-thread-streams", "0")
	cmd := exec.CommandContext(ctx, "rclone", args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=/tmp", "XDG_CACHE_HOME=/tmp", "RCLONE_TEMP_DIR=/tmp"}
	return cmd
}

type countWriter struct {
	dst io.Writer
	n   int64
}

func (w *countWriter) Write(b []byte) (int, error) {
	n, err := w.dst.Write(b)
	w.n += int64(n)
	return n, err
}

func (h *Handler) cat(ctx context.Context, remote string, dst io.Writer, offset, count int64) error {
	c, err := h.config(ctx)
	if err != nil {
		return err
	}
	if !c.Connected {
		return errors.New("remote disconnected")
	}
	return h.withConfig(c, func(path string) error {
		cmd := command(ctx, path, c.Rate, "cat", remote, "--offset", fmt.Sprint(offset), "--count", fmt.Sprint(count))
		checked := &countWriter{dst: dst}
		cmd.Stdout = checked
		if err := cmd.Run(); err != nil {
			return err
		}
		if checked.n != count {
			return io.ErrUnexpectedEOF
		}
		return nil
	})
}

func (h *Handler) worker(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		action := ""
		select {
		case <-ctx.Done():
			return
		case action = <-h.jobs:
		case <-tick.C:
		}
		h.cycle(ctx, action)
		select {
		case <-tick.C:
		default:
		}
	}
}

func (h *Handler) cycle(parent context.Context, action string) {
	h.policy.Lock()
	c, err := h.config(parent)
	ctx, cancel := context.WithCancel(parent)
	h.cancel = cancel
	h.policy.Unlock()
	defer cancel()
	if err != nil {
		return
	}
	cacheCtx := ctx
	defer func() {
		if cacheCtx.Err() == nil {
			if err := h.evict(cacheCtx, c.capBytes); err != nil && cacheCtx.Err() == nil {
				slog.Warn("Cassetto cache eviction failed")
			}
		}
	}()
	if action == "evict_cache" {
		return
	}
	end, ok := c.until(time.Now(), action == "sync_now")
	if !ok {
		return
	}
	if !end.IsZero() {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, end)
		defer stop()
	}
	// Leave room for the next batch during a sync window, even when
	// preflight has kept uploads just below the cap. Only verified copies qualify.
	c.capBytes = c.capBytes * 7 / 10
	var queued bool
	if h.db.QueryRow(ctx, "SELECT EXISTS(SELECT FROM cassetto_items WHERE sync_state IN ('staged','error','syncing'))").Scan(&queued) != nil || !queued {
		return
	}
	trigger := "scheduled"
	if action == "sync_now" {
		trigger = "manual"
	}
	var runID string
	err = h.db.QueryRow(ctx, `WITH prune AS (
        DELETE FROM cassetto_sync_runs WHERE id IN (
            SELECT id FROM cassetto_sync_runs ORDER BY started_at DESC,id DESC OFFSET 99)
    ), started AS (
        UPDATE cassetto_ops_config SET last_sync_started_at=now(),last_sync_finished_at=NULL,last_sync_status='running',last_sync_error=''
    )
    INSERT INTO cassetto_sync_runs(trigger,status) VALUES($1,'running') RETURNING id::text`, trigger).Scan(&runID)
	if err != nil {
		return
	}
	err = h.withConfig(c, func(path string) error { return h.syncItems(ctx, parent, runID, path, c.Rate) })
	status, message := "ok", ""
	if err != nil {
		status, message = "error", "Cloud transfer or verification failed"
	}
	if ctx.Err() != nil {
		status, message = "paused", ""
	}
	finish, stop := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer stop()
	if _, err := h.db.Exec(finish, `WITH finished AS (
        UPDATE cassetto_sync_runs SET finished_at=now(),status=$1,error_message=$2 WHERE id=$3
    )
    UPDATE cassetto_ops_config SET last_sync_finished_at=now(),last_sync_status=$1,last_sync_error=$2`, status, message, runID); err != nil {
		slog.Error("Cannot finish Cassetto sync run", "run", runID, "error", err)
	}
}

type pending struct {
	ID, Owner, Name, Local string
	Date                   time.Time
}

func (h *Handler) syncItems(ctx, parent context.Context, runID, path string, rate int) error {
	// Retry existing errors once. Later passes only claim newly staged uploads.
	firstPass := true
	after := ""
	var failure error
	for {
		var p pending
		err := h.db.QueryRow(ctx, `UPDATE cassetto_items SET sync_state='syncing',updated_at=now()
 WHERE id=(SELECT id FROM cassetto_items WHERE sync_state IN ('staged','error','syncing')
 AND ($2 OR sync_state='staged') AND id>coalesce(nullif($1,'')::uuid,'00000000-0000-0000-0000-000000000000') ORDER BY id LIMIT 1)
 RETURNING id::text,workspace_id::text,original_filename,local_rel_path,coalesce(taken_at,created_at)`, after, firstPass).Scan(&p.ID, &p.Owner, &p.Name, &p.Local, &p.Date)
		if errors.Is(err, pgx.ErrNoRows) {
			if after == "" {
				return failure
			}
			after, firstPass = "", false
			continue
		}
		if err != nil {
			return err
		}
		after = p.ID
		name := safeName(p.Name)
		for i := range name {
			if i > 86 {
				name = name[:i]
				break
			}
		}
		leaf := p.ID + "_" + name
		folder := "cassetto-crypt:" + p.Owner + "/" + p.Date.UTC().Format("2006/01")
		remote := folder + "/" + leaf
		state, message := "synced", ""
		err = h.transfer(ctx, path, rate, filepath.Join(h.dir, p.Local), folder, leaf)
		if err != nil {
			failure = err
			state, message, remote = "error", "Cloud transfer or verification failed", ""
			if ctx.Err() != nil {
				state, message = "staged", ""
			}
		}
		if _, err = h.db.Exec(parent, `WITH saved AS (
            UPDATE cassetto_items SET sync_state=$2,last_error=$3,cloud_remote_path=$4,updated_at=now()
            WHERE id=$1 RETURNING size_bytes,sync_state
        )
        UPDATE cassetto_sync_runs SET items_synced=items_synced+1,bytes_synced=bytes_synced+saved.size_bytes
        FROM saved WHERE id=$5 AND saved.sync_state='synced'`, p.ID, state, message, remote, runID); err != nil {
			return err
		}
	}
}

// Match the encrypted filename via a hard link. cryptcheck reads the nonce and
// compares ciphertext checksums without downloading a second copy over LTE.
func (h *Handler) transfer(ctx context.Context, path string, rate int, local, folder, leaf string) error {
	if err := command(ctx, path, rate, "copyto", local, folder+"/"+leaf).Run(); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Join(h.dir, "tmp"), "check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err = os.Link(local, filepath.Join(tmp, leaf)); err != nil {
		return err
	}
	cmd := command(ctx, path, rate, "cryptcheck", tmp, folder, "--one-way", "--match", "-", "--files-from-raw", "-")
	cmd.Stdin = strings.NewReader(leaf + "\n")
	matches, err := cmd.Output()
	if err != nil || string(matches) != leaf+"\n" {
		return errors.New("checksum verification failed")
	}
	return nil
}

func (h *Handler) evict(ctx context.Context, cap int64) error {
	var hot int64
	if err := h.db.QueryRow(ctx, "SELECT coalesce(sum(size_bytes),0) FROM cassetto_items WHERE local_rel_path<>''").Scan(&hot); err != nil {
		return err
	}
	for hot > cap {
		var path string
		var size int64
		err := h.db.QueryRow(ctx, `WITH oldest AS (
 SELECT id,local_rel_path,size_bytes FROM cassetto_items WHERE sync_state='synced' AND cloud_remote_path<>'' AND local_rel_path<>''
 ORDER BY last_accessed_at,id LIMIT 1 FOR UPDATE)
 UPDATE cassetto_items i SET sync_state='cloud_only',local_rel_path='',updated_at=now()
 FROM oldest o WHERE i.id=o.id RETURNING o.local_rel_path,o.size_bytes`).Scan(&path, &size)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = h.unlink(filepath.Join(h.dir, path)); err != nil {
			_, _ = h.db.Exec(ctx, "UPDATE cassetto_items SET local_rel_path=$1,sync_state='synced' WHERE id=$2 AND sync_state='cloud_only'", path, strings.TrimSuffix(filepath.Base(path), ".bin"))
			return err
		}
		hot -= size
	}
	return nil
}
