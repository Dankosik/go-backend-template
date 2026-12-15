// Package postgres stores immutable Orders drafts in PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/shop/services/orders/internal/orders"
)

// Repository uses the caller's Orders pool.
type Repository struct{ pool *pgxpool.Pool }

var _ orders.Repository = (*Repository)(nil)

func New(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

const columns = `id::text, product_id, title, unit_price_minor, currency`
const find = `SELECT ` + columns + ` FROM public.drafts WHERE buyer_id = $1 AND request_key = $2`
const insert = `INSERT INTO public.drafts
	(buyer_id, request_key, product_id, title, unit_price_minor, currency)
	VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (buyer_id, request_key) DO NOTHING
	RETURNING ` + columns

// Ready plans both statements as the application role. EXPLAIN without
// ANALYZE checks permissions and the conflict arbiter without writing a row.
func (r *Repository) Ready(ctx context.Context) error {
	if _, err := r.pool.Exec(ctx, "EXPLAIN "+find, "probe", "probe"); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, "EXPLAIN "+insert, "probe", "probe", "probe", "probe", int64(0), "RUB")
	return err
}

func scan(row pgx.Row) (orders.StoredDraft, error) {
	var d orders.Draft
	i := &d.Item
	if err := row.Scan(&d.ID, &i.ProductID, &i.Title, &i.UnitPriceMinor, &i.Currency); err != nil {
		return orders.StoredDraft{}, err
	}
	d.Status = "draft"
	// Orders accepts only snapshots matching all three original input fields.
	return orders.StoredDraft{Draft: d, Input: orders.CreateInput{
		ProductID: i.ProductID, ExpectedPriceMinor: i.UnitPriceMinor, Currency: i.Currency,
	}}, nil
}

func (r *Repository) Find(ctx context.Context, key orders.RequestKey) (orders.StoredDraft, bool, error) {
	d, err := scan(r.pool.QueryRow(ctx, find, key.BuyerID, key.Key))
	if errors.Is(err, pgx.ErrNoRows) {
		return orders.StoredDraft{}, false, nil
	}
	return d, err == nil, err
}

func (r *Repository) InsertOrLoad(ctx context.Context, key orders.RequestKey, input orders.CreateInput, item orders.ItemSnapshot) (orders.StoredDraft, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return orders.StoredDraft{}, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup) // No-op after Commit, even on a lost reply.
	}()

	d, err := scan(tx.QueryRow(ctx, insert, key.BuyerID, key.Key, input.ProductID, item.Title, input.ExpectedPriceMinor, input.Currency))
	if errors.Is(err, pgx.ErrNoRows) {
		// The winner may have committed after the INSERT took its snapshot.
		// This second statement sees that immutable, already committed row.
		return scan(tx.QueryRow(ctx, find, key.BuyerID, key.Key))
	}
	if err != nil {
		return orders.StoredDraft{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		if pgconn.SafeToRetry(err) || errors.Is(err, pgx.ErrTxCommitRollback) {
			return orders.StoredDraft{}, err
		}
		return orders.StoredDraft{}, orders.ErrOutcomeUnknown
	}
	return d, nil
}
