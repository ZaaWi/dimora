package httpx

import (
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func Result(w http.ResponseWriter, r *http.Request, status int, value any, err error) {
	if err != nil {
		StoreError(w, r, err)
		return
	}
	JSON(w, status, value)
}

func Deleted(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		StoreError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func Affected(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}
