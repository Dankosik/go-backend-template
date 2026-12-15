# Changelog

Template tags identify source snapshots. Track deployed service versions separately.

## Unreleased

- Compose a service from a transport and optional clients or storage. Preview component updates with `just add-component`. The [five-service demo](docs/five-services.md) covers typed operations, a shared Inventory client, a periodic worker and recovery after losing the dependency.
- Orders and Catalog use shared HTTP and RPC settings, client budgets and fixed technical events. Orders retains its authorization, payload, replay and unknown-commit behavior. Unary RPCs now accept `RPC_TIMEOUT` with the same two-second default.
- Use `just quick` for host-only feedback or `CHECK_JOBS=2 just check` for the full [validation matrix](docs/lint.md#check-modes) in two groups. Sequential checks remain the default.

- Start with [native Go commands](README.md#start-with-go). Local checks reuse successful tests. Full verification checks the module cache, runs fresh tests and rejects edits to published migrations.
- HTTP projects include handler tests and separate local configuration. A dirty source produces a preview revision. Use `just check-starter full` to rehearse a committed two-service project.
- CI restores Go caches before tool installation. Rebuild with `just images` to record local image IDs. Verify new migration checksums from the extracted [evidence directory](docs/release.md#verifying-the-evidence).
- `just check` runs the [Go validation matrix](docs/lint.md) in both the template and generated projects. Run `just lint-review` for additional findings. Review existing services against the new checks when upgrading.

- The full template adds six [service profiles](docs/add-service.md#service-profiles). Run `just check-profiles` to exercise them. The standalone starter stays HTTP-only.
- Catalog and Orders now share process startup, telemetry and instrumented transports. The [platform guide](docs/architecture.md#platform-wiring) covers strict JSON, problem responses, unary gRPC and bounded outbound HTTP. Existing routes, Catalog messages, databases and recovery rules are unchanged.

- Orders sends early HTTP/1 rejections without waiting for the body. See [diagnosing Orders 503s](docs/operations.md#diagnose-orders-503s) for recovery by problem code.
- The PostgreSQL and both application test suites now check for leaked goroutines. Tests use a [shared helper](internal/platform/logtest/default.go) to restore the process loggers.
- `just verify` reports [Squawk warnings](docs/release.md#review-new-migrations) for new forward migrations. The migration history and rollback checks remain mandatory.
- Catalog and Orders share [product ID validation](docs/architecture.md#choosing-shared-packages) and PostgreSQL permission probes. When adopting the pool change, replace the former `pg.Open` and `pg.OpenVerified` calls with `pg.Open(startup, db, cfg.Local)` using `pg.Settings` and the server profile. No schema or wire changes are required.

## 1.4.0 · 2026-12-15

- Review updates to a generated HTTP project with `just upgrade-project <path> <original-service>`. The target checkout generates a private patch and detects conflicts without modifying the product.

- The version matrix holds both Orders versions at the same insert and checks the winning record through rollback. Use `just rehearse <plan.json>` with four locally available registry digests to test independent release baselines.

- Add independently built commands under `services/<owner>/cmd/<binary>`. Each extra command needs its own image scenario. Existing primary names and service migrations stay unchanged.

- `just check` enforces service ownership and adapter boundaries using the current module path in both the full template and generated projects.

- The full template provisions each migration directory on `just up` and verifies upgrades in disposable databases. Add `verify.sql` for additional owners as described in [PostgreSQL checks](docs/add-service.md#postgresql-checks). Catalog checks its lookup permissions from the repository.

- Orders now asks for an authorized buyer on each create or replay. Update internal `httpapi.New` callers to pass an access function. The local demo still uses `demo-buyer` and refuses production startup.
- Orders uses the shared HTTP guard to log panics once and abort interrupted problem responses. Tests cover Catalog and Orders recovery without exposing panic details. No database or protobuf migration is required.
- The full template checks server and telemetry test suites for leaked goroutines and verifies the default filter for new metrics. See [choosing dependencies](docs/stack.md) for adoption criteria and compatibility checks.
- OTLP now reports Go runtime metrics through the existing reader. Review [resource sizing and rollback](docs/runtime.md) in the template and in generated projects.
- New HTTP services include handler tests for missing, blank and valid names. CI restores Go caches before mise installs the pinned tools.

No database migration or protobuf change is required. Roll back each command with its previous image and matching settings. Keep the prior template revision until the product upgrade has passed review and verification.

## 1.3.0 · 2026-12-15

- OTLP/HTTP supports private roots, client certificates, per-signal deadlines and a trusted optional instance ID. Redirects remain disabled. Review [collector settings](internal/platform/observe/README.md) before upgrading. Invalid effective settings now fail startup.
- Admin probes stay live through the public drain. Workers can use `server.ListenAdmin` on its own. Optional `READINESS_DRAIN_DELAY` counts against the shared shutdown deadline. Flush telemetry before closing the database pool.
- Optional `MAX_IN_FLIGHT` limits concurrent public handlers. Orders returns `503 overloaded` and Catalog returns `RESOURCE_EXHAUSTED` on saturation. Panic handling protects the response boundary. Orders still requires local mode.
- Application integration tests exercise real listeners, TLS negotiation, overload and shutdown. CI checks toolchain alignment, workflow syntax and transport imports. Only superseded pull request runs are canceled.
- Go smoke tests verify the Collector's OTLP payloads, interrupted inserts and draft replay across upgrades. Compose still owns the disposable environment.

Install the updated tool pins before running checks. Both new process settings default to the previous admission and routing behavior. No migration or protobuf field change is required. Roll back each service with its previous image and matching configuration.

## 1.2.0 · 2026-12-15

- Every image must pass a smoke scenario. Run `just smoke` after rebuilding and before `just evidence`. Additional services supply `services/<name>/smoke.sh`. Use a separate `IMAGE_PREFIX` per concurrent checkout.
- The version matrix starts on the base schema, creates a draft before upgrades and checks stored results through mixed revisions, rollback and a Catalog outage. Add new migrations instead of editing existing ones.
- Catalog enforces the v1 response budget and omits invalid display titles. Invalid required data returns `DATA_LOSS`. Updated Orders translates that status to `502 invalid_catalog_reply`. Older Orders may return 503. Valid snapshots and database schemas are unchanged.
- Depguard covers nested business packages and the `internal/domain` convention. Run `just new-project` for a standalone HTTP project or `just add-service` to extend an existing one. The template pins yq for project generation.
- Orders reports the failing operation and initial replay hits without recording request values. The demo services share database and telemetry shutdown steps. Roll back each image with its corresponding configuration.

## 1.1.0 · 2026-12-15

- Services can use the common HTTP lifecycle and JSON logging without configuring PostgreSQL or importing exporters. Both demo services register pool metrics via otelpgx when OTLP export is enabled.
- Orders checks transaction mode and both SQL plans using one pgx batch. Integration tests exercise conflict arbitration, cancellation, recovery and an exhausted pool.
- HTTP and RPC adapters reuse their service's validation rules and log stable failure events. The Orders client depends only on GetProduct.
- The smoke suite checks missing and untrusted client certificates, graceful and forced shutdown, read-only database recovery, pool signals and marker redaction.
- Service discovery checks the actual Go commands. The new `just pr <full-base-sha>` recipe includes the compatibility matrix and evidence. Added bodyclose, errorlint, govet.nilness and weekly Dependabot checks.
- Documentation, fixtures and contribution instructions are in English. See [AGENTS.md](AGENTS.md) for repository rules.

### Upgrading from 1.0.0

- Update imports from `observe.Logger` to `logging.Logger`. Load database settings with `pg.LoadSettings` and opt in to `server.CollectorEndpoint`. Use an unset `APP_ENV` or `local` for local recipes. An explicitly empty profile now fails.
- Pass named `server.Step` values to `server.Shutdown` in cleanup order. For an HTTP-only service use `server.Shutdown(timeout, server.Step{Name: "requests", Run: listeners.Drain})`. All steps share one deadline, and a timeout identifies the blocked step.
- Exported trace and metric resources contain only service name and version. Check dashboards that used other attributes from `OTEL_RESOURCE_ATTRIBUTES`.
- No new migration or wire change is required. The Orders migration lost an explanatory comment, so its file checksum differs. Keep previous release archives intact. Running `just seed` refreshes the demo product titles. Existing order snapshots stay unchanged.
- Verify with `just pr` against the previous commit. Roll back each service with its previous image and matching configuration.

## 1.0.0 · 2026-12-15

Initial [MIT](LICENSE) release with independent Catalog and Orders images, the `shop.catalog.v1` contract, the draft HTTP API, PostgreSQL migrations, OpenTelemetry, local development tools and CI. Catalog already supports optional `display_title` and falls back to `title` on the client.
