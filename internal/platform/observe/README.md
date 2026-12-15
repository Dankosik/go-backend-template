# Telemetry

## Wiring and lifecycle

[bootstrap.Run](../bootstrap/app.go) and [pgapp.Run](../bootstrap/pgapp/app.go) own startup and flush in the full template. Use [httpx](../httpx/server.go), [grpcx](../grpcx) and [httpclient](../httpclient/client.go) for instrumented transports. Pass the incoming request context to every downstream call. The HTTP-only standalone project copies the signal entry point and uses logging without the exporter SDK.

When wiring a custom command directly, follow the same order.

1. For JSON logging alone, use [logging.Logger](../logging/logger.go). It works without the SDK or a collector. Pass the request context to RPCs and `InfoContext` or `ErrorContext`. An active span supplies `trace_id` and `span_id`.
2. For traces and metrics, read the endpoint with `server.CollectorEndpoint`. Call `observe.Start` once before creating `otelhttp` and `otelgrpc` handlers. An empty endpoint keeps trace correlation and disables export.
3. With export enabled and a single process-lifetime pool, call [pgmetrics.Record](../pgmetrics/pool.go) once after `pg.Open` succeeds. It uses `otelpgx.RecordStats` without tracing SQL. The meter provider retains the observer until shutdown. Do not register rotating pools.
4. Drain requests and close outgoing clients. Pass the stop function returned by `observe.Start` to `observe.FlushStep` before the database close step. Final export gets at most five seconds within the remaining shutdown budget. A timeout earlier in shutdown can still prevent export. Unsent data may be lost.

Set `OTEL_EXPORTER_OTLP_ENDPOINT` to a trusted OTLP/HTTP base URL without credentials, query or fragment. Exporters append `/v1/traces` and `/v1/metrics` to the path. HTTPS is required outside local mode. Startup does not require a collector connection. Export failure alone does not affect readiness.

## Collector identity and deadlines

The application owns the HTTP clients so it can reject redirects, including 307 and 308. Both exporters use the endpoint passed to `Start`. Leave it empty to disable delivery and ignore exporter settings. For each field below a nonempty signal setting takes precedence over the shared value. For example, `OTEL_EXPORTER_OTLP_TRACES_TIMEOUT` overrides `OTEL_EXPORTER_OTLP_TIMEOUT` for traces only. Use `METRICS` for the other signal.

| Shared setting | Meaning |
|---|---|
| `OTEL_EXPORTER_OTLP_CERTIFICATE` | PEM file with trusted collector roots. When absent, use the system trust store. |
| `OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE` | PEM client certificate chain for mutual TLS. |
| `OTEL_EXPORTER_OTLP_CLIENT_KEY` | Matching client key. Provide both client files together. |
| `OTEL_EXPORTER_OTLP_TIMEOUT` | Decimal milliseconds per export, 1–300000. Default 2000. The remaining shutdown deadline still applies. |

Use HTTPS when configuring any certificate or key. Invalid effective settings fail startup without including values in errors. Mount these files separately from service RPC credentials. Restart after rotation. An HTTPS forward proxy could request the collector client certificate during its own TLS handshake. Mutual TLS exports refuse that proxy route before dialing. Configure `NO_PROXY` for direct delivery or use an approved HTTP CONNECT proxy.

Only enable export once per process. The SDK can read environment settings again during construction. To avoid recording certificate paths in its internal diagnostics, enabled export disables the SDK's internal logger process-wide. The separate error handler still reports a fixed warning. Exporters do not follow redirects or schedule retries.

## Data boundaries

The logger preserves message text. Use fixed event names and keep request data and raw errors out of messages. Only top-level `status` (integer HTTP code 100–599) and `duration` (nonnegative `time.Duration`) are accepted from caller attributes. Other attributes and groups are dropped. In the full template, `bootstrap.Load` discards the standard `log` package's unstructured output because dependency diagnostics can include raw remote data. Use `slog` for application events.

Operators and developers control the service name, `SERVICE_VERSION`, instrumentation names and metadata. Use public values only. Exported OTLP resources contain `service.name` and `service.version`. To distinguish running replicas, set a unique public `SERVICE_INSTANCE_ID` per instance (1–128 ASCII letters, digits, periods, underscores or hyphens). Only this setting adds `service.instance.id`. Extra fields from `OTEL_RESOURCE_ATTRIBUTES` are discarded.

W3C Trace Context propagates between services, including `tracestate`. Baggage does not propagate. The exporter strips `tracestate` from OTLP spans. Decide separately which incoming context to accept and forward at trust boundaries. Sampling follows the parent's decision by default. Configure sampling through `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`.

## Reading the signals

Use synthetic data with the verbose [local collector](../../../docs/operations.md). Find the JSON log's `trace_id` and follow parent span IDs from the Orders HTTP server to its RPC client and the Catalog RPC server. Exported spans retain timing, kind and status. Raw URLs, method names and error descriptions are omitted.

The `http.server.request.duration`, `rpc.client.call.duration` and `rpc.server.call.duration` histograms show counts and latency. Group by `http.response.status_code` or `rpc.status_code`. Request IDs and idempotency keys stay out of labels. Exemplars are disabled.

Pool metrics have no pool, host or database labels. Compare `pgxpool.acquired_connections` with `pgxpool.max_connections`. The cumulative `pgxpool.empty_acquire_wait_time` measures nanoseconds spent waiting on successful acquisitions. Check `pgxpool.canceled_acquires` separately for cancellations, including timeouts.

## Public handler admission

The full template passes `app.Admission()` to its HTTP and unary gRPC servers. Each process shares one admission limit across public connections. With OTLP enabled, bootstrap registers the same counter used by the guard before serving requests. Admin-only workers skip registration. Health probes, open connections, gRPC decoding and work outside the guarded handler are excluded. None of these signals carry point attributes.

| Metric | Interpretation |
|---|---|
| `shop.server.admission.active` | Gauge of admitted handlers that have not yet returned. Cancellation alone does not release a slot. |
| `shop.server.admission.limit` | Gauge of the configured `MAX_IN_FLIGHT`. Zero in telemetry means unlimited. Leave the environment variable unset for that mode. |
| `shop.server.admission.rejected` | Requests refused by this guard because all slots were taken. Other HTTP 503 or RPC errors do not increment it. |
| `shop.server.admission.saturated.time` | Total seconds with all slots occupied, including any interval still open when read. Unlimited admission reports zero. |
| `shop.server.admission.elapsed.time` | Total seconds since this guard was created, using the same clock as saturated time. |

For each replica, divide the increase in saturated seconds by the increase in elapsed seconds over the same window. Skip resets and empty intervals. For delta exports divide the two interval totals directly. For example, 12 seconds at capacity in 60 seconds means 20% saturation even if both snapshots show zero active handlers. Across replicas, sum the increases before dividing and also inspect individual hot replicas.

## Confirmed Orders operations

`shop.orders.draft.created` counts a new draft only after a confirmed commit. `shop.orders.draft.replayed` counts a matching stored result, including a concurrent insert loser that loads the winner. Conflicting inputs, errors and unconfirmed commits count toward neither. A later successful retry of an already stored draft counts as a replay.

These counters measure service outcomes before the HTTP response is written. They cannot establish client delivery or replace a database audit. Compare them with HTTP outcomes and pool waits. Never attach buyer IDs, draft IDs or keys.

## Adding a signal

The wildcard view filters attributes before aggregation. Keep a restrictive fallback when introducing a specialized view. Unmatched instruments can otherwise use the SDK default and retain private labels. Extend [TestTransportTelemetry](telemetry_test.go) to check a permitted outcome and a private marker in the actual OTLP payload. Verify both the expected totals and the absence of unwanted labels.

The current span limits discard links, events and attributes. If a public HTTP endpoint starts a fresh trace or a worker links a batch of messages, test the exported relationship as well as propagation. Review the link count, linked trace state and attributes before relaxing limits.

## Go runtime

With OTLP enabled, the existing reader samples [runtime/metrics](https://pkg.go.dev/runtime/metrics) at collection time. These process measurements carry no point attributes. Use a distinct `SERVICE_INSTANCE_ID` for each replica. The `go.*` names follow [OpenTelemetry's Go conventions](https://opentelemetry.io/docs/specs/semconv/runtime/go-metrics/). The `shop.go.*` names are local extensions.

| Signals | Interpretation |
|---|---|
| `go.processor.limit`, `go.config.gogc`, `go.memory.limit` | Effective parallelism, configured heap growth percentage and soft limit in bytes. Disabled GOGC and unlimited memory omit the corresponding point. Numeric zero is valid. Values above 100 retain the configured percentage. |
| `go.memory.used`, `shop.go.memory.gc.live`, `go.memory.gc.goal` | Runtime total minus released heap pages, live heap at the last GC and current heap goal, all in bytes. Compare with container usage separately. |
| `go.memory.allocated`, `go.memory.gc.cycles` | Allocated bytes and completed cycles. Compare rates at similar traffic. |
| `shop.go.gc.cpu.time`, `shop.go.gc.mark.idle.time`, `shop.go.gc.mark.assist.time` | Estimated GC CPU seconds. Total already includes idle marking and allocation assists. |
| `shop.go.gc.limiter.last_enabled_cycle` | Last GC cycle with CPU limiting. Zero means never. Investigate increases alongside memory pressure and latency. |
| `go.goroutine.count`, `shop.go.goroutine.runnable`, `shop.go.thread.count` | Live goroutines, approximate runnable goroutines waiting for execution and Go-owned OS threads. |
| `shop.go.mutex.wait.time` | Total seconds spent waiting on mutexes across goroutines. |

Allocation, cycle, CPU and mutex counters export cumulative values by default. Check the exporter's temporality before calculating rates. Account for process restarts before combining replicas.
