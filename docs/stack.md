# Choosing dependencies

Start with the behavior callers rely on. Prefer standard Go APIs, capabilities of SDKs already in use and maintained libraries with proven adoption in comparable services. Compare the code each option removes, what callers still have to coordinate, failure behavior, licensing and upgrade support. Binary size and dependency counts alone do not decide the trade-off.

## Decisions in this template

| Responsibility | Existing solution | What the application still owns |
|---|---|---|
| Configuration | `os.Getenv`, decimal `strconv.ParseInt` and `time.ParseDuration` | Validate ranges and relationships, reserve time for the write and identify bad settings without exposing values. |
| Identifiers | Compiled Go regular expressions, one rule per owner | Share rules between the service's adapters and business logic. Each service defines the identifiers it accepts. |
| HTTP | `net/http` and [encoding/json/v2](https://pkg.go.dev/encoding/json/v2) | Authorization, body limits, rejecting duplicate and unknown members, price presence and stable error codes. |
| gRPC | Buf, Go generators and grpc-go | Depend only on GetProduct. Bind its response to the requested ID, validate price and currency and preserve the deadline. |
| PostgreSQL | pgxpool, [pgx.Batch](https://pkg.go.dev/github.com/jackc/pgx/v5#Batch) and Goose | The data owner defines key scope, transaction boundaries and recovery from an unknown commit outcome. |
| Telemetry | slog, OpenTelemetry and [otelpgx.RecordStats](https://github.com/exaring/otelpgx/blob/v0.14.0/meter.go) | Choose static event names, allowed attributes and a single process-lifetime pool. |
| Testing | testing, httptest, synctest, PostgreSQL and Compose | Test real permissions and protocols. Check `Result().Header` to see headers as sent to the HTTP client. |

When considering an environment decoder, compare the complete path from a raw string to a safe diagnostic. A partial decoder that requires an extra parser for timeouts and reconstructing the error source from incomplete values is hard to maintain. For telemetry, the SDK merges environment metadata into [metric](https://pkg.go.dev/go.opentelemetry.io/otel/sdk/metric#WithResource) and [trace](https://pkg.go.dev/go.opentelemetry.io/otel/sdk/trace#WithResource) resources. The exporters retain only the explicit service identity. Providing an [HTTP client](https://github.com/open-telemetry/opentelemetry-go/blob/v1.48.0/exporters/otlp/otlptrace/otlptracehttp/options.go#L205-L219) takes precedence over the SDK's TLS and timeout settings. The [collector configuration](../internal/platform/observe/README.md#collector-identity-and-deadlines) applies those settings to the clients directly.

## When to add another tool

| Need | First option to assess |
|---|---|
| Independently released HTTP clients | OpenAPI with [ogen](https://ogen.dev/) for DTOs and clients. Test the mounted route with duplicate keys, two JSON documents, case mismatches, overflow, oversized requests and missing fields. |
| Many repetitive SQL queries | [sqlc](https://docs.sqlc.dev/) in the owning adapter. Review a schema change and a dynamic filter. Preserve a new statement snapshot when reading the winner of a conflict. |
| Groups of routes with different policies | Compare ServeMux and routers implementing `http.Handler`. Check HEAD, 404/405, Allow, path escaping and cancellation before switching. |
| Jobs must survive a restart | Evaluate a durable queue such as [River](https://riverqueue.com/) when PostgreSQL is already available. Persist work before acknowledging it, support old and new job kinds across workers and leaders, and deduplicate external effects at the destination. |
| Reliable events | Write an outbox record in the same transaction as the winning operation. Make consumers idempotent and acknowledge after committing their local effect. |
| External assets, caches and paid APIs | Start with the provider's supported SDK. Define freshness and recovery requirements. A single client call can lead to multiple transport attempts. Verify how the recipient recognizes a replay. |

Show which code can be deleted after adopting a library. Exercise the next contract change and a dependency outage. Keep an integration local until multiple callers need the same guarantee.
