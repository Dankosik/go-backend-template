# Add a service

Identify the owner, operation, data source and rollback unit. If only load differs, consider running another instance of an existing service.

Run `just add-service profiles` for a working HTTP example with an image scenario. Use a lowercase name starting with a letter, followed by letters, digits or hyphens and ending in a letter or digit. Existing directories are never overwritten. Change the handler, README and smoke requests together. Override `ADMIN_ADDR` and `HTTP_ADDR` when running several services locally. The following steps also apply to services written from scratch.

1. Follow the naming rules above. Go discovery skips `vendor` and `testdata`. The output directories reserve `smoke` and `evidence`. Create a `main` package in `services/<name>/cmd/<name>`. Keep signal handling, the call to `app.Run` and a nonzero exit on failure in `main`. Wire [shared packages](architecture.md) and adapters in `services/<name>/internal/app`.
2. Define input, result, errors and a deadline. Test business rules in their package and network contracts over the actual transport. Skip PostgreSQL entirely for a stateless service. For a database, follow the [PostgreSQL checks](#postgresql-checks).
3. Document ownership, settings, trust boundaries, startup, readiness, shutdown, dependency failures and rollback in the service README. Add paths to [CODEOWNERS](../.github/CODEOWNERS). The depguard `business` rule in [.golangci.yml](../.golangci.yml) covers `internal/domain` and its subpackages in every service. For another business path, update both the module import check and direct and nested depguard patterns. Coordinate protocol changes with consumers.
4. Run `just check`, `just test <name>`, `just build <name>`, `just run <name>` and `just image <name>`. Add an image scenario and run `just images` and `just smoke`. Extend mixed-version tests for any new service relationships.

## Service profiles

Run `just add-service <name> [profile]` in the full template. The default is `http`. Each profile writes source, tests, a README and a smoke scenario. The samples run in local mode. Configure the caller identity and permissions for each operation before enabling production. The separate project created by `just new-project` keeps the minimal HTTP example and accepts only `http`.

| Profile | Example command | What the generated service does |
|---|---|---|
| `http` | `just add-service users` | Validates names through GET and strict JSON POST. |
| `http-postgres` | `just add-service billing http-postgres` | Also rejects names in a service-owned PostgreSQL table. |
| `grpc` | `just add-service profiles grpc` | Serves the example unary `ValidateName` method. |
| `grpc-postgres` | `just add-service warehouse grpc-postgres` | Checks the same local database rule over gRPC. |
| `http-grpc` | `just add-service gateway http-grpc` | Builds an HTTP gateway and a separate unary RPC command under one owner. |
| `worker` | `just add-service monitor worker` | Polls a trusted HTTP endpoint and serves only admin probes. |

Use distinct addresses when running multiple owners. HTTP defaults to `127.0.0.1:8080`, gRPC to `127.0.0.1:9090` and admin to `127.0.0.1:8081`. Override `HTTP_ADDR`, `GRPC_ADDR` or `ADMIN_ADDR`. The gateway's HTTP command uses admin port 8082. PostgreSQL profiles include a migration and `verify.sql`. Run `just up` and `just migrate <name>` before starting them.

### Compose a service

The full template accepts `--postgres`, `--http-client` and repeatable `--grpc-client=<peer>` after the profile. The `http-postgres` and `grpc-postgres` names remain shortcuts. Pick `http --grpc-client=catalog` to consume the existing Catalog from an HTTP service. Only `http-grpc` generates a second command. For that pair, PostgreSQL belongs to the RPC server and extra outbound clients belong to the gateway.

```bash
just add-service billing http --postgres --grpc-client=inventory
just add-service dispatch worker --http-client --grpc-client=catalog
just add-service rules grpc --postgres --http-client
```

Generated applications wire the selected clients in `internal/app/clients.go`. Use the HTTP client for a trusted destination with `httpclient.Do`. For an RPC peer, pass its connection to the generated protocol client and use its timeout for `budget.Child`. A peer such as `warehouse-api` reads `WAREHOUSE_API_TARGET` and `WAREHOUSE_API_TIMEOUT`. The sample opens connections and registers cleanup. Your operation determines which methods to call. The [Inventory adapter](../internal/clients/inventory/client.go) shows how two consumers share a protocol.

### Extend a generated service

```bash
just add-service accounts
just add-component accounts postgres --grpc-client=inventory
just add-component accounts postgres --grpc-client=inventory --apply
```

The first component command prints a patch and checks that it applies. The second explicitly requests application. Both use the service's `service.profile` and the current templates to render the original and extended versions in temporary directories. The command keeps unrelated edits and refuses a patch that conflicts with the service. Review the patch in a clean branch. No migration runs during generation. For handwritten or substantially customized wiring, port the relevant changes manually. Never replace a service directory to resolve a conflict.

The same profile file lets `just run-many` start local dependencies. Keep it current when changing transports or peer names. A peer cannot use `request`, `rpc`, `startup` or `shutdown` as its name because their timeout keys belong to the process or its inbound transport. See [the local stack](five-services.md).

### Try the gateway

Run the following commands in separate terminals after generating `gateway`. The HTTP process connects to `VALIDATION_TARGET`, which defaults to the local gRPC address.

```bash
just run gateway gateway-rpc
just run gateway
curl -i 'http://127.0.0.1:8080/validate?name=Alice'
curl -i -H 'Content-Type: application/json' -d '{"name":" "}' http://127.0.0.1:8080/validate
```

Expect 204 for Alice and 400 for a blank name. Stop the RPC server and repeat the first call to get 503. Set `OTEL_EXPORTER_OTLP_ENDPOINT` on both processes before launch to follow the request across service boundaries. The [example schema](../api/proto/example/validation/v1/validation.proto) uses an empty success message and `INVALID_ARGUMENT` for invalid input. Replace it with a schema owned by your service and run `just generate` before adapting clients. Keep the existing Catalog contract intact.

### Try the worker

Start a local HTTP service and run `POLL_URL=http://127.0.0.1:8081/livez ADMIN_ADDR=127.0.0.1:8083 just run monitor`. The worker waits one second between polls, with a two-second timeout and a 16 KiB response limit. Use a fixed operator-controlled URL. Failed or overdue jobs make readiness fail until a later success. The PostgreSQL option adds a database readiness check. For durable jobs, define how the owner claims work, records completion and recovers after a crash before choosing a queue.

### Verify changes to the profiles

`just check-profiles check` generates the six presets and two component combinations from committed HEAD in a temporary directory, applies a component change, checks imports and runs fresh unit tests. `just check-profiles` also runs integration tests, builds the images and checks the live HTTP, RPC and worker examples with disposable PostgreSQL databases. Existing services keep their code when the templates change.

## PostgreSQL checks

In the full template, add Goose SQL files in `services/<name>/migrations`. Use names up to 54 characters for the role suffix and avoid `postgres`, `template0` and `template1`. Run `just up` again to provision the database and roles on a local volume, then `just migrate <name>`. Only the local Compose database uses predictable credentials. Production provisioning stays with the operator.

Every additional database owner supplies `services/<name>/verify.sql`. Run representative queries as the application role, for example `SELECT id FROM public.invoices LIMIT 0` and `EXPLAIN INSERT INTO public.invoices (id) VALUES (1)`. Use read-only checks on synthetic data. Missing checks or SQL errors fail the run. The two examples already have Go permission suites. Tests can use `DB_PORT` on loopback. Grant only the required operations to `<name>_app` and keep DDL with `<name>_migrator`.

For Go integration tests, check the application role and table privileges in the owning service. Reuse [pgtest](../internal/platform/pgtest/pgtest.go) to verify that the role cannot create a table in `public` or connect to a peer database. The peer probe changes only the database name and keeps the original credentials. Both probes require PostgreSQL error code `42501`. A timeout or connection failure cannot satisfy the check.

Integration applies each migration set twice. The matrix starts with the base migrations where present and repeats the application checks after upgrading. Add service-specific old rows and recovery assertions for data transformations. In image scenarios use `--network "$SMOKE_NETWORK"` and host `db:5432` to use the disposable migrated database. The standalone HTTP project has no Compose stack.

## Required image scenario

The shop stack exercises Catalog and Orders together. For every other service, [the smoke runner](../dev/smoke.sh) calls `services/<name>/smoke.sh` with the immutable local image ID and a unique container name. Use Bash with a shebang. Start the given image with `docker run --pull never --name "$2" -d` and pass `"$1"` after the Docker options. Bind ports to random loopback ports. Provision disposable dependencies and apply migrations if needed. Clean up those dependencies on exit.

Exercise the service over its real interface with a deadline. Verify an accepted operation and a refusal or recovery case. Leave the named container running without `--rm`. The runner checks its image, requests shutdown, requires exit code zero within 20 seconds and removes it. A missing scenario, failed check, early exit or wrong image fails verification. The service owner defines what a correct result means.

## How recipes discover commands

[dev/service.sh](../dev/service.sh) compares the directories in every `services/<owner>/cmd/` with the `main` packages visible to `go list` across the module. The primary command shares its owner's name. Every additional directory is a separate command following the same naming rules. A missing primary or a command elsewhere fails validation even for a single-service build.

For example, keep `generation/cmd/generation` and `generation/cmd/generation-worker` under `services/`. Use `just build generation` for the API, `just image generation generation-worker` for the worker and `just run generation generation-worker` to run it. Give the worker its own admin address and `services/generation/cmd/generation-worker/smoke.sh`. A worker scenario should prove job acceptance and completion before returning. See [process lifecycle](architecture.md#processes-without-a-public-listener).

Primary output names stay unchanged. Sibling commands use `<owner>.<binary>` for binaries, image suffixes, smoke receipts and SBOMs. Dots cannot occur in either input. Run migrations once per owner, archive them once, and check compatibility with both running commands before rolling either one back.

Leave `APP_ENV` unset or set it to `local` for local runs. When a migrations directory exists, `just run` supplies the local `DATABASE_URL`. Without it, the recipe leaves database settings untouched and `just migrate <name>` reports that there are no migrations.

## Optional file uploads

Keep uploads with the service that owns the object. Authenticate the caller and authorize the target before creating an upload. Use the provider's maintained SDK, a server-selected object key, a hard size limit, a deadline and bounded streaming buffers. For direct uploads, issue a short-lived grant scoped to that object. Keep signed URLs out of logs.

Before marking an upload complete in the database, verify its owner, length, checksum and exact object version against the provider. On cancellation or a lost completion reply, reconcile that version first. Expire unfinished multipart uploads and remove orphans only after confirming that no accepted record refers to them. Test both a lost reply and a cancellation racing completion against the chosen provider. Catalog and Orders have no storage dependency.
