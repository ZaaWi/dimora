package cassetto

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"home-keep/internal/httpx"
)

type auditItem struct {
	ID, Local, Remote string
	Size              int64
}

type auditIssue struct {
	ID   string `json:"item_id"`
	Kind string `json:"kind"`
}

type auditReport struct {
	Status   string       `json:"status"`
	Checked  int          `json:"checked_items"`
	Bytes    int64        `json:"checked_bytes"`
	Matched  int          `json:"matched_items"`
	Missing  int          `json:"missing_items"`
	Corrupt  int          `json:"corrupt_items"`
	Zero     int          `json:"zero_byte_items"`
	Duration int64        `json:"duration_ms"`
	Verified time.Time    `json:"verified_at"`
	Issues   []auditIssue `json:"issues"`
}

func (a *auditReport) issue(id, kind string) {
	a.Status = "issues"
	a.Issues = append(a.Issues, auditIssue{id, kind})
	switch kind {
	case "zero_byte":
		a.Zero++
	case "missing":
		a.Missing++
	case "corrupt":
		a.Corrupt++
	}
}

var invalidReport = errors.New("incomplete cryptcheck report")

// A nonzero exit is expected for differences. Require explicit evidence for
// each path and never propagate rclone's output (which contains private names).
func (a *auditReport) reconcile(paths map[string]string, output string, runErr error) error {
	differences := false
	for line := range strings.SplitSeq(strings.TrimSuffix(output, "\n"), "\n") {
		if len(line) < 3 || line[1] != ' ' {
			return invalidReport
		}
		name := line[2:]
		id, ok := paths[name]
		if !ok {
			return invalidReport
		}
		delete(paths, name)
		switch line[0] {
		case '=':
			a.Matched++
		case '+':
			a.issue(id, "missing")
		case '*':
			a.issue(id, "corrupt")
		case '!':
			a.issue(id, "check_failed")
		default:
			return invalidReport
		}
		differences = differences || line[0] != '='
	}
	if len(paths) != 0 || (runErr != nil && !differences) {
		return invalidReport
	}
	return nil
}

func (h *Handler) auditItems(ctx context.Context, conf string, rate int, items []auditItem, report *auditReport) error {
	// Mirror the cloud hierarchy with temporary hard links. A synced item
	// retains its original, even if eviction unlinks it during cryptcheck.
	dir, err := os.MkdirTemp(filepath.Join(h.dir, "tmp"), "check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	groups := make(map[string][]auditItem)
	const remote = "cassetto-crypt:"
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		report.Checked++
		if item.Size <= 0 {
			report.issue(item.ID, "zero_byte")
			continue
		}
		report.Bytes += item.Size
		name, ok := strings.CutPrefix(item.Remote, remote)
		if !ok || !filepath.IsLocal(name) || filepath.Clean(name) != name || strings.ContainsAny(name, "\r\n") || !strings.HasPrefix(filepath.Base(name), item.ID+"_") {
			report.issue(item.ID, "missing")
			continue
		}
		if !filepath.IsLocal(item.Local) {
			report.issue(item.ID, "local_missing")
			continue
		}
		src := filepath.Join(h.dir, item.Local)
		info, err := os.Lstat(src)
		if err != nil || !info.Mode().IsRegular() {
			report.issue(item.ID, "local_missing")
			continue
		}
		if info.Size() != item.Size {
			report.issue(item.ID, "corrupt")
			continue
		}
		target := filepath.Join(dir, name)
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err = os.Link(src, target); err != nil {
			return err
		}
		folder := filepath.Dir(name)
		item.Remote = filepath.Base(name)
		groups[folder] = append(groups[folder], item)
	}
	for folder, group := range groups {
		for batch := range slices.Chunk(group, 32) {
			if err := report.checkBatch(ctx, conf, rate, filepath.Join(dir, folder), remote+folder, batch); err != nil {
				return err
			}
		}
	}
	return nil
}

// Use the same directory and leaf pairing as transfer. Bound each listing and
// retry an incomplete batch one file at a time without counting partial results.
func (a *auditReport) checkBatch(ctx context.Context, conf string, rate int, dir, remote string, items []auditItem) error {
	paths := make(map[string]string, len(items))
	var list strings.Builder
	for _, item := range items {
		paths[item.Remote] = item.ID
		list.WriteString(item.Remote + "\n")
	}
	cmd := command(ctx, conf, rate, "cryptcheck", dir, remote, "--one-way", "--combined", "-", "--files-from-raw", "-", "--checkers", "2", "--retries", "1")
	cmd.Stdin = strings.NewReader(list.String())
	output, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var batch auditReport
	if batch.reconcile(paths, string(output), err) != nil {
		slog.Warn("Incomplete Cassetto cryptcheck", "items", len(items), "lines", strings.Count(string(output), "\n"), "unreported", len(paths), "matches", batch.Matched, "issues", len(batch.Issues), "failed", err != nil)
		if len(items) == 1 || len(output) == 0 {
			return invalidReport
		}
		for i := range items {
			if err := a.checkBatch(ctx, conf, rate, dir, remote, items[i:i+1]); err != nil {
				return err
			}
		}
		return nil
	}
	a.Matched += batch.Matched
	for _, issue := range batch.Issues {
		a.issue(issue.ID, issue.Kind)
	}
	return nil
}

func (h *Handler) verifyVault(w http.ResponseWriter, r *http.Request) {
	if !h.audit.TryLock() {
		httpx.Error(w, 409, "verification in progress")
		return
	}
	defer h.audit.Unlock()
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Hour)
	defer cancel()
	c, err := h.config(ctx)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	if !c.Connected {
		httpx.Error(w, 503, "remote disconnected")
		return
	}
	rows, err := h.db.Query(ctx, `SELECT id::text,local_rel_path,cloud_remote_path,size_bytes FROM cassetto_items WHERE sync_state='synced' ORDER BY id`)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[auditItem])
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	report := auditReport{Status: "ok", Issues: []auditIssue{}}
	err = h.withConfig(c, func(path string) error { return h.auditItems(ctx, path, c.Rate, items, &report) })
	if err != nil {
		httpx.Error(w, 502, "vault verification incomplete")
		return
	}
	report.Verified = time.Now().UTC()
	report.Duration = time.Since(start).Milliseconds()
	tag, err := h.db.Exec(ctx, `UPDATE cassetto_ops_config SET last_verify_at=$1,last_verify_status=$2,last_verify_summary=$3 WHERE id=1 AND cloud_connected AND encrypted_rclone_conf=$4`, report.Verified, report.Status, report, c.encrypted)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	if tag.RowsAffected() != 1 {
		httpx.Error(w, 409, "remote changed during verification")
		return
	}
	httpx.JSON(w, 200, report)
}
