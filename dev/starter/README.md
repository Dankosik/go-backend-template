# HTTP services

## Start with Go

From the project root, use the Go version in [mise.toml](mise.toml). The first run needs access to module downloads or a populated module cache.

```bash
go test ./...
go build ./...
```

For a focused test, replace `<name>` in `go test -count=1 -run '^TestValidate$' -v ./services/<name>/internal/app` with the service name. The sample checks missing, empty, whitespace-only and valid names. These commands do not start containers.

## Develop and verify

Use synthetic data on loopback. Review the files, initialize Git and commit the starting tree. Review the tool pins before running `mise trust mise.toml` and `mise install`, or supply matching binaries on PATH. Activate mise or prefix recipes with `mise exec --`. For the complete PR checks also provide Docker with Buildx, Bash, curl, OpenSSL, ShellCheck and a C compiler for race tests.

For updates, review `TEMPLATE_REVISION` and run `just upgrade-project /path/to/this/project <original-service>` from the new trusted template checkout. Review the three-way merge and test the patch on a branch before accepting the new revision. Port applicable starter changes to additional services separately.

The primary command lives under `services/<name>/cmd/<name>`. For an extra command add `services/<name>/cmd/<binary>` with a main package and its own `smoke.sh`. Pass the binary as the second argument to `just build`, `just image` or `just run`. Extra outputs use `<name>.<binary>`.

Before deploying, use `docs/runtime.md` to size each service and record its resource budget and rollback configuration.

Keep infrastructure in `internal/platform`. When services need the same domain rule, put it in a focused `internal/shared/<name>` package and add its exact path to the space-separated `shared_packages` list in `justfile`. This list starts empty. Run `just check` to verify imports and test every caller.

- Run `just doctor`, `just check` and `just run <name>`. Check the service README and the admin endpoints `/livez` and `/readyz`. Use SIGTERM for shutdown.
- Use `just quick` for host-only feedback during edits. Run `just check` for the full matrix or `CHECK_JOBS=2 just check` to run it in two groups. These commands and `just test <name>` reuse eligible Go test results. `just verify` and `just pr` verify the module cache and force fresh unit and race tests. Set `check_tags` in the justfile for other build tags and run tagged suites explicitly in `verify`.
- See [Go validation](docs/lint.md) for the required builds, import boundaries and exception policy. Run `just lint-review` for advisory findings.
- Run `just add-service <name>` for another HTTP service. Use lowercase letters, digits and internal hyphens, starting with a letter. Go discovery and build outputs reserve `vendor`, `testdata`, `smoke` and `evidence`. Put optional business logic under `services/<name>/internal/domain`. Update the image scenario, tests and README as the operation changes. Give concurrent processes distinct addresses.
- Run `just images` and `just smoke`. Every service supplies a Bash scenario that starts its image ID (argument 1) with the given container name (argument 2) and leaves it running. The runner verifies the image and exit status, then attempts to remove the container. Set `IMAGE_PREFIX` to isolate simultaneous checkouts. Rebuild if a tag no longer matches the Buildx ID recorded under `bin/.images/`.
- Run `just pr <full-base-sha>` before submitting. CI verifies the current code and images and records the PR base, SBOMs and local image IDs. The base identifies the change under review. This HTTP starter has no database or protocol schema to compare. Provide a trusted registry and verify release digests separately.

## Maintain the project

Assign a maintainer to review [weekly dependency updates](.github/dependabot.yml) for Go modules, CI actions and the Dockerfile. Review [mise.toml](mise.toml) and the mise version in [CI](.github/workflows/ci.yml) manually. Change the Go patch and the [builder tag and digest](build/Dockerfile) together. The minimum Go version in `go.mod` is a separate compatibility decision. After updating the tools, check `just doctor` and run the full PR checks on a clean commit. Revert related pins together if verification fails.

A `-dirty` suffix in `TEMPLATE_REVISION` indicates a preview built with local changes. Regenerate from a clean commit for a reproducible starting point.

Keep the MIT notice. Assign code owners and a private security contact. Restrict admin ports. Supply authentication, authorization, traffic limits and recovery procedures before serving users. Record the version of each deployed image and its configuration. Review upstream changes from `TEMPLATE_REVISION` and port applicable fixes with tests.
