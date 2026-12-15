package domain

import (
	"context"
	"errors"

	"example.com/shop/internal/shared/productid"
)

var (
	ErrQuantity     = errors.New("invalid product or quantity")
	ErrNotFound     = errors.New("product not priced")
	ErrShortage     = errors.New("insufficient stock")
	ErrPrice        = errors.New("invalid unit price")
	ErrUnavailable  = errors.New("stock lookup unavailable")
	ErrInvalidStock = errors.New("inconsistent stock reply")
)

type Service struct {
	Price func(context.Context, string) (int64, error)
	Units func(context.Context, string) (int64, error)
}

func (s Service) Total(ctx context.Context, id string, qty int64) (int64, error) {
	if !productid.Valid(id) || qty < 1 || qty > 1000 {
		return 0, ErrQuantity
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	unit, err := s.Price(ctx, id)
	if err != nil {
		return 0, err
	}
	if unit < 0 || unit > 1_000_000_000 {
		return 0, ErrPrice
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	available, err := s.Units(ctx, id)
	if err != nil {
		return 0, err
	}
	if available < qty {
		return 0, ErrShortage
	}
	return unit * qty, nil
}
