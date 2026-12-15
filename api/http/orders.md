# Create an order draft

`POST /orders` saves a snapshot of one published product. The price and title describe the item when the draft was created. Creating a draft does not reserve stock, charge the buyer or guarantee a future checkout price.

```http
POST /orders HTTP/1.1
Content-Type: application/json
Idempotency-Key: demo-order-001

{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}
```

The local profile uses one server-selected buyer. Neither headers nor query parameters can select a different buyer. A `buyer_id` body field is rejected. Orders checks access for each admitted `POST /orders` before validating the key or reading the body, even if a draft already exists. The local demo always grants access to the same synthetic buyer. Before serving real users, [authenticate and authorize](../../SECURITY.md) every attempt.

## Request

- Send exactly one `Idempotency-Key` header. The key and `product_id` each contain 1–128 case-sensitive ASCII letters, digits, periods, underscores or hyphens.
- Send one UTF-8 JSON object up to 16,384 bytes including whitespace. Use `application/json`, optionally with `charset=utf-8`, without compression.
- All three fields are required. Names are case-sensitive. Unknown fields, duplicate names, malformed Unicode and trailing content other than JSON whitespace are rejected.
- `expected_price_minor` is a JSON integer between 0 and 9223372036854775807 in minor units. Send an explicit zero for a free product. Missing, null, quoted, fractional and exponent forms are invalid.
- `currency` is three uppercase ASCII letters. Catalog currently quotes RUB in kopecks. A different well-formed currency yields `409 price_changed` on a new draft.

If Orders rejects a request before reading a nonempty or chunked HTTP/1 body, it sends the problem response and closes the connection without waiting for the upload. Normal errors after a complete read allow connection reuse. If a handler panics before sending a response, Orders closes HTTP/1 connections with an announced body even if the body was already read. Bodyless requests and HTTP/2 streams retain normal connection reuse.

## Confirmation and replay

After a confirmed write, Orders returns `201 Created`, `Content-Type: application/json` and `Cache-Control: no-store`. The sample uses the local fixture after `just seed` with an illustrative ID.

```json
{"id":"ord_01","status":"draft","item":{"product_id":"p1","title":"Tea 100 g","unit_price_minor":1250,"currency":"RUB"}}
```

For new drafts Orders prefers a nonempty `display_title` and falls back to `title`. Replaying a confirmed draft for the same buyer, key, product, price and currency returns the original `201`, ID and snapshot even if Catalog changes or goes offline. Parameter order and insignificant JSON whitespace do not matter.

Concurrent requests can both reach Catalog before a draft is visible. The database enforces a single winner. A conflicting request cannot replace it. The key remains bound to that buyer and operation for the lifetime of the draft. This example never deletes drafts.

## Failures and recovery

Errors use [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) `application/problem+json` with `Cache-Control: no-store`. Branch on the stable `code` rather than the human-readable detail.

```json
{"type":"about:blank","title":"Service Unavailable","status":503,"code":"outcome_unknown","detail":"The draft may already exist. Retry the same request with the same Idempotency-Key."}
```

| Status | Code | Meaning or action |
|---|---|---|
| 400 | `invalid_request` | Correct the key, JSON or required fields. |
| 403 | `forbidden` | The access check denied this operation. Orders did not look up or create a draft. |
| 404 | `not_found` | The path is not `/orders`. |
| 404 | `product_not_found` | No published product has this ID. |
| 405 | `method_not_allowed` | Use POST. The response includes `Allow: POST`. |
| 408 | `request_timeout` | The request body did not arrive within its budget. |
| 409 | `idempotency_conflict` | This buyer already used that key with different inputs. Use a fresh key only for a new intended operation. |
| 409 | `price_changed` | The current price or currency differs. Reconfirm before submitting changes. |
| 413 | `body_too_large` | The body exceeds 16 KiB. |
| 415 | `unsupported_media_type` | Send uncompressed UTF-8 JSON. |
| 500 | `internal_error` | Unexpected server failure. Reuse the same key and input if retrying. |
| 502 | `invalid_catalog_reply` | Invalid product snapshot. Insertion was not attempted. |
| 503 | `authorization_unavailable` | Orders could not establish access. No draft lookup or write was attempted. |
| 503 | `catalog_unavailable` | The lookup failed before insertion. |
| 503 | `overloaded` | The public handler limit was reached before this attempt entered Orders. Retry later using the same key and input. |
| 503 | `request_canceled` | Work was canceled. A disconnected client may not receive a response. |
| 503 | `outcome_unknown` | Storage did not confirm the commit. The draft may already exist. |
| 504 | `deadline_exceeded` | The operation exceeded its time budget. |

A dropped HTTP response can follow a successful commit. A handler panic can produce `500 internal_error` before a response starts or interrupt a response already in progress. For these failures and `outcome_unknown`, recover by repeating the same parameters with **the same buyer and key**. Orders rechecks access and never re-executes the write just to resend an HTTP response.
