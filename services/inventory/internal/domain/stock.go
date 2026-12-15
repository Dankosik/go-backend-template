package domain

import (
	"context"
	"errors"

	"example.com/shop/internal/shared/productid"
)

var (
	ErrInvalid  = errors.New("invalid product")
	ErrNotFound = errors.New("unknown product")
	ErrCorrupt  = errors.New("negative stock")
)

type Stock struct {
	Units func(context.Context, string) (int64, error)
}

func (s Stock) Lookup(ctx context.Context, id string) (int64, error) {
	if !productid.Valid(id) {
		return 0, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	units, err := s.Units(ctx, id)
	if err != nil {
		return 0, err
	}
	if units < 0 {
		return 0, ErrCorrupt
	}
	return units, nil
}
