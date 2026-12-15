# Choosing dependencies

Start with the guarantee a caller needs. Use the [standalone HTTP project](adopt.md) for a small service. Keep PostgreSQL, gRPC and the OpenTelemetry SDK optional. The [shop](architecture.md) shows how to combine them. An indirect requirement in the shop can still add a new module to a generated project.

## Decisions in this template

| Responsibility | Default | What the service owns |
|---|---|---|
| Startup and shutdown | [Bootstrap](../internal/platform/bootstrap/app.go) and [ordered shutdown steps](../internal/platform/server/listeners.go) | Wire adapters in the service, define readiness and register cleanup on acquisition. The process shares a single budget for drain, clients, telemetry and pool shutdown. |
| Configuration | `os.LookupEnv` when absence differs from empty, decimal `strconv.ParseInt` and `time.ParseDuration` | Validate ranges and relationships. Identify the bad setting without printing its value. |
| Identifiers | Service-owned validation rules. [Go 1.27 `uuid`](https://pkg.go.dev/uuid) for new v4/v7 IDs needed before a write. PostgreSQL generates existing draft IDs. | Keep published formats stable. Time-ordered IDs cannot establish transaction commit order. |
| HTTP | `net/http`, `http.MaxBytesReader`, [JSON v2](https://pkg.go.dev/encoding/json/v2) and the [Orders problem contract](../api/http/orders.md) | Authorize every attempt before replay, bound body reads, reject unknown and duplicate fields, distinguish missing from zero and preserve error codes. |
| gRPC | Buf, Go generators and grpc-go | Preserve deadlines, validate the encoded size and bind the reply to the requested product. Keep generated types in adapters. |
| PostgreSQL | pgxpool, [pgx.Batch](https://pkg.go.dev/github.com/jackc/pgx/v5#Batch), `CollectRows`, Goose and [advisory Squawk checks](release.md#review-new-migrations) | Review new DDL, privileges, transaction boundaries, key scope and [unknown commit recovery](../services/orders/internal/postgres/recovery_test.go). |
| Diagnostics | `log/slog`, otelhttp, otelgrpc and [otelpgx.RecordStats](https://github.com/exaring/otelpgx/blob/v0.14.0/meter.go) | Use fixed events, approved dimensions and a single process-lifetime pool. Follow [telemetry boundaries](../internal/platform/observe/README.md). |
| Verification | `testing`, `httptest`, `testing/synctest`, PostgreSQL, Compose and [goleak](https://pkg.go.dev/go.uber.org/goleak#VerifyTestMain) | The `server`, `observe`, `pg` and both service `app` suites check for leftover goroutines at process exit. In sequential tests use [logtest.SetDefault](../internal/platform/logtest/default.go) to capture logs or `logtest.PreserveDefaults` before the app installs its own logger. Both restore `slog` and the standard logger at cleanup. |

## When to add another tool

The choices below are candidates for the service that encounters the need. Before importing one, name the code it replaces, the remaining failure mode and the team that will maintain it. Keep the integration local until multiple consumers require the same guarantee. Keep service protocols, domain policy and data ownership out of `internal/platform`.

[Identity](#identity-and-access) · [HTTP and RPC](#http-and-rpc-contracts) · [Concurrency](#concurrency-and-resilience) · [Storage and delivery](#data-jobs-and-events) · [Operations](#telemetry-and-operations) · [Other recurring work](#other-recurring-work)

### Identity and access

| Trigger | First choice | Conditions and limits |
|---|---|---|
| The first real buyer | Replace `localDemoBuyer` in the [Orders app](../services/orders/internal/app/run.go). Authenticate the caller and authorize create or replay in the callback. | Derive a stable internal buyer from verified issuer, organization and subject. Enforce current permissions on every attempt. Keep the production refusal until [isolation and outage tests](../SECURITY.md) pass. Pass the server profile to [pg.Open](../internal/platform/pg/pool.go) so production enforces verified TLS. |
| Browser sign-in | [go-oidc/v3](https://pkg.go.dev/github.com/coreos/go-oidc/v3/oidc) and [x/oauth2](https://pkg.go.dev/golang.org/x/oauth2) for code exchange with PKCE | Bind state and nonce to the login. Check API access tokens separately. Use `http.CrossOriginProtection` for suitable cookie-backed routes and [jub0bs/cors](https://github.com/jub0bs/cors) only for approved cross-origin browser clients. |
| API access tokens | Prefer the issuer's resource-server SDK. For signed JWTs assess [jwt/v5](https://pkg.go.dev/github.com/golang-jwt/jwt/v5) with [keyfunc/v3](https://github.com/MicahParks/keyfunc). For wider JOSE requirements consider [jwx/v4](https://github.com/lestrrat-go/jwx) with [jwkfetch/v4](https://github.com/jwx-go/jwkfetch). | Pin issuer, audience, algorithms, token type, expiry and scopes. Require usable keys at startup, bound refresh and test rotation. A successful fetch can return an empty key set. For opaque tokens use [introspection](https://www.rfc-editor.org/rfc/rfc7662.html) with a revocation budget. |
| Service identity | Verified TLS and service-owned method permissions. [go-spiffe/v2](https://pkg.go.dev/github.com/spiffe/go-spiffe/v2/workloadapi) when a Workload API supplies identities and bundles. | Verify the expected peer and method. Rotate roots, client and server credentials. Account for existing connections. A service certificate alone grants no buyer rights. |
| Shared relationship-based permissions | [OpenFGA](https://openfga.dev/docs/interacting/consistency) or [SpiceDB](https://authzed.com/docs/spicedb/concepts/consistency) | Keep simple checks local. External policy adds a datastore, a latency budget and revocation consistency decisions. Fail closed when access cannot be established. |

### HTTP and RPC contracts

| Trigger | First choice | Conditions and limits |
|---|---|---|
| Route groups with distinct policies | [chi/v5](https://github.com/go-chi/chi) if `ServeMux` becomes repetitive | Exercise HEAD, 404/405, Allow, path escaping, cancellation and response deadlines on the mounted handler. |
| Independently released HTTP clients | [ogen](https://ogen.dev/) for spec-first clients. Assess [Huma](https://huma.rocks/) for a new code-first API and [oasdiff](https://github.com/oasdiff/oasdiff) for OpenAPI changes. | Run the [Orders input cases](../services/orders/internal/httpapi/handler_test.go). In isolated tests, ogen v1.27.0 accepted duplicate prices. Huma v2.41.0 needed strict casing and a size cap and still returned 422 for some 400 cases. Keep the current server decoder until the complete wire contract passes. |
| Repeated protobuf validation across producers | [Protovalidate](https://buf.build/docs/protovalidate/) (`buf.build/go/protovalidate`) | Keep business rules, price comparisons and reply identity checks local. Test earlier payloads against tightened rules even if `buf breaking` passes. |
| Several gRPC services or streaming interceptors | [go-grpc-middleware/v2](https://github.com/grpc-ecosystem/go-grpc-middleware) for recurring policies | Supply a sanitized recovery handler. The default [v2.3.4 panic error](https://github.com/grpc-ecosystem/go-grpc-middleware/blob/v2.3.4/interceptors/recovery/interceptors.go) includes the panic and stack. Test stream and unary failures separately. |
| A load balancer consumes [gRPC health](https://grpc.io/docs/guides/health-checking/) or connections are unevenly distributed | grpc-go `health` and, for measured connection skew, `keepalive.ServerParameters` | Drive health from the same readiness and drain state. Verify client configuration. Connection expiry adds reconnects and can interrupt long RPCs. |

### Concurrency and resilience

- Use the existing [HTTP and unary RPC guards](operations.md#overload-and-handler-failures) for panic containment and per-process admission. Set `MAX_IN_FLIGHT` from measured capacity. Overloaded requests are rejected before the handler runs. The HTTP guard reports a panic once. A custom error writer should return a safe response without logging it twice.
- For independent calls requiring all results, use [x/sync/errgroup](https://pkg.go.dev/golang.org/x/sync/errgroup). Bound fan-out. `SetLimit` can block submission. After `Wait` use the parent context for subsequent work. For a shared capacity limit, start with a bounded channel or [semaphore.Weighted](https://pkg.go.dev/golang.org/x/sync/semaphore) for unequal costs.
- Use [x/time/rate](https://pkg.go.dev/golang.org/x/time/rate) for a local token bucket. Bound per-tenant state. A process limit multiplies across replicas. Use [gobreaker/v2](https://github.com/sony/gobreaker) only after measuring repeated dependency failures. Exclude client cancellations and ordinary domain misses.
- For a proven repeatable operation use [backoff/v7](https://github.com/cenkalti/backoff/blob/v7.0.3/retry.go) with one retry owner, bounded attempts, jitter and a deadline passed into every call. Include SDK, proxy and [HTTP transport retries](https://pkg.go.dev/net/http#Transport) in the budget. A single keyed POST can reach its handler twice. `WithDisableRetry` still permits [transparent RPC retries](https://pkg.go.dev/google.golang.org/grpc#WithDisableRetry).
- Resolve `outcome_unknown` with the same authorized buyer, key and input. Never apply a generic retry policy to a transaction with an uncertain commit or a remote side effect without destination-level idempotency.

### Data, jobs and events

| Trigger | First choice | Conditions and limits |
|---|---|---|
| Many repetitive static SQL queries | [sqlc](https://docs.sqlc.dev/) with `pgx/v5` in the owning adapter | Review a nullable column, a dynamic filter and a schema change. Preserve a new statement snapshot when reading the winner of a conflict. [`sqlc verify`](https://docs.sqlc.dev/en/latest/howto/verify.html) sends schema and queries to a cloud service. Review data sharing before enabling it. |
| Recurring database failures | [pgerrcode](https://pkg.go.dev/github.com/jackc/pgerrcode) for SQLSTATE names | Check the specific constraint. Retry a complete transaction only after a known abort. Keep the populated [migration and rollback matrix](release.md). Check [PgBouncer pooling mode](https://www.pgbouncer.org/features.html) before relying on prepared statements or `LISTEN`. |
| A job must survive a restart and commit with a local write | [River](https://riverqueue.com/docs/transactional-enqueueing) with `riverpgxv5` | Enqueue only on the winning write in the same transaction. Verify [producer privileges](https://github.com/riverqueue/river/blob/v0.51.2/riverdriver/riverpgxv5/internal/dbsqlc/river_job.sql#L278-L336), migration ownership, worker shutdown and recovery of discarded jobs. A retry can repeat an external effect. |
| Independent consumers need a historical fact | A service-owned transactional outbox with a bounded relay. Evaluate [Debezium](https://github.com/debezium/debezium/blob/main/documentation/modules/ROOT/pages/transformations/outbox-event-router.adoc) where CDC is operated. | Store an immutable event with a stable ID and schema version in the winning transaction. Confirm publication before marking it sent. Plan for duplicate delivery, ordering, retention and replication slot lag. |
| Retained log with partitions | [franz-go/kgo](https://pkg.go.dev/github.com/twmb/franz-go/pkg/kgo) for Kafka | With `DisableAutoCommit` use `CommitRecords` for the completed prefix per partition and check the result. [`MarkCommitRecords`](https://github.com/twmb/franz-go/blob/v1.22.4/pkg/kgo/consumer_group.go#L3300-L3308) only works with `AutoCommitMarks`, which is incompatible with `DisableAutoCommit`. Test group restart and revocation. |
| Durable subject-based delivery | [NATS JetStream](https://pkg.go.dev/github.com/nats-io/nats.go/jetstream) pull consumers | Bound batches, pending acknowledgements and retries. Broker deduplication has a time window. For existing RabbitMQ infrastructure, verify [publisher confirms, returns and consumer acknowledgements](https://www.rabbitmq.com/docs/confirms) separately. |
| Long-running workflows with timers, approvals or compensation | [Temporal Go SDK](https://docs.temporal.io/develop/go/workflows/versioning) | Budget for workflow history, deterministic replay, idempotent activities and a separate service. Starting a workflow cannot atomically commit a PostgreSQL write. |

Commit the consumer's inbox identity and local effect together before acknowledging. Scope deduplication to the consumer, source and event. Keep it through the longest supported redelivery and repair window. For remote effects, preserve a destination-recognized key and reconcile lost replies. Monitor the oldest pending item and test a crash between effect and acknowledgement. Roll out compatible consumers before producers and preserve old payloads during rollback.

Use the native client when the application needs broker-specific receipts or partition controls. Consider [Watermill Forwarder](https://watermill.io/advanced/forwarder/) when several adapters already share its routing. Check what a successful publish confirms. For SQL queue mode, verify the selected release contains the [partial batch fix](https://github.com/ThreeDotsLabs/watermill-sql/pull/63) and test redelivery after an acknowledgement timeout.

Keep worker coordination in the owning app. Use [`server.ListenAdmin`](architecture.md#processes-without-a-public-listener) when a worker only needs probes. Stop claiming work before closing resources. [Additional commands](add-service.md#how-recipes-discover-commands) let one owner build and scale a worker separately.

### Telemetry and operations

- Keep [the existing OTLP path](../internal/platform/observe/README.md). SDKs merge environment metadata into [metric](https://pkg.go.dev/go.opentelemetry.io/otel/sdk/metric#WithResource) and [trace](https://pkg.go.dev/go.opentelemetry.io/otel/sdk/trace#WithResource) resources. Export only explicit service identity, including `SERVICE_INSTANCE_ID` when configured.
- The [custom HTTP client](https://github.com/open-telemetry/opentelemetry-go/blob/v1.48.0/exporters/otlp/otlptrace/otlptracehttp/options.go#L205-L219) takes precedence over the SDK's TLS and timeout settings. Apply [collector trust roots, credentials and per-signal deadlines](../internal/platform/observe/README.md#collector-identity-and-deadlines) directly to the clients.
- Put log filtering before any [`slog.NewMultiHandler`](https://pkg.go.dev/log/slog#NewMultiHandler) fan-out. `LogValuer` alone cannot redact `fmt` or JSON.
- Check [runtime signals](runtime.md) and the existing OTLP payload before adding [OTel runtime](https://pkg.go.dev/go.opentelemetry.io/contrib/instrumentation/runtime). Keep a single exporter path per series and a restrictive default view for unknown instruments. Test that reviewed dimensions survive and private labels stay out of the payload.
- Set a [Go memory limit](https://go.dev/doc/gc-guide#Memory_limit) with headroom when the deployment knows its budget. Evaluate [automemlimit](https://github.com/KimMachineGun/automemlimit) for variable cgroup limits. Test the unlimited case and cancel any refresh loop. The Go limit is soft.
- For intermittent stalls, use private, on-demand [pprof](https://pkg.go.dev/runtime/pprof) or a bounded [flight recorder](https://go.dev/blog/flight-recorder) with restricted retention. The admin address is configurable. Keep diagnostics off public listeners.

### Other recurring work

| Trigger | First choice | Conditions and limits |
|---|---|---|
| Repeated simple environment fields | [caarlos0/env](https://github.com/caarlos0/env) | Preserve decimal parsing, empty versus unset and safe errors. Test `010`, `08`, `0x10` and invalid secret values. Keep cross-field validation explicit. |
| Simultaneous identical reads | [x/sync/singleflight](https://pkg.go.dev/golang.org/x/sync/singleflight) | Scope keys to visibility and representation. Give shared work a bounded service lifetime and each waiter independent cancellation. Completed calls are removed automatically. |
| Measured benefit from caching | [Otter](https://github.com/maypok86/otter) locally, [go-redis](https://github.com/redis/go-redis) or [valkey-go](https://github.com/valkey-io/valkey-go) for a shared tier | Define freshness, invalidation, maximum size and cold-start behavior. Preserve authoritative price checks and durable replay. |
| Shared flag evaluation across services | [OpenFeature](https://openfeature.dev/docs/reference/sdks/server/go/) when startup settings no longer suffice | Define safe provider failure defaults, allowed targeting data and a removal date. Preserve decisions that affect a stored result and recheck current permissions on replay. |
| External assets, webhooks or paid APIs | Provider SDK and the [upload contract](add-service.md#optional-file-uploads). For user-selected destinations assess [ssrf](https://pkg.go.dev/code.dny.dev/ssrf). | Check the actual destination, proxies, redirects, deadlines, size and retry behavior. Verify webhook signatures over the original bytes. |
| Fractional amounts or currency conversion | Keep integer minor units for drafts. Evaluate [govalues/decimal](https://pkg.go.dev/github.com/govalues/decimal) or [apd](https://pkg.go.dev/github.com/cockroachdb/apd/v3) for explicit precision. | Specify scale, rounding, overflow and wire representation before changing data types. |
| Complex test histories or failure scenarios | [rapid](https://pkg.go.dev/pgregory.net/rapid) for state transitions, [go-cmp](https://pkg.go.dev/github.com/google/go-cmp/cmp) with `protocmp` for rich diffs, [kfake](https://pkg.go.dev/github.com/twmb/franz-go/pkg/kfake) for consumer tests | Keep real transport and database tests. Use [Toxiproxy](https://github.com/Shopify/toxiproxy) for socket faults or [Testcontainers](https://golang.testcontainers.org/) for test-specific infrastructure when Compose no longer suffices. |

## Adoption check

Show the code that can be deleted. Review the selected versions, transitive upgrades, license, toolchain and static Linux build. Test the next contract change, dependency outage and rollback. Run [the existing release checks](release.md). Keep generators and linters out of runtime imports. Revisit framework, ORM or shared middleware proposals when the second caller needs the same behavior and the failure contract can be stated precisely.
