# Inventory

Run `just run-many inventory` for an isolated local database and the [GetStock RPC](../../api/proto/shop/inventory/v1/inventory.proto). The migration seeds `p1` with seven units and `p2` with zero. Only Inventory reads this table. The application role has SELECT permission. Readiness checks access to the columns.

The reply echoes the requested ID and always includes the nonnegative unit count. Invalid IDs return `INVALID_ARGUMENT`, missing products return `NOT_FOUND`, and unavailable storage returns `UNAVAILABLE`. There is no reservation. Preserve the v1 contract and migration history when rolling back the image. [Quotes and Restock](../../docs/five-services.md) share the client.
