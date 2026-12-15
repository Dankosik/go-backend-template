package postgres

import (
	"context"
	"errors"

	"example.com/shop/services/inventory/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ Pool *pgxpool.Pool }

func (r Repository) Ready(ctx context.Context) error {
	_, err := r.Pool.Exec(ctx, "SELECT product_id, units_on_hand FROM public.stock LIMIT 0")
	return err
}
func (r Repository) Units(ctx context.Context, id string) (int64, error) {
	var value int64
	err := r.Pool.QueryRow(ctx, "SELECT units_on_hand FROM public.stock WHERE product_id=$1", id).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	return value, err
}
