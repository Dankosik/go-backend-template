# Catalog

Catalog owns product data and the [gRPC schema](../../api/proto/shop/catalog/v1/catalog.proto). `shop.catalog.v1.CatalogService/GetProduct` reads published products only. Hidden and missing products both return `NOT_FOUND`. Invalid or empty IDs return `INVALID_ARGUMENT`. Prices are in kopecks and may be zero. Catalog retains `title` for older clients and sends `display_title` when available.

## Successful v1 responses

The ID matches the request. The nonnegative price is present even when zero and the currency is RUB. Titles must be valid UTF-8, have no NUL and contain a non-whitespace character under Go's `strings.TrimSpace`. Valid values retain their original bytes. Catalog omits an unusable optional `display_title`, including one that would push the encoded protobuf response over 65,536 bytes. The exact limit is accepted.

An invalid required field or a response that still exceeds the limit without the display title produces `DATA_LOSS` and the event `invalid_catalog_product`. Correct the source record. Validate new products at publication as well. A healthy database probe cannot establish the validity of every row.

If a unary handler panics, the RPC interceptor returns `INTERNAL` without the panic value or stack. Orders treats the failed read as `503 catalog_unavailable`. Check the Catalog logs for the corresponding trace ID. The interceptor covers only the handler goroutine.

Run `just up`, `just migrate catalog`, `just seed` and `just run catalog`. The `catalog_app` role has SELECT on `public.products` in the catalog database. A separate `catalog_migrator` role performs DDL. Since v1.0.0, Catalog has required revision 2 with `display_title`. At startup and on `/readyz`, Catalog checks column access with `LIMIT 0`.

The defaults are `GRPC_ADDR=127.0.0.1:9090` and `ADMIN_ADDR=127.0.0.1:8081`. RPC handling has a two-second budget and a 64 KiB message limit. With `APP_ENV=production`, Catalog requires verified TLS for every PostgreSQL target, including fallbacks, mTLS for gRPC and HTTPS for enabled OTLP export.

With mTLS, Catalog presents a server certificate and requires a valid client certificate from a trusted issuer. Dedicate that CA to approved clients. Chain validation alone does not restrict access to a particular client name. The product owns operation-level authorization.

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

Check `rpc.server.call.duration`, RPC status and [pool metrics](../../internal/platform/observe/README.md) when diagnosing failures. Run `just test catalog` and `just integration` for verification.
