package domain

import (
	"context"
	"errors"
)

type Planner struct {
	Units func(context.Context, string) (int64, error)
}

func (p Planner) Needed(ctx context.Context, product string) (int64, error) {
	count, err := p.Units(ctx, product)
	if err != nil {
		return 0, err
	}
	if count < 0 {
		return 0, errors.New("invalid stock")
	}
	if count >= 10 {
		return 0, nil
	}
	return 20 - count, nil
}
