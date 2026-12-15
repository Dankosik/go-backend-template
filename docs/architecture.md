# Service boundaries

One Go module lets a team change a shared package and test all its callers in one PR. Each service has a primary command in `services/<name>/cmd/<name>` and may have additional commands. Each command has its own process, image and release cycle. Revisit the module boundary if teams need separate source access, incompatible dependencies or a public Go SDK.

| Owner | Owns | Boundary |
|---|---|---|
| Catalog | Published products, database, migrations and [gRPC schema](../api/proto/shop/catalog/v1/catalog.proto) | Returns a snapshot through `GetProduct`. Orders has no access to the Catalog database. |
| Orders | [HTTP API](../api/http/orders.md), drafts, database and migrations | `catalogclient` validates the Catalog response and maps it to a local `ItemSnapshot`. Generated types stay in adapters. |
| Platform | Tooling, builds, CI and `internal/platform` | Infrastructure stays independent of services, shared domain rules and generated protocols. |
| Catalog and Orders | [Product ID syntax](../internal/shared/productid) | Both validate the same identifier. Each decides how to handle invalid input. |

Each `main` passes its run function to `bootstrap.Main` for signal handling and exit status. The service wires adapters to business operations and registers resources as it acquires them. The package that consumes an interface defines it.

Go's nested `internal` directories keep service internals private. [The import check](../dev/boundaries.sh) uses `go list` and the current module path. Packages outside a service cannot import it, even through public paths. Platform packages cannot import application protocols. Both checks include tests. Root contract tests call services over the network. Test private constructors in the owning service. [CODEOWNERS](../.github/CODEOWNERS) routes reviews. Configure required approvals separately.

## Choosing shared packages

Keep a rule in its service until two consumers must change it together. For example, Catalog and Orders call `productid.Valid` for the same case-sensitive identifier of 1–128 ASCII letters, digits, periods, underscores or hyphens. Orders owns buyer IDs and idempotency keys even though their syntax currently matches. Catalog owns the published product. Orders owns the snapshot stored with the draft.

To share a rule, add a small package under `internal/shared/<name>` with tests for accepted and rejected values. Use the existing Go module. Add the exact module-relative package path to the space-separated `shared_packages` list in the [justfile](../justfile). Approval does not extend to subpackages. Keep the error mapping and tests for each caller in the service. Changes to an accepted format must work with deployed clients, servers and stored data during upgrades and rollback.

`just check` enforces these direct import boundaries with [go list](../dev/boundaries.sh) and [depguard](../.golangci.yml). The [Go checks](lint.md) cover default, integration, smoke and combined tags on the host plus the Linux amd64 build with cgo disabled.

- Within the module, business code can import its own business subtree and approved shared packages. Use `internal/domain` in new services. The examples keep their existing business names.
- Shared packages use the standard library only and exclude `net/http` and `database/sql`. They cannot import other project packages. External tests may import the package under test.
- Keep `internal/postgres` and `internal/httpapi` or `internal/grpcserver` independent. Wire them in `app`. Transports cannot import platform pool helpers. Business and transport layer restrictions exempt tests. Review transitive dependencies and other build configurations separately.

## Platform wiring

Use [bootstrap](../internal/platform/bootstrap/app.go) to load server settings, set up JSON logs, start [telemetry](../internal/platform/observe/README.md) and run a service. The build callback receives the startup deadline. Use the process context for long-lived work. Return the public transport, its address and a readiness function. Returning just the readiness function runs the admin listener alone.

Use [pgapp](../internal/platform/bootstrap/pgapp/app.go) when a process owns a PostgreSQL pool. It calls `pg.Open` with the server profile, registers the pool for cleanup after a successful ping and enables pool metrics only when telemetry export is enabled. Every nonlocal target including fallbacks must use verified TLS. A stateless service can import `bootstrap` without importing pgx.

Register clients with `app.CloseClient` or custom steps with `app.OnShutdown` while building. Cleanup also runs when a later startup step fails. Workers start only after the listeners bind. Shutdown cancels workers, drains requests, joins workers, runs client steps in registration order, flushes telemetry and closes the pool. All steps share one deadline. Supply only public resource names and safe errors. See the [Orders wiring](../services/orders/internal/app/run.go) for a service that uses both transports.

### Transport responsibilities

| Package | Shared behavior | Service responsibility |
|---|---|---|
| [httpx](../internal/platform/httpx) | Guarded, traced HTTP, bounded reads, strict JSON and problem responses | Choose the request deadline and byte limit, authorize before reading, define fields and map domain errors. |
| [grpcx](../internal/platform/grpcx) | TLS credentials, transport limits, unary deadlines, overload and panic handling, trace propagation | Load credentials for the correct profile and target, register generated services, check permissions, validate field semantics and match responses to requests. |
| [httpclient](../internal/platform/httpclient) | Instrumented, reusable HTTP client for trusted peers, redirect refusal and bounded response reads | Choose a trusted destination, send a request with its context, check the status, decide whether replay is safe and close idle connections. |
| [testkit](../internal/platform/testkit/app.go) | Loopback addresses, health checks, cancellation and listener release under the integration tag | Provide dependency settings and exercise the real operation. Use [pgtest](../internal/platform/pgtest) for database assertions. |

Start a JSON operation with [httpx.Post](../internal/platform/httpx/operation.go). Provide a path, a positive timeout and body limit, and either a typed `Handle` or a per-request `Bind` function. `Bind` can verify access and bind a request key before body reads. `Valid` checks the decoded shape. The operation owns business decisions. The optional error mapper selects public problem codes. Use fixed event names. The platform records the status and elapsed time. [Orders](../services/orders/internal/httpapi/handler.go) uses binding and [Quotes](../services/quotes/internal/httpapi/quote.go) uses a direct handler. The read-only validation example also accepts GET and HEAD and returns 204 via `httpx.Validate`.

Use ordinary `http.Handler` for signed raw bodies, streams and other protocols. `httpx.WithTimeout` bounds body reads and respects an earlier caller deadline. Use `RejectBeforeRead` for an early refusal and `Problem` after consuming the body. `ReadJSON` writes a problem on failure. Return immediately when it reports false. `WriteJSON` prepares the response before committing headers. A disconnect after commitment cannot justify a second write or a second call to the business operation.

`httpx.LoadConfig` reads `HTTP_ADDR` and `REQUEST_TIMEOUT`. `grpcx.LoadServer` reads `GRPC_ADDR`, `RPC_TIMEOUT` and the TLS settings. Both timeouts default to two seconds. `grpcx.LoadClient` validates the peer address, transport credentials and timeout. `Connect` registers cleanup with the app. A positive parent budget must exceed the child timeout.

Use [budget.Child](../internal/platform/budget/budget.go) for downstream work and call its cancel function. It caps the call at the configured timeout and can reserve up to half of the parent's remaining time. [Orders](../services/orders/internal/catalogclient/client.go) reserves up to 100 ms for persistence. The client adds no retry policy. A caller that loses confirmation after a write must follow that operation's recovery contract.

Keep protocol-specific clients with two or more consumers in `internal/clients/<peer>`. The [Inventory client](../internal/clients/inventory/client.go) checks response identity, explicit stock presence, cancellation and remote failures. Each consumer owns the decision that follows. The platform cannot depend on these clients, generated service protocols or domain rules. A business package cannot import logging, telemetry or process settings. Orders reports [typed outcomes](../services/orders/internal/orders/create.go) and [the diagnostics adapter](../services/orders/internal/diagnostics/events.go) chooses stable event names and severity.

Use `testkit.CheckJSONEndpoint` on an isolated handler with synthetic dependencies. Supply a valid JSON object, headers, body limit and expected status. The suite sends multiple requests including boundary sizes. Use `rpctest.Check` for unary RPCs with a required string key. It checks real loopback calls for valid, empty, oversized and canceled requests. Keep business tests for response contents and failure side effects in the service.

For bounded HTTP exchanges use `httpclient.Do(client, request, limit)` with a positive byte limit. It closes the response and returns the status even for non-2xx replies. On error discard the data. A zero status means there is no usable response. Do not log raw URLs, request bodies or errors returned by the underlying HTTP client. The transport connects directly and does not follow redirects. User-supplied destinations require a separate access policy.

The services use Go's `net/http`, `encoding/json/v2` and `sync.WaitGroup.Go`. Tests use `t.Context()` to scope work to the test and `testing/synctest` to exercise timers without wall-clock sleeps. Separate [integration and smoke tests](operations.md) cover real network and database behavior.

## Processes without a public listener

Register a [periodic job](../internal/platform/worker/worker.go) through `worker.Start` inside the build callback. Return its readiness function as `bootstrap.API{Ready: ready}`. The worker waits one interval before starting and another full interval after each job. Jobs never overlap within a loop. A failed, panicked or overdue job fails readiness until recovery. The worker records fixed technical events and starts a trace for each iteration.

Honor cancellation in all job dependencies. Go cannot forcibly stop a blocked callback. If it outlives the shutdown budget, shutdown reports an error and skips later cleanup steps to avoid closing resources underneath active work. A periodic worker has no durable delivery guarantee. For a queue, the service owns acknowledgment and recovery after a durable effect.

## How `POST /orders` works

1. For each admitted request, the HTTP adapter calls `AuthorizeCreateOrReplay` under the request deadline. Only the returned buyer ID can scope the key. [The app](../services/orders/internal/app/run.go) supplies a synthetic buyer in the local demo. A product must [verify the caller and current permissions](../SECURITY.md) before enabling real traffic.
2. Orders looks up the draft by `(buyer_id, request_key)`. Matching input returns the stored snapshot without an RPC. Different input for the same key returns a conflict.
3. On a miss, Orders calls Catalog **before** opening a write transaction. The adapter validates the snapshot. The business operation compares the price and currency to the buyer's expectations.
4. Orders stores the draft and accepted input. PostgreSQL enforces key uniqueness. If another insert wins, Orders reads the committed row, checks the input and returns that result or a conflict. Drafts neither reserve stock nor initiate payment.

Protobuf defines the wire contract. Regenerate `internal/gen/go` with `just generate` and keep business types local even when fields match. Share code only when multiple consumers need the same guarantee.
