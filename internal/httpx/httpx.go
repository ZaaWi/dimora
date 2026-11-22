package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func Error(w http.ResponseWriter, status int, message string) {
	JSON(w, status, map[string]string{"error": message})
}

func Decode(w http.ResponseWriter, r *http.Request, value any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		Error(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	body := http.MaxBytesReader(w, r.Body, 32<<10)
	dec := json.NewDecoder(body)
	// Decode through RawMessage to reject a top-level null as well as trailing values.
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		badJSON(w, err)
		return false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		badJSON(w, err)
		return false
	}
	if len(raw) == 0 || raw[0] != '{' {
		badJSON(w, nil)
		return false
	}
	fields := json.NewDecoder(bytes.NewReader(raw))
	fields.DisallowUnknownFields()
	if err := fields.Decode(value); err != nil {
		badJSON(w, err)
		return false
	}
	return true
}

func badJSON(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		Error(w, http.StatusRequestEntityTooLarge, "request body exceeds 32 KiB")
		return
	}
	Error(w, http.StatusBadRequest, "invalid JSON object")
}

func UUID(value string) bool {
	var id pgtype.UUID
	return len(value) == 36 && value[8] == '-' && value[13] == '-' &&
		value[18] == '-' && value[23] == '-' && id.Scan(value) == nil
}

func PathID(w http.ResponseWriter, r *http.Request, field string) (string, bool) {
	id := r.PathValue(field)
	if !UUID(id) {
		Error(w, http.StatusBadRequest, "invalid "+field)
		return "", false
	}
	return id, true
}

type Page struct {
	Limit  int
	Offset int
}

func Pagination(w http.ResponseWriter, r *http.Request) (Page, bool) {
	page := Page{Limit: 50}
	for key, target := range map[string]*int{"limit": &page.Limit, "offset": &page.Offset} {
		if input := r.URL.Query().Get(key); input != "" {
			value, err := strconv.Atoi(input)
			if err != nil {
				Error(w, http.StatusBadRequest, "invalid "+key)
				return Page{}, false
			}
			*target = value
		}
	}
	if page.Limit < 1 || page.Limit > 100 || page.Offset < 0 || page.Offset > 100000 {
		Error(w, http.StatusBadRequest, "limit must be 1–100 and offset must be 0–100000")
		return Page{}, false
	}
	return page, true
}

func ValidText(value string, min, max int) bool {
	n := utf8.RuneCountInString(value)
	return n >= min && n <= max && !strings.ContainsRune(value, 0)
}

func StoreError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "resource not found")
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503", "23505":
			Error(w, http.StatusConflict, "resource conflicts with existing data")
			return
		case "23502", "23514", "22003":
			Error(w, http.StatusBadRequest, "invalid resource data")
			return
		}
	}
	slog.ErrorContext(r.Context(), "database operation failed", "method", r.Method, "route", r.Pattern, "type", errorType(err))
	Error(w, http.StatusInternalServerError, "database operation failed")
}

func errorType(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return "connection or query error"
}
