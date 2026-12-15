package worker

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"sync/atomic"
	"time"

	"example.com/shop/internal/platform/bootstrap"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
)

type Options struct {
	Name              string
	Interval, Timeout time.Duration
}

type health struct {
	failed   bool
	deadline time.Time
}

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_. -]{0,63}$`)

func Start(startup context.Context, app *bootstrap.App, opts Options, job func(context.Context) error) (func(context.Context) error, error) {
	if err := startup.Err(); err != nil {
		return nil, err
	}
	if app == nil || job == nil || !validName.MatchString(opts.Name) || opts.Interval <= 0 || opts.Timeout <= 0 {
		return nil, errors.New("invalid worker configuration")
	}
	var state atomic.Pointer[health]
	app.AddWorker(func(ctx context.Context) {
		defer state.Store(&health{failed: true})
		timer := time.NewTimer(opts.Interval)
		defer timer.Stop()
		failed := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if ctx.Err() != nil {
				return
			}
			deadline := time.Now().Add(opts.Timeout)
			state.Store(&health{failed: failed, deadline: deadline})
			failed = !invoke(ctx, opts.Name, deadline, job)
			state.Store(&health{failed: failed})
			timer.Reset(opts.Interval)
		}
	})
	return func(ctx context.Context) error {
		current := state.Load()
		if current != nil && (current.failed || !current.deadline.IsZero() && !time.Now().Before(current.deadline)) {
			return errors.New("worker unavailable")
		}
		return ctx.Err()
	}, nil
}

func invoke(parent context.Context, name string, deadline time.Time, job func(context.Context) error) (success bool) {
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	ctx, span := otel.Tracer("example.com/shop/internal/platform/worker").Start(ctx, name)
	defer span.End()
	start := time.Now()
	defer func() {
		if recover() != nil {
			span.SetStatus(codes.Error, "")
			slog.ErrorContext(ctx, "worker job panicked", "duration", time.Since(start))
		}
	}()
	err := ctx.Err()
	if err == nil {
		err = job(ctx)
	}
	end := time.Now()
	duration := end.Sub(start)
	switch {
	case parent.Err() != nil:
		slog.InfoContext(ctx, "worker job canceled", "duration", duration)
	case ctx.Err() != nil || !end.Before(deadline):
		span.SetStatus(codes.Error, "")
		slog.WarnContext(ctx, "worker job timed out", "duration", duration)
	case err != nil:
		span.SetStatus(codes.Error, "")
		slog.WarnContext(ctx, "worker job failed", "duration", duration)
	default:
		slog.InfoContext(ctx, "worker job completed", "duration", duration)
		return true
	}
	return false
}
