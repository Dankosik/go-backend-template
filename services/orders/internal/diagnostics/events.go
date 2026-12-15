package diagnostics

import (
	"context"
	"log/slog"

	"example.com/shop/services/orders/internal/orders"
)

func Record(ctx context.Context, event orders.Event) {
	switch event {
	case orders.DraftReplayed:
		slog.InfoContext(ctx, "draft replayed")
	case orders.DraftLookupFailed:
		slog.WarnContext(ctx, "draft lookup failed")
	case orders.CatalogLookupFailed:
		slog.WarnContext(ctx, "catalog lookup failed")
	case orders.CommitUnknown:
		slog.WarnContext(ctx, "draft commit unknown")
	case orders.DraftWriteFailed:
		slog.WarnContext(ctx, "draft write failed")
	}
}
