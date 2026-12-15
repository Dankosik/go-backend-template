# Telemetry

## Wiring and lifecycle

1. For JSON logging alone, use [logging.Logger](../logging/logger.go). It works without the SDK or a collector. Pass the request context to RPCs and `InfoContext` or `ErrorContext`. An active span supplies `trace_id` and `span_id`.
2. For traces and metrics, read the endpoint with `server.CollectorEndpoint`. Call `observe.Start` once before creating `otelhttp` and `otelgrpc` handlers. An empty endpoint keeps trace correlation and disables export.
3. With export enabled and a single process-lifetime pool, call [pgmetrics.Record](../pgmetrics/pool.go) once after `pg.Open` or `pg.OpenVerified` succeeds. It uses `otelpgx.RecordStats` without tracing SQL. The meter provider retains the observer until shutdown. Do not register rotating pools.
4. Drain requests, then close clients and the pool. Call the stop function returned by `observe.Start` once with a fresh context bounded by the remaining shutdown budget. Final export gets at most five seconds within that budget. Unsent data may be lost.

Set `OTEL_EXPORTER_OTLP_ENDPOINT` to a trusted OTLP/HTTP base URL without credentials, query or fragment. Exporters append `/v1/traces` and `/v1/metrics` to the path. HTTPS is required outside local mode. Startup does not require a collector connection. Export failure alone does not affect readiness.

## Data boundaries

The logger preserves message text. Use fixed event names and keep request data and raw errors out of messages. Only top-level `status` (integer HTTP code 100–599) and `duration` (nonnegative `time.Duration`) are accepted from caller attributes. Other attributes and groups are dropped.

Operators and developers control the service name, `SERVICE_VERSION`, instrumentation names and metadata. Use public values only. Exported OTLP resources contain only `service.name` and `service.version`. Extra fields from `OTEL_RESOURCE_ATTRIBUTES` are discarded.

W3C Trace Context propagates between services, including `tracestate`. Baggage does not propagate. The exporter strips `tracestate` from OTLP spans. Decide separately which incoming context to accept and forward at trust boundaries. Sampling follows the parent's decision by default. Configure sampling through `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`.

## Reading the signals

Use synthetic data with the verbose [local collector](../../../docs/operations.md). Find the JSON log's `trace_id` and follow parent span IDs from the Orders HTTP server to its RPC client and the Catalog RPC server. Exported spans retain timing, kind and status. Raw URLs, method names and error descriptions are omitted.

The `http.server.request.duration`, `rpc.client.call.duration` and `rpc.server.call.duration` histograms show counts and latency. Group by `http.response.status_code` or `rpc.status_code`. Request IDs and idempotency keys stay out of labels. Exemplars are disabled.

Pool metrics have no pool, host or database labels. Compare `pgxpool.acquired_connections` with `pgxpool.max_connections`. The cumulative `pgxpool.empty_acquire_wait_time` measures nanoseconds spent waiting on successful acquisitions. Check `pgxpool.canceled_acquires` separately for cancellations, including timeouts.

## Adding a signal

The wildcard view filters attributes before aggregation. Keep a restrictive fallback when introducing a specialized view. Unmatched instruments can otherwise use the SDK default and retain private labels. Extend [TestTransportTelemetry](telemetry_test.go) to check a permitted outcome and a private marker in the actual OTLP payload. Verify both the expected totals and the absence of unwanted labels.

The current span limits discard links, events and attributes. If a public HTTP endpoint starts a fresh trace or a worker links a batch of messages, test the exported relationship as well as propagation. Review the link count, linked trace state and attributes before relaxing limits.
