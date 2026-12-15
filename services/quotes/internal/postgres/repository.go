package postgres

import (
	"context"
	"errors"

	"example.com/shop/services/quotes/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ Pool *pgxpool.Pool }

func (r Repository) Ready(ctx context.Context) error {
	_, err := r.Pool.Exec(ctx, "SELECT product_id, unit_minor FROM public.prices LIMIT 0")
	return err
}
func (r Repository) Price(ctx context.Context, id string) (int64, error) {
	var value int64
	err := r.Pool.QueryRow(ctx, "SELECT unit_minor FROM public.prices WHERE product_id=$1", id).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	return value, err
}
