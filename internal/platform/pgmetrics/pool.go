package pgmetrics

import (
	"log/slog"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
)

func Record(pool *pgxpool.Pool) {

	err := otelpgx.RecordStats(pool, otelpgx.WithStatsAttributes(semconv.DBClientConnectionPoolName("primary")))
	if err != nil {
		slog.Warn("pool metrics registration failed")
	}
}
