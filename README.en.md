# Go backend template

[Use this template](https://github.com/Dankosik/go-backend-template/generate) · [Русская документация](README.md) · [MIT license](LICENSE)

Follow a request across two independently built Go services. **Orders** receives an HTTP request, calls **Catalog** over gRPC, and saves an immutable draft in PostgreSQL. Replaying a completed request returns its original snapshot even while Catalog is offline.

The services share one Go module, a PostgreSQL pool constructor, telemetry and listener lifecycle code. Each owns its database, migrations, nested `internal` packages and container image. Buf checks protobuf compatibility. The repository includes integration tests for concurrent submissions, lost commit acknowledgements, mTLS and graceful shutdown.

> **Use synthetic data on loopback only.** Orders uses one fixed local buyer. Before handling real traffic, add authentication and authorization on every request and replay, provision secrets and certificates, and define recovery and operational policies. See [SECURITY.md](SECURITY.md).

## Run the example

Start with Git, Bash, [mise](https://mise.jdx.dev/), Docker with Compose and Buildx, curl, jq, OpenSSL, tar and a C compiler for race tests. Review `mise.toml` before trusting it. From the repository root, initialize the local databases.

```bash
mise trust mise.toml
mise install
mise exec -- just doctor
mise exec -- just up
mise exec -- just migrate catalog
mise exec -- just migrate orders
mise exec -- just seed
```

In two separate terminals run `mise exec -- just run catalog` and `mise exec -- just run orders`. In a third, run `mise exec -- just demo`. Expect one draft and a replay confirmation with the same ID. The HTTP API listens on `127.0.0.1:8080`. Catalog listens on `127.0.0.1:9090`. Readiness is available at `/readyz` on ports 8081 and 8082.

Stop the two services with Ctrl+C, then run `mise exec -- just down`. The development volume persists.

## Verify and adapt

- Run `mise exec -- just check` for fast checks or `mise exec -- just verify` for the full local suite. The latter builds and scans the images and creates isolated temporary test stacks. Use a clean Git checkout.
- To compare against a previous revision, pass its commit ID to `just verify`. After building the current images, run `just matrix <base-sha>` to test mixed versions and rollback.
- Replace `example.com/shop` in the module, imports, protobuf Go package option and lint rules. Run `just generate` and `go mod tidy`. Keep existing RPC names for supported wire contracts.
- Update repository links, `.github/CODEOWNERS` and the security contact. Keep the MIT copyright and permission notice. Add your first service under `services/<name>/cmd/<name>`. Remove unused demo services, migrations and tooling following the [adoption guide in Russian](docs/adopt.md).

The GitHub workflow verifies changes and uploads build evidence. Production deployment is left to each adopter.
