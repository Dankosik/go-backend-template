//go:build integration

package postgres_test

import (
	"testing"

	"example.com/shop/internal/platform/pgtest"
)

func TestApplicationPermissions(t *testing.T) {
	ctx := pgtest.Context(t)
	config := pgtest.Config(t, "ORDERS_DATABASE_URL")
	pool := pgtest.OpenPool(t, ctx, config)
	var role string
	var excess bool
	err := pool.QueryRow(ctx, `SELECT current_user, has_table_privilege(current_user, 'public.drafts', 'UPDATE,DELETE,TRUNCATE')`).Scan(&role, &excess)
	if err != nil || role != "orders_app" || excess {
		t.Fatalf("unexpected orders application privileges (role=%q excess=%t)", role, excess)
	}

	pgtest.RequireCreateTableDenied(t, ctx, pool)
	pgtest.RequirePeerDatabaseDenied(t, ctx, pool, "CATALOG_DATABASE_URL")
}
