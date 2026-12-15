# Five services on one workstation

Run these commands at the full template root after installing the [development tools](../README.md#run-the-demo). All five services accept only the local profile and use synthetic data.

```bash
just check-five
just run-many
```

The check builds five independent images and exercises them together. The second command leaves a new stack running until Ctrl-C. It prints each public and admin address. Each run uses its own Docker network, random loopback ports and disposable PostgreSQL volume. Stopping the stack removes the containers, network and database volume. Keep any data you need elsewhere. Normal local image tags and build records are updated. Set a distinct `IMAGE_PREFIX` per concurrent checkout.

| Owner | Operation | Decision in the service | Infrastructure used |
|---|---|---|---|
| [Discounts](../services/discounts/README.md) | `POST /discounts` | Select a discount tier and round down to whole minor units. | Typed HTTP |
| [Shipping](../services/shipping/README.md) | `POST /shipping` | Quote a parcel by zone and started kilogram. | Typed HTTP |
| [Inventory](../services/inventory/README.md) | `InventoryService.GetStock` | Return the stock count or distinguish a missing product from zero units. | Unary gRPC and its own PostgreSQL database |
| [Quotes](../services/quotes/README.md) | `POST /quotes` | Check available quantity before returning a total. | Typed HTTP, its own price table and an Inventory client |
| [Restock](../services/restock/README.md) | Periodic check | Calculate a replenishment suggestion and report a shortage. | Scheduled worker and an Inventory client |

## Run a subset

`just run-many quotes restock` reads each `service.profile`, finds Inventory and starts it once before its consumers. Use `just run-many discounts shipping` for two HTTP APIs without PostgreSQL. `just run-many orders` provisions Catalog and Orders and seeds the Catalog demo. For the generated polling example the local stack defaults to polling its own liveness endpoint. Override `POLL_URL` only with a trusted URL reachable from inside the container.

The launcher resolves a peer by its service directory. A `grpc` owner exposes its primary command. An `http-grpc` owner exposes its companion RPC command. An HTTP-only service cannot be an RPC target. To call a remote dependency, run the individual service with `just run <service>` and set the appropriate target. Local automatic discovery only targets services in this checkout.

## What the check proves

1. Discounts returns 10,000 minor units for a subtotal of 100,000. Shipping quotes 800 for 2,001 grams going to a remote zone. Each rejects invalid input.
2. Inventory serves seven units of `p1`, zero of `p2` and distinguishes unknown from invalid IDs. Quotes returns 8,750 for seven units of `p1` and rejects a request for eight. Restock reports `restock required`.
3. The check stops Inventory. Quotes must report the matching HTTP status and problem code for an unreachable peer or expired deadline. Restock stops reporting ready while liveness stays up.
4. After restarting Inventory, the check waits for a successful worker iteration and verifies that Quotes returns 1,250 for one unit again.

The examples perform reads and calculations. They do not allocate stock, accept payment, dispatch parcels or issue purchase orders. The existing [Orders workflow](architecture.md#how-post-orders-works) demonstrates a durable write and replay. Use `just pr <full-base-sha>` for release checks. Its mixed-version matrix exercises Catalog and Orders. The five-service scenario tests the current images together.
