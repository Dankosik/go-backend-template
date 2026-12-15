package app

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

func draftConfirmation() (func(context.Context, bool), error) {
	m := otel.Meter("example.com/shop/services/orders/internal/app")
	created, createErr := m.Int64Counter("shop.orders.draft.created", metric.WithUnit("{draft}"))
	replayed, replayErr := m.Int64Counter("shop.orders.draft.replayed", metric.WithUnit("{draft}"))
	if err := errors.Join(createErr, replayErr); err != nil {
		return nil, err
	}
	return func(ctx context.Context, inserted bool) {
		if inserted {
			created.Add(ctx, 1)
		} else {
			replayed.Add(ctx, 1)
		}
	}, nil
}
