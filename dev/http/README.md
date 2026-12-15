# __SERVICE__

Run `just run __SERVICE__`. The sample operation `GET /validate?name=Alice` returns 204 for a nonblank name and 400 for a missing or blank name. Use synthetic input. The public and admin listeners default to `127.0.0.1:8080` and `127.0.0.1:8081`. Override `HTTP_ADDR` and `ADMIN_ADDR` for concurrent services.

Set `READINESS_DRAIN_DELAY` only if a load balancer needs time to stop routing requests after readiness drops. It defaults to zero and must be shorter than `SHUTDOWN_TIMEOUT` (10s by default).

Set `MAX_IN_FLIGHT` to a positive decimal count up to 1000000 to limit concurrent public handlers. The default has no application limit. A full service returns HTTP 503. Probes remain independent.

Use the [runtime guide](../../docs/runtime.md) to choose a memory budget and verify concurrency under load.

Replace the sample and update `smoke.sh` together. Set ownership, authentication, authorization, dependency budgets and rollback instructions before exposing traffic. The example uses no persistent data. To roll it back, restore the previous image and configuration.
