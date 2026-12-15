# Go backend template

[Use this template](https://github.com/Dankosik/go-backend-template/generate) · [Architecture](docs/architecture.md) · [Adoption guide](docs/adopt.md) · [Changelog](CHANGELOG.md) · [MIT](LICENSE) · [CI](https://github.com/Dankosik/go-backend-template/actions/workflows/ci.yml)

Build and release Go services independently from one module. The example follows an HTTP request through two services, a gRPC call and a PostgreSQL commit. **Orders** checks the idempotency key before asking **Catalog** for the current product. A completed request returns its saved draft on replay, even when Catalog is offline.

See [choosing shared packages](docs/architecture.md#choosing-shared-packages) for how both services validate product IDs, reuse PostgreSQL infrastructure and keep their business models independent.

Start five [business examples](docs/five-services.md) together with `just run-many`. Run `just check-five` to verify the business results, stop Inventory and check recovery. Both commands use isolated Docker resources and publish random loopback ports.

Compose a new service with `just add-service billing http --postgres --grpc-client=inventory`. This creates one HTTP command with a PostgreSQL repository and a managed connection to an existing peer. Use `just add-service gateway http-grpc` when you want a separate RPC server as well. See [service profiles and components](docs/add-service.md#service-profiles).

For a new HTTP-only project, run `just new-project example.org/product profiles ../product` in a Git checkout with the pinned tools. It creates a new directory without the shop, PostgreSQL, the OpenTelemetry SDK or gRPC. To add an HTTP service to an existing project, run `just add-service profiles`. See [adoption](docs/adopt.md), [adding a service](docs/add-service.md) and [choosing dependencies](docs/stack.md).

> **Local demo with synthetic data.** Orders uses one fixed buyer and refuses to start outside the local profile. Keep demo ports on loopback. Before handling real traffic, implement caller authentication, authorization on every request and replay, and the controls in [SECURITY.md](SECURITY.md).

## Start with Go

From a checkout with the Go version in [mise.toml](mise.toml), run these commands at the repository root. The first run needs access to the modules or a populated module cache. Package tests and compilation work without Docker, Just or mise on your PATH.

```bash
go test -run '^TestCreateAndReplay$' -v ./services/orders/internal/orders
go test ./...
go build ./...
```

For a fresh run of one package, add `-count=1`. To start your own HTTP service without the shop stack, follow [the adoption guide](docs/adopt.md#start-an-http-only-project). To exercise the shop, continue below.

## Run the demo

Use macOS or Linux with Git, Bash, [mise](https://mise.jdx.dev/), Docker Engine with Compose and Buildx, curl, jq and OpenSSL. The full PR check also uses tar, ShellCheck, shasum and a C compiler for race tests. Use a Git checkout with the comparison commit available for revision-based checks.

Review [mise.toml](mise.toml) before trusting it. Run the following in the repository root.

```bash
mise trust mise.toml
mise install
mise exec -- just doctor
mise exec -- just up
mise exec -- just migrate catalog
mise exec -- just migrate orders
mise exec -- just seed
```

Start the two services in separate terminals.

```bash
mise exec -- just run catalog
```

```bash
mise exec -- just run orders
```

Submit a draft twice from a third terminal.

```bash
mise exec -- just demo
```

Expect a JSON draft for **Tea 100 g** and a replay confirmation with the same ID. Every invocation chooses a fresh key. For individual requests see [POST /orders](api/http/orders.md).

| Process | API | Health checks | Data |
|---|---|---|---|
| [Catalog](services/catalog/README.md) | gRPC `127.0.0.1:9090` | `127.0.0.1:8081` | `public.products` in catalog |
| [Orders](services/orders/README.md) | HTTP `127.0.0.1:8080` | `127.0.0.1:8082` | `public.drafts` in orders |

Probe `/livez` and `/readyz` on the admin addresses. To see the three linked spans, start `just telemetry` and export `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318` in both service terminals **before** starting the processes. Look for a request's `trace_id` in `docker compose -f dev/compose.yaml logs collector`. Read [telemetry](internal/platform/observe/README.md) and [operations](docs/operations.md) for pool metrics and failure diagnosis.

Stop each process with Ctrl+C. The command runner can report SIGINT and return 130. Run `mise exec -- just down`. Your development volume persists. For another checkout use a different `COMPOSE_PROJECT_NAME` and free ports in all terminals. Export overrides in [dev/env.example](dev/env.example) manually.

`just run` and `just migrate` accept an unset `APP_ENV` or `APP_ENV=local`. An explicitly empty value is rejected. For services with a migrations directory, the local recipes select their own database on `127.0.0.1`, port 55432 by default.

## Develop and verify

Activate mise in your shell or prefix the commands with `mise exec --`. Use `just --list` for the command menu. `just quick`, `just check` and `just test` reuse eligible Go test results. `just verify` and `just pr` verify the module cache and force fresh unit and race tests.

During edits, use `just quick` for the host default build. Before submitting, run the full `just check`. Try `CHECK_JOBS=2 just check` to run the same checks in two groups on a machine with headroom. The default is sequential. See [check modes](docs/lint.md#check-modes) for coverage and trade-offs.

| Task | Command |
|---|---|
| Check service discovery, formatting, modules, static analysis and fast tests | `just check` |
| Review additional diagnostics under the [Go validation policy](docs/lint.md) | `just lint-review` |
| Test or compile a single service | `just test orders` or `just build orders` |
| Format code or regenerate RPC types | `just fmt` or `just generate` |
| Check RPC compatibility, generated files and existing migration history | `just contracts <base-sha>` |
| Review new Goose migrations with [advisory Squawk checks](docs/release.md#review-new-migrations) | `just lint-migrations <base-sha>` |
| Run database tests with the race detector | `just integration` |
| Build local service images | `just image catalog` or `just images` |
| Run real mTLS, failure, replay, telemetry and shutdown checks | `just smoke` after `just images` |
| Exercise the images with runtime limits | `just smoke-runtime` after `just images` |
| Generate a standalone HTTP project, add a second service and run its PR checks | `just check-starter full` |
| Scan code and local images | `just security` after `just images` |
| Verify the current version including containers and scans | `just verify <base-sha>` |
| Test mixed versions and rollback | `just matrix <base-sha>` after `just images` |
| Collect tested image IDs, SBOMs and migration archives | `just evidence` after a clean build and `just smoke` |
| Reproduce all PR checks including the matrix and evidence | `just pr <full-base-sha>` in a clean checkout |

`just verify` without an argument compares schemas against HEAD. For a PR, pass the exact target revision. Use a baseline that contains the example services. The tests create isolated stacks with temporary volumes and ports. Use a different `IMAGE_PREFIX` (default `shop`) in each checkout for concurrent builds. See [release and rollback](docs/release.md).

## Make it yours

1. Follow [the adoption guide](docs/adopt.md) to rename `example.com/shop`, regenerate clients and replace the example. Keep the existing RPC names for supported wire contracts.
2. Update repository links, [.github/CODEOWNERS](.github/CODEOWNERS), security contacts and [dependency updates](.github/dependabot.yml). Retain the MIT copyright and permission notice.
3. Add your first service under `services/<name>/cmd/<name>`. Give it its own tests, deployment configuration and rollback plan. Remove unused demo tooling and infrastructure.

GitHub Actions verifies changes and uploads build evidence. Configure the registry, signing and deployment process for your product. Assign an owner to [keep the tools current](docs/release.md#keep-the-tools-current).
