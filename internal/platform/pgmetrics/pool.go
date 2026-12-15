// Package pgmetrics connects a single process-lifetime pool to OpenTelemetry.
// Programs without metric export can use pg without importing the SDK here.
package pgmetrics

import (
	"log/slog"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
)

// Record registers the pool once, after the process has installed its provider.
// The provider owns the observer until shutdown. Do not register rotating pools.
func Record(pool *pgxpool.Pool) {
	// Replace the default host:port/database label before collection. Never
	// attach a SQL tracer or allow a pool name to be derived from credentials.
	err := otelpgx.RecordStats(pool, otelpgx.WithStatsAttributes(semconv.DBClientConnectionPoolName("primary")))
	if err != nil {
		slog.Warn("pool metrics registration failed")
	}
}
