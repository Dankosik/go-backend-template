package budget

import (
	"context"
	"time"
)

func Child(ctx context.Context, timeout, reserve time.Duration) (context.Context, context.CancelFunc) {
	now := time.Now()
	if end, ok := ctx.Deadline(); ok {
		remaining := end.Sub(now)
		reserved := max(0, min(reserve, remaining/2))
		timeout = min(timeout, remaining-reserved)
	}
	return context.WithDeadline(ctx, now.Add(timeout))
}
