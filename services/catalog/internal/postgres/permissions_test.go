//go:build integration

package postgres_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"example.com/shop/internal/platform/pgtest"
)

func TestApplicationPermissions(t *testing.T) {
	ctx := pgtest.Context(t)
	config := pgtest.Config(t, "CATALOG_DATABASE_URL")
	pool := pgtest.OpenPool(t, ctx, config)
	var role string
	var excess bool
	err := pool.QueryRow(ctx, `SELECT current_user, has_table_privilege(current_user, 'public.products', 'INSERT,UPDATE,DELETE,TRUNCATE')`).Scan(&role, &excess)
	if err != nil || role != "catalog_app" || excess {
		t.Fatalf("unexpected catalog application privileges (role=%q excess=%t)", role, excess)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal("cannot begin DDL permission check")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `CREATE TABLE public.permission_probe (n integer)`)
	pgtest.RequireDenied(t, err)

	// Keep this role's credentials, changing only the destination database.
	foreign := config.ConnConfig.Copy()
	foreign.Database = pgtest.Config(t, "ORDERS_DATABASE_URL").ConnConfig.Database
	conn, err := pgx.ConnectConfig(ctx, foreign)
	if err == nil {
		_ = conn.Close(ctx)
		t.Fatal("application role connected to peer database")
	}
	pgtest.RequireDenied(t, err)
}
