package inventory

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"home-keep/internal/httpx"
)

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

const locationFields = "id, name, kind, parent_id"

func scanLocation(row pgx.Row) (Location, error) {
	var l Location
	err := row.Scan(&l.ID, &l.Name, &l.Kind, &l.ParentID)
	return l, err
}

func (s *Store) Locations(ctx context.Context, ws string, page httpx.Page) ([]Location, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+locationFields+` FROM inventory_locations
		WHERE workspace_id = $1 ORDER BY name, id LIMIT $2 OFFSET $3`, ws, page.Limit, page.Offset)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Location, 0), rows, func(row pgx.CollectableRow) (Location, error) { return scanLocation(row) })
}

func (s *Store) Location(ctx context.Context, ws, id string) (Location, error) {
	return scanLocation(s.pool.QueryRow(ctx, "SELECT "+locationFields+` FROM inventory_locations
		WHERE workspace_id = $1 AND id = $2`, ws, id))
}

func (s *Store) CreateLocation(ctx context.Context, ws string, input LocationInput) (Location, error) {
	return scanLocation(s.pool.QueryRow(ctx, `INSERT INTO inventory_locations (workspace_id, name, kind, parent_id, parent_kind)
		SELECT $1, $2, $3, $4::uuid, (SELECT kind FROM inventory_locations WHERE workspace_id = $1 AND id = $4)
		WHERE $4 IS NULL OR EXISTS (SELECT 1 FROM inventory_locations WHERE workspace_id = $1 AND id = $4)
		RETURNING `+locationFields, ws, input.Name, input.Kind, input.ParentID))
}

func (s *Store) UpdateLocation(ctx context.Context, ws, id string, input LocationInput) (Location, error) {
	return scanLocation(s.pool.QueryRow(ctx, `UPDATE inventory_locations SET name = $3, kind = $4, parent_id = $5::uuid,
		parent_kind = (SELECT kind FROM inventory_locations WHERE workspace_id = $1 AND id = $5)
		WHERE workspace_id = $1 AND id = $2
		AND ($5::uuid IS NULL OR EXISTS (SELECT 1 FROM inventory_locations WHERE workspace_id = $1 AND id = $5))
		RETURNING `+locationFields, ws, id, input.Name, input.Kind, input.ParentID))
}

func (s *Store) DeleteLocation(ctx context.Context, ws, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM inventory_locations WHERE workspace_id = $1 AND id = $2", ws, id))
}

const itemFields = `id, location_id, name, description, quantity, low_stock_threshold, tags,
	COALESCE(quantity <= low_stock_threshold, false), created_at`

func scanItem(row pgx.Row) (Item, error) {
	var i Item
	err := row.Scan(&i.ID, &i.LocationID, &i.Name, &i.Description, &i.Quantity, &i.LowStockThreshold, &i.Tags, &i.LowStock, &i.CreatedAt)
	return i, err
}

func (s *Store) Items(ctx context.Context, ws string, filter ItemFilter, page httpx.Page) ([]Item, error) {
	var sql strings.Builder
	sql.WriteString("SELECT " + itemFields + " FROM inventory_items WHERE workspace_id = @workspace")
	args := pgx.NamedArgs{"workspace": ws, "limit": page.Limit, "offset": page.Offset}
	if filter.Query != "" {
		sql.WriteString(" AND search_document @@ websearch_to_tsquery('simple', @query)")
		args["query"] = filter.Query
	}
	if filter.Tag != "" {
		sql.WriteString(" AND tags @> ARRAY[@tag]::text[]")
		args["tag"] = filter.Tag
	}
	if filter.LocationID != "" {
		sql.WriteString(" AND location_id = @location")
		args["location"] = filter.LocationID
	}
	if filter.LowStock {
		sql.WriteString(" AND quantity <= low_stock_threshold")
	}
	sql.WriteString(" ORDER BY name, id LIMIT @limit OFFSET @offset")

	rows, err := s.pool.Query(ctx, sql.String(), args)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows(make([]Item, 0), rows, func(row pgx.CollectableRow) (Item, error) { return scanItem(row) })
}

func (s *Store) Item(ctx context.Context, ws, id string) (Item, error) {
	return scanItem(s.pool.QueryRow(ctx, "SELECT "+itemFields+` FROM inventory_items
		WHERE workspace_id = $1 AND id = $2`, ws, id))
}

func (s *Store) CreateItem(ctx context.Context, ws string, input ItemInput) (Item, error) {
	return scanItem(s.pool.QueryRow(ctx, `INSERT INTO inventory_items
		(workspace_id, location_id, name, description, quantity, low_stock_threshold, tags)
		SELECT workspace_id, id, $3, $4, $5, $6, $7 FROM inventory_locations WHERE workspace_id = $1 AND id = $2
		RETURNING `+itemFields, ws, input.LocationID, input.Name, input.Description, input.Quantity, input.LowStockThreshold, input.Tags))
}

func (s *Store) UpdateItem(ctx context.Context, ws, id string, input ItemInput) (Item, error) {
	return scanItem(s.pool.QueryRow(ctx, `UPDATE inventory_items SET location_id = $3, name = $4, description = $5,
		quantity = $6, low_stock_threshold = $7, tags = $8
		WHERE workspace_id = $1 AND id = $2
		AND EXISTS (SELECT 1 FROM inventory_locations WHERE workspace_id = $1 AND id = $3)
		RETURNING `+itemFields, ws, id, input.LocationID, input.Name, input.Description, input.Quantity, input.LowStockThreshold, input.Tags))
}

func (s *Store) AdjustQuantity(ctx context.Context, ws, id string, delta int32) (Item, error) {
	return scanItem(s.pool.QueryRow(ctx, `UPDATE inventory_items SET quantity = quantity + $3
		WHERE workspace_id = $1 AND id = $2 RETURNING `+itemFields, ws, id, delta))
}

func (s *Store) DeleteItem(ctx context.Context, ws, id string) error {
	return httpx.Affected(s.pool.Exec(ctx, "DELETE FROM inventory_items WHERE workspace_id = $1 AND id = $2", ws, id))
}
