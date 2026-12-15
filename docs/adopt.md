# Adapt the template to your product

Work in a disposable copy. Record the template tag or exact commit, tool versions and baseline results. Keep the original example intact upstream. The removal steps below assume there are no real records or external consumers yet.

## 1. Rename the module and verify the example

Replace `example.com/shop` in `go.mod`, handwritten imports, protobuf `go_package` options, depguard rules, build settings and documentation. Preserve wire method names and the protobuf package `shop.catalog.v1`. Run `just generate`, review the generated files and run `go mod tidy`. Never edit generated output by hand.

For an unpublished copy, record the reviewed commit with the renamed schema as the comparison base. For a supported API, assess generated client compatibility before changing package options. If the required revision is unavailable, fetch it before comparing schemas.

With the pinned tools and `GOWORK=off`, verify both services and their contracts. Run `just demo` to confirm replay. Assign code owners, a security contact and your team's registry settings.

## 2. Replace the shop with Profiles

1. [Add a service](add-service.md) called `profiles` with one HTTP operation that validates a profile name. Cover valid and invalid names, signal handling and logging. You can reuse `server.Load`, `server.NewHTTP` and `logging.Logger` without a database, RPC or collector. Skip `pg.LoadSettings` and the migrations directory.
2. Stop Catalog and Orders and run `just down`. Unset `DATABASE_URL`, `DB_MAX_CONNS` and `APP_ENV`. Run `just test profiles`, `just build profiles` and `just run profiles`. Stop Profiles and run `just image profiles` with the original Dockerfile. Target discovery and `just evidence` already support services without migrations.
3. Remove `services/catalog`, `services/orders`, `api/http/orders.md`, `api/proto/shop`, the corresponding code under `internal/gen/go` and shop-specific tests. Drop `pg`, `pgtest`, `pgmetrics` and unused packages under `internal/platform`. Check test imports too. The gRPC shutdown test in `server` still needs gRPC. The `logging` package uses the trace API even without `observe`.
4. Remove the Compose stack, SQL, unused collector settings, shop scripts and recipes, including `contracts`, `integration` and `matrix`. Replace `smoke` with both name checks against the **Profiles image** and a `SIGTERM` check. Update `doctor`, `verify`, `pr` and CI. Keep code, build, vulnerability and image revision checks. Change the `shop-` prefix in `image_tag` in `dev/service.sh` and remove migration branches.
5. Remove Buf configuration, generator `tool` entries and unused tools in `mise.toml`, including Goose. Run `go mod tidy`. Update paths in `fmt`, `check`, depguard, `CODEOWNERS` and documentation. If you drop all shared packages, remove `COPY internal/` from the Dockerfile. If only the standard library remains, keep an empty `go.sum` for `COPY go.mod go.sum` or change the instruction.
6. Run the updated PR checks from a clean checkout without PostgreSQL, Compose or Buf. Check source, scripts, docs and CI for leftover shop references and required database settings. Record the commit SHA, commands, results and image ID. Keep Profiles in your copy only.

The copy now evolves independently. Review the template changelog, port applicable fixes and record verification results. New template tags do not change running services.
