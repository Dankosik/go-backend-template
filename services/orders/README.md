# Orders

Orders owns [POST /orders](../../api/http/orders.md) and immutable `public.drafts` rows in the orders database. The application role needs SELECT and INSERT. The `orders_migrator` role applies migrations. PostgreSQL enforces uniqueness per buyer and request key. Orders checks the original input on replay. After an uncertain outcome, retry with the same key and input.

Follow the [root quickstart](../../README.md). A new draft needs Catalog. A confirmed replay needs only the Orders database. Run `go test ./services/orders/internal/orders` for business rules.

The defaults are `HTTP_ADDR=127.0.0.1:8080`, `ADMIN_ADDR=127.0.0.1:8082` and `CATALOG_TARGET=127.0.0.1:9090`. Supply a host and port for Catalog. The request budget (`REQUEST_TIMEOUT=2s`) must exceed the RPC budget (`CATALOG_TIMEOUT=500ms`). The client reserves half the remaining request time, up to 100 ms, for persistence. See [shared settings](../../docs/operations.md#settings-shared-by-catalog-and-orders).

With mTLS, Orders verifies the Catalog server certificate against the host in `CATALOG_TARGET`. Local HTTP requests share one synthetic buyer, `demo-buyer`. Orders only starts under `APP_ENV=local`.

For a product, replace [`localDemoBuyer`](internal/app/run.go) with an [`AuthorizeCreateOrReplay`](internal/httpapi/handler.go) function. Use the supplied request context for credential and permission checks. Leave the body and request fields untouched. Return a valid internal buyer ID and a nil error only after checking current access, including on replay. Return `httpapi.ErrAccessDenied` for refusal. Other failures and unusable IDs fail closed with `503 authorization_unavailable`. [Choose a credential profile](../../docs/stack.md#identity-and-access) and meet the [real-traffic requirements](../../SECURITY.md) before changing the startup guard.

## Readiness and writes

Orders maps a Catalog `DATA_LOSS` response to `502 invalid_catalog_reply` and still validates successful snapshots locally. Older Orders versions may report `503 catalog_unavailable` for that status. An oversized message rejected by the transport can also return 503. Upgrade Orders first for consistent diagnostics. Valid v1 snapshots and stored drafts use the same format in either rollout order.

At startup and on `/readyz`, Orders checks `transaction_read_only` and runs `EXPLAIN` without `ANALYZE` for reads and inserts on one connection. A read-only session, a missing INSERT grant or removal of the unique constraint causes readiness to fail. The probe creates no draft.

Planning can succeed with a deferrable unique constraint that `INSERT ... ON CONFLICT` cannot use at execution time. In `just integration`, [TestDraftConflictArbiter](internal/postgres/readiness_test.go) checks the migrated `UNIQUE (buyer_id, request_key) NOT DEFERRABLE` constraint and index state. Replay tests exercise real inserts.

Check `rpc.client.call.duration` and `http.server.request.duration` for Catalog failures. To [roll back](../../docs/release.md), restore the previous image with compatible configuration and schema. Preserve existing drafts.
