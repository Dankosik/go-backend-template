package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/shop/services/catalog/internal/catalog"
)

type Repository struct{ pool *pgxpool.Pool }

var _ catalog.Repository = (*Repository)(nil)

func New(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

const publishedProducts = `SELECT id, title, coalesce(display_title, ''), unit_price_minor, currency
	FROM public.products WHERE published`

func (r *Repository) Ready(ctx context.Context) error {
	_, err := r.pool.Exec(ctx, publishedProducts+" LIMIT 0")
	return err
}

func (r *Repository) FindPublished(ctx context.Context, productID string) (catalog.Product, error) {
	var p catalog.Product
	err := r.pool.QueryRow(ctx, publishedProducts+" AND id = $1", productID).
		Scan(&p.ProductID, &p.Title, &p.DisplayTitle, &p.UnitPriceMinor, &p.Currency)
	if errors.Is(err, pgx.ErrNoRows) {
		return catalog.Product{}, catalog.ErrProductNotFound
	}
	if err != nil {
		return catalog.Product{}, err
	}
	return p, nil
}
