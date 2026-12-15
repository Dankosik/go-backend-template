# Restock

Run `just run-many restock`. The worker checks `p1` one second after startup and one second after each completed job. Below ten units it calculates the quantity needed to reach twenty. The demo logs `restock required` without creating a purchase order.

Each job has two seconds. `INVENTORY_TIMEOUT` defaults to 500 ms. Failed or overdue calls make `/readyz` fail until the next successful job. `/livez` remains available. No public API or persistent queue is required. Roll back the image and configuration together. See [the outage scenario](../../docs/five-services.md).
