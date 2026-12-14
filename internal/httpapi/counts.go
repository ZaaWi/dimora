package httpapi

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"home-keep/internal/auth"
	"home-keep/internal/httpx"
)

// Register inside the domain mux so each count inherits its app and workspace checks.
func registerCounts(m *http.ServeMux, db *pgxpool.Pool) {
	for app, query := range map[string]string{
		"botany":    "SELECT count(*) FROM botany_plants WHERE workspace_id=$1",
		"inventory": "SELECT count(*) FROM inventory_items WHERE workspace_id=$1",
		"chores":    "SELECT count(*) FROM chores_tasks WHERE workspace_id=$1",
	} {
		m.HandleFunc("GET /api/v1/"+app+"/count", func(w http.ResponseWriter, r *http.Request) {
			var count int64
			err := db.QueryRow(r.Context(), query, auth.FromContext(r.Context()).ID).Scan(&count)
			httpx.Result(w, r, http.StatusOK, map[string]int64{"count": count}, err)
		})
	}
}
