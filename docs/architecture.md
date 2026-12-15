# Service boundaries

One Go module lets a team change a shared package and test all its callers in one PR. Each service has a primary command in `services/<name>/cmd/<name>` and may have additional commands. Each command has its own process, image and release cycle. Revisit the module boundary if teams need separate source access, incompatible dependencies or a public Go SDK.

| Owner | Owns | Boundary |
|---|---|---|
| Catalog | Published products, database, migrations and [gRPC schema](../api/proto/shop/catalog/v1/catalog.proto) | Returns a snapshot through `GetProduct`. Orders has no access to the Catalog database. |
| Orders | [HTTP API](../api/http/orders.md), drafts, database and migrations | `catalogclient` validates the Catalog response and maps it to a local `ItemSnapshot`. Generated types stay in adapters. |
| Platform | Tooling, builds, CI and `internal/platform` | Shared packages cannot import services or generated application protocols. |

Each `main` handles signals and calls `internal/app`. The app loads settings, wires adapters to business operations and closes resources after requests finish. The package that consumes an interface defines it.

Go's nested `internal` directories keep service internals private. [The import check](../dev/boundaries.sh) uses `go list` and the current module path. Packages outside a service cannot import it, even through public paths. Platform packages cannot import application protocols. Both checks include tests. Root contract tests call services over the network. Test private constructors in the owning service. [CODEOWNERS](../.github/CODEOWNERS) routes reviews. Configure required approvals separately.

## Choosing shared packages

Within the module, business packages may import only their own business subtree. Use `internal/domain` in new services. The two examples keep their existing business names. Keep `internal/postgres` and `internal/httpapi` or `internal/grpcserver` independent. Wire them in `app`. Transports cannot import platform pool helpers. [Depguard](../.golangci.yml) restricts direct external imports such as pgx and net/http. These layer rules exempt tests. The [Go checks](lint.md) cover default, integration, smoke and combined tags on the host plus the Linux amd64 build with cgo disabled. Other build configurations and transitive dependencies require review.

- `server.Load` reads the process profile, version, log level, admin address and startup and shutdown budgets. `logging.Logger` writes JSON through `log/slog` without the OpenTelemetry SDK or PostgreSQL.
- Services using PostgreSQL call `pg.LoadSettings` and pass the DSN and connection limit to `pg.Open` or `pg.OpenVerified`. Other services can skip database configuration entirely.
- For [telemetry](../internal/platform/observe/README.md), read the endpoint with `server.CollectorEndpoint` and call `observe.Start` before instrumenting transports. With export enabled, call `pgmetrics.Record` after opening the single process-lifetime pool.
- Register `pg.CloseStep(pool)` only after a successful open. The app drains requests, closes outgoing clients, calls `observe.FlushStep(flush)` and then closes the pool. Flushing before a potentially blocking pool close preserves the final export opportunity. A failed flush warns without exposing the exporter error. Each step shares the remaining process budget.

The services use Go's `net/http`, `encoding/json/v2` and `sync.WaitGroup.Go`. Tests use `t.Context()` to scope work to the test and `testing/synctest` to exercise timers without wall-clock sleeps. Separate [integration and smoke tests](operations.md) cover real network and database behavior.

## Processes without a public listener

A worker can use `server.ListenAdmin(startup, cfg.AdminAddr, check)` and the same `Serve` and `DrainStep` calls as a service with public traffic. The worker owns its queue and active jobs. Stop fetching jobs on termination, drain or persist unfinished work, and keep the pool open until those jobs release their connections. Readiness alone cannot stop a subscription. Test recovery from a crash after a durable effect but before acknowledgment.

## How `POST /orders` works

1. For each admitted request, the HTTP adapter calls `AuthorizeCreateOrReplay` under the request deadline. Only the returned buyer ID can scope the key. [The app](../services/orders/internal/app/run.go) supplies a synthetic buyer in the local demo. A product must [verify the caller and current permissions](../SECURITY.md) before enabling real traffic.
2. Orders looks up the draft by `(buyer_id, request_key)`. Matching input returns the stored snapshot without an RPC. Different input for the same key returns a conflict.
3. On a miss, Orders calls Catalog **before** opening a write transaction. The adapter validates the snapshot. The business operation compares the price and currency to the buyer's expectations.
4. Orders stores the draft and accepted input. PostgreSQL enforces key uniqueness. If another insert wins, Orders reads the committed row, checks the input and returns that result or a conflict. Drafts neither reserve stock nor initiate payment.

Protobuf defines the wire contract. Regenerate `internal/gen/go` with `just generate` and keep business types local even when fields match. Share code only when multiple consumers need the same guarantee.
