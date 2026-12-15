# Quotes

Run `just run-many quotes` to start Inventory and Quotes. Send `POST /quotes` with `{"product_id":"p1","quantity":3}`. Expect `{"total_minor":3750}`.

Quotes owns the read-only price table. It accepts quantities 1–1,000, looks up the price and requests the matching stock count from Inventory. The result is a snapshot. A shortage returns 409 and a missing product returns 404. An invalid reply returns 502. A failed RPC returns 503 or 504 on timeout. No failure reserves stock or creates an order.

Readiness checks the local price table. Set `INVENTORY_TARGET` and `INVENTORY_TIMEOUT` when running separately. Keep the timeout below `REQUEST_TIMEOUT`. Restore the previous image with compatible prices and RPC schema for rollback.
