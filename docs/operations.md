# Operate the local example

Use synthetic data and publish ports only on loopback. Orders assigns every request to the same test buyer, `demo-buyer`, and refuses to start outside `APP_ENV=local`. Local gRPC runs without TLS by default. The test stack uses mTLS to verify service certificates. Buyers need separate [authentication and authorization](../SECURITY.md).

For `just run <name>` and `just migrate <name>`, leave `APP_ENV` unset or set it to `local`. Both recipes select the local profile. Any other value, including an empty string, fails the recipe. This also affects checks that invoke `just migrate`.

## Addresses and budgets

Use the [runtime guide](runtime.md) to choose CPU, memory and concurrency settings. Compare pool pressure with per-instance signals from the [telemetry guide](../internal/platform/observe/README.md).

| Process | Public address | Admin address | Other settings |
|---|---|---|---|
| Catalog | `GRPC_ADDR=127.0.0.1:9090` | `ADMIN_ADDR=127.0.0.1:8081` | Requires `00002_display_title.sql`. |
| Orders | `HTTP_ADDR=127.0.0.1:8080` | `ADMIN_ADDR=127.0.0.1:8082` | `CATALOG_TARGET=127.0.0.1:9090`, `REQUEST_TIMEOUT=2s`, `CATALOG_TIMEOUT=500ms`. |

Each process needs its own `DATABASE_URL`. Both default to `DB_MAX_CONNS=10`, `STARTUP_TIMEOUT=5s`, `SHUTDOWN_TIMEOUT=10s`, `SERVICE_VERSION=dev` and `LOG_LEVEL=info`. `just up` binds PostgreSQL to local port 55432 unless `DB_PORT` overrides it. `just down` preserves the data volume.

The pool parses the DSN first. A valid `pool_max_conns` in the DSN is then overridden by `DB_MAX_CONNS` or its default. Keep both minimum connection counts at zero. Budget connections across all replicas, including overlapping revisions during an upgrade.

On the admin address, `GET /livez` checks that the process can respond. `GET /readyz` gives the service 500 ms to check its own database. Catalog checks column access. [Orders](../services/orders/README.md) checks write mode and query plans. Readiness drops during shutdown. Startup checks can fail before ports open. A `503` from `/readyz` means the request reached a running process.

## Settings shared by Catalog and Orders

| Variable | Requirement or default |
|---|---|
| `APP_ENV` | Required. Use `local` for the demo. Only Catalog supports `production`. |
| `DATABASE_URL` | Service-specific DSN with application privileges. |
| `DB_MAX_CONNS` | Default 10, range 1–1024. Keep DSN options `pool_min_conns` and `pool_min_idle_conns` at zero for bounded startup. |
| `LOG_LEVEL`, `SERVICE_VERSION` | Default to `info` and `dev`. Version appears in logs and telemetry. |
| `STARTUP_TIMEOUT`, `SHUTDOWN_TIMEOUT` | Default to 5s and 10s. Positive durations up to 5m. |
| `READINESS_DRAIN_DELAY` | Optional route withdrawal time, default zero. Must be nonnegative and shorter than `SHUTDOWN_TIMEOUT`. |
| `MAX_IN_FLIGHT` | Optional nonblocking public handler limit per process. Leave unset or empty for unlimited, otherwise set a decimal integer from 1 to 1000000. |
| `TLS_CA_FILE`, `TLS_CERT_FILE`, `TLS_KEY_FILE` | Supply all three paths for gRPC mTLS. Only local mode permits omitting all three. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Base OTLP/HTTP URL. An empty value disables export and pool metric registration. |

## Overload and handler failures

Set `MAX_IN_FLIGHT` separately for each process, based on the workload and available downstream capacity. Unset or empty keeps the previous unlimited behavior. Each public HTTP stack or unary gRPC server gets a single limit shared across connections. Admission happens before application work and does not wait for a slot. This does not cap open sockets or gRPC message decoding. Admin probes use separate handlers and can still fail when their database pool is busy.

On overload Orders returns `503 overloaded` and Catalog returns `RESOURCE_EXHAUSTED`. Orders treats a refused Catalog lookup as `503 catalog_unavailable`. Keep the original request key if retrying. When Orders rejects an HTTP/1 request before reading a declared or chunked body, it closes the connection without waiting for the upload. A fully read body still allows connection reuse.

An application handler panic logs a fixed error event. Orders can still send `500 internal_error` before committing a response. Recovery cannot establish how much of the upload was read, so it closes HTTP/1 connections for requests with an announced body. After headers or a flush the transport aborts the response. A committed draft can survive either failure. Catalog returns `INTERNAL` on a unary handler panic. This policy covers the handler goroutine only. Never put request values in panic diagnostics.

With OTLP enabled, compare [handler saturation and confirmed Orders operations](../internal/platform/observe/README.md#public-handler-admission) per `SERVICE_INSTANCE_ID`. Check the increase in `shop.server.admission.rejected` on each service to locate refusals. If saturation rises with database waits, investigate the pool and slow queries before increasing the admission limit. Separate new writes from replays when comparing throughput.

## Troubleshooting

If `/readyz` succeeds but new drafts fail, inspect the unique constraint and index on `(buyer_id, request_key)`. Planning the insert can succeed with a deferrable constraint that fails at execution time. Check actual writes on a disposable migrated database.

Rotate TLS credentials by first distributing the overlapping trust bundle. Restart instances in stages, verify both old and new peers, then rotate leaf certificates and restart again. Keep the old trust roots until rollback to the old certificates is no longer needed. Rehearse gRPC, PostgreSQL and OTLP separately. The examples load TLS material at startup.

Shutdown steps run in order under one deadline. A `forcing request shutdown` warning precedes forced interruption. On total budget exhaustion, the error names the active step (for example `requests`, `workers`, `catalog client`, `database` or `telemetry`) and its elapsed time. The process exits unsuccessfully even when cleanup remains blocked.

When `Serve` returns, readiness fails immediately. `READINESS_DRAIN_DELAY` defaults to zero. A nonnegative duration shorter than `SHUTDOWN_TIMEOUT` keeps the public listener serving during route withdrawal. Choose it from measurements at the actual load balancer. This delay uses the same shutdown budget. With zero delay the public listener begins closing immediately.

Admin remains available during the public drain. While reachable, `/readyz` reports 503 and `/livez` reports 200. Graceful shutdown gets 80% of the time remaining after the delay, then both listeners can be forced closed. Use `listeners.DrainStep(cfg.ReadinessDrainDelay)` inside `server.Shutdown`. Calling `Drain` directly requires a deadline. An expired deadline bounds the wait, but a handler that ignores cancellation may still be running. Do not treat a timeout as a successful join.

| Symptom | Action |
|---|---|
| Database unavailable | Check the instance, network, database name, application privileges and pool utilization. Test as the application role. Restore access and wait for `/readyz` to return `200`. A database outage alone does not require restarting services. |
| Orders reads succeed but readiness returns `503` | Run `SHOW transaction_read_only` as the application role on the same node. Verify that the node accepts writes, the role has INSERT and the unique constraint on `(buyer_id, request_key)` is `NOT DEFERRABLE`. |
| Connection works but schema checks fail | With Goose configured for the correct database and migrator, run `goose -dir services/<name>/migrations status`. Compare with the release record, columns and grants. Expect Catalog 2 and Orders 1. Investigate interrupted work before proceeding. Preserve applied migrations and volumes. Keep DDL privileges off the application role. |
| New drafts stall but replays succeed | Check Catalog readiness, `CATALOG_TARGET`, the certificate name, trusted roots and RPC latency. Compare `CATALOG_TIMEOUT` with the remaining request budget. Orders reserves half that remainder, up to 100 ms, for persistence. The adapter does not retry. Replays only need the Orders database. |
| Shutdown interrupted | Stop sending traffic. Record the signal, readiness, active work and exit time. Allow more than `SHUTDOWN_TIMEOUT` externally. Check pending RPCs, SQL and unreleased pool connections. Clients and pools close after handlers drain. A draft might persist even if the response was lost. |

A dropped HTTP response can follow a successful commit. A `503 outcome_unknown` means Orders itself missed confirmation from PostgreSQL. In either case, **retry for the same buyer with the original key and input**. Compare the returned ID and snapshot.

## Diagnose Orders 503s

Save one time window of JSON logs as `orders.ndjson`, one record per line. Count the [HTTP problem codes](../api/http/orders.md#failures-and-recovery) once per attempt. These events log at `WARN`, so `LOG_LEVEL=error` hides them. The counts include attempted responses even if the client disconnected. Readiness failures and transport refusals during shutdown can return a bare `503` outside these counts.

```sh
jq -r 'select(.service == "orders" and .status == 503) | .msg |
  select(. == "outcome_unknown" or . == "catalog_unavailable" or
         . == "authorization_unavailable" or . == "overloaded" or
         . == "request_canceled")' orders.ndjson | sort | uniq -c
```

| Code | First action |
|---|---|
| `outcome_unknown` | Check Orders database connectivity around commit. Recover the possibly saved draft with the original buyer, key and input. |
| `catalog_unavailable` | Check Catalog readiness, RPC latency, mTLS and admission limits. This attempt stopped before insertion. |
| `authorization_unavailable` | Check the access provider and its buyer mapping. Orders never reached the draft lookup. Keep access checks enabled. |
| `overloaded` | Check Orders handler saturation and downstream waits. Reduce traffic before raising `MAX_IN_FLIGHT`. |
| `request_canceled` | Check client disconnects and shutdown timing. Confirm the outcome before starting another operation. |

Use the [stage events](#traces-and-pool-pressure) to investigate a cause. For example, `draft commit unknown` and `outcome_unknown` can describe the same attempt. Keep stage events out of the totals.

## Traces and pool pressure

Run `just telemetry`. Before starting both services, set `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318`, adjusting for `OTEL_PORT`. Submit a fresh key. Use the Orders JSON log's `trace_id` to find the incoming HTTP request, outbound RPC and Catalog call in `docker compose -f dev/compose.yaml logs collector`. Export failure alone does not affect readiness.

Compare `pgxpool.acquired_connections` with `pgxpool.max_connections` per service. Check changes in both `pgxpool.empty_acquire_wait_time` and `pgxpool.canceled_acquires`. The first counts wait time for successful acquisitions. A timeout may increase only the second. See [telemetry details](../internal/platform/observe/README.md).

Use the trace ID to pair the HTTP outcome with an Orders event. The event names the operation that failed. Pool pressure and a blocked SQL statement can both cause a deadline at that stage.

| Event | Interpretation |
|---|---|
| `draft lookup failed` | Check the Orders pool and the initial read. This attempt never called Catalog. |
| `catalog lookup failed` | Check the RPC deadline, connectivity and product data. Normal hidden or missing products do not trigger this warning. |
| `draft write failed` | Check the write transaction, lock waits and constraints. A competing attempt can still succeed. |
| `draft commit unknown` | Recover with the original buyer, key and input. Do not start a new operation. |
| `draft replayed` | The initial read returned a matching stored draft. A concurrent insert loser can also return the winner without this event. |

`draft confirmed` means the server has a confirmed result. A dropped response can still prevent the caller from receiving it. Application and transport logs contain distinct events for one request. Count HTTP outcomes once.

## Failure and recovery checks

`just integration` covers an existing Catalog row through migration 1 to 2, repeated migrations, permissions, concurrent writes and busy pool metrics. The lost-confirmation test commits a real transaction and simulates a dropped `COMMIT` reply. Separate cases distinguish a cancellation before dispatch and a confirmed rollback. Both application entry points run against PostgreSQL under `-race`. The tests verify production Catalog refuses a plaintext database, the local RPC works over mTLS and Orders rejects an excess request without losing the saved draft.

After `just images`, run `just smoke`. A collector and temporary certificates support these checks against the actual images.

- Catalog rejects TLS 1.2 and missing or untrusted client certificates. A trusted TLS 1.3 client completes an RPC after each refusal.
- Orders drops readiness in read-only mode, on loss of INSERT and on removal of the unique constraint. Tests cover replay and fresh requests while Catalog is down, health during a database outage and recovery.
- On `SIGTERM` during an insert, releasing the lock within the drain window allows a `201` response and exit code 0. Holding it past that window forces shutdown and exit code 1.
- The test Collector writes length-prefixed OTLP protobuf batches to a disposable directory. [Go assertions](../tests/smoke/telemetry_test.go) check the parent chain across three spans, service and replica identity, duration histograms and both pools' metrics. The synthetic private marker must be absent from the exported batches and process logs. The interactive `just telemetry` recipe keeps the readable debug exporter.

The [test script](../dev/test-stack.sh) creates an isolated Compose project on free ports per run and removes its resources on exit. It starts and stops the container pairs. [Go smoke tests](../tests/smoke) hold the SQL lock, wait for the blocked insert, verify the container identity before signaling, and compare persisted results across restarts. Keep request keys, buyer IDs, bodies and connection strings out of diagnostics.
