package observe

import (
	"context"
	"errors"

	"example.com/shop/internal/platform/server"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

func RegisterAdmission(a *server.Admission) error {
	m := otel.Meter("example.com/shop/internal/platform/observe")
	active, activeErr := m.Int64ObservableGauge("shop.server.admission.active", metric.WithUnit("{handler}"))
	limit, limitErr := m.Int64ObservableGauge("shop.server.admission.limit", metric.WithUnit("{handler}"))
	rejected, rejectedErr := m.Int64ObservableCounter("shop.server.admission.rejected", metric.WithUnit("{request}"))
	saturated, saturatedErr := m.Float64ObservableCounter("shop.server.admission.saturated.time", metric.WithUnit("s"))
	elapsed, elapsedErr := m.Float64ObservableCounter("shop.server.admission.elapsed.time", metric.WithUnit("s"))
	if err := errors.Join(activeErr, limitErr, rejectedErr, saturatedErr, elapsedErr); err != nil {
		return err
	}
	_, err := m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		s := a.Snapshot()
		o.ObserveInt64(active, int64(s.Active))
		o.ObserveInt64(limit, int64(s.Limit))
		o.ObserveInt64(rejected, s.Rejected)
		o.ObserveFloat64(saturated, s.Saturated.Seconds())
		o.ObserveFloat64(elapsed, s.Elapsed.Seconds())
		return nil
	}, active, limit, rejected, saturated, elapsed)
	return err
}
