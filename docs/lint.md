# Go validation

Run `just check` at the module root with the tools pinned in [mise.toml](../mise.toml). Local unit tests can reuse cached results. PR and push verification run the same static checks and force fresh tests. Fix existing and new findings across the whole module. Run `just pr <full-base-sha>` before submitting.

## Check modes

| Command | Coverage |
|---|---|
| `just quick` | During edits, check the workflow, service discovery, formatting and module tidiness. Run import checks, vet, the required lint profile and unit tests on the default host build. Skip the other builds and Git file inventory. |
| `just check` | Run every required build, compare selected files with Git, then run unit tests. Use this before submission. |
| `CHECK_JOBS=2 just check` | Run the same full matrix in two groups. Each group writes its own diagnostics and file list. Both must succeed. The parent combines the file lists for one Git comparison. |

`CHECK_JOBS` accepts `1` (default) or `2`. It also applies to the full static checks inside `just verify` and `just pr`. Those commands still force fresh tests. `just quick` always uses one group. CI uses the default unless explicitly configured.

Parallel mode alternates the configured host builds between the groups and assigns Linux to the next group. It allows concurrent golangci-lint processes and limits each group's Go tools to four logical processors, preserving lower positive `GOMAXPROCS` settings. Test execution is unchanged. Diagnostics print in group order after both workers finish. On a busy or memory-constrained machine this can take longer or delay the first error. Unset `CHECK_JOBS` to stream results sequentially. Compare both modes on the same edits before choosing a local default.

## Required checks

The full template also checks service and client boundaries. Business operations report outcomes to adapters. Direct process configuration, logging and OpenTelemetry imports in domain code fail lint. The transport adapters cannot import storage, client packages, workers or bootstrap wiring.

[dev/boundaries.sh](../dev/boundaries.sh) validates the [configuration](../.golangci.yml) and runs the import checks, native Go vet and golangci-lint for each build. It checks the host default, each tag from `check_tags` in the justfile, and the full combination. Both projects default to `integration,smoke`. The last build can miss files with negative constraints. Linux amd64 with cgo disabled covers the default CI image target. Add other shipped targets or tag combinations to the same runner when needed.

To reproduce one build, use the same environment as the recipes.

```bash
export GOWORK=off GOTOOLCHAIN=local
go vet -mod=readonly -tags=integration ./...
golangci-lint run -c .golangci.yml --build-tags=integration ./...
```

In a Git checkout, the runner compares tracked and non-ignored untracked Go files and module manifests with the union of selected files. Investigate missing files, nested modules and intentional fixtures before changing the scope. A generated project can run the checks before Git initialization. File accounting starts when the project has its own Git root.

- Go enforces internal visibility. The import check derives the current module name and checks service ownership and platform isolation, including test imports. Business code can import its own domain subtree and the exact `internal/shared` package paths listed in `shared_packages` in the justfile. Storage and transports remain separate. Depguard restricts external imports in business, shared and transport code. Register custom layers with both checks.
- The explicit linter list includes tests. It checks error handling, nil flows, resource ownership, synchronization, security-sensitive calls and test reliability. The formatter uses plain gofmt. Generated findings are filtered by the standard generated header. Regenerate at the source. Handwritten consumers still receive all checks.
- Keep error wrapping deliberate. Wrapping makes a cause observable to callers. Review intentionally discarded errors, especially writes, flushes and finalization. Check that contexts have the right parent and deadline. Verify shutdown and drain lifetimes with tests. Inspect rows errors after iteration and every path out of a transaction. A clean static run cannot prove cleanup, retry safety or absence of races.

The required gosec rule `G602` catches some out-of-range slice accesses, such as reading `s[2]` after `s := make([]int, 2)`. Keep boundary tests for variable lengths. For example, `len(b) >= 4` still allows a panic at `b[4]` when the length is four. The analyzer can miss this without a caller that supplies a four-byte slice.

## Exceptions and review

Use `just lint-review` for a separate, non-blocking review of explicit error discards, context propagation, shadowing, SQL and security findings. This [profile](../dev/golangci.review.yml) reports findings without failing on their count. Tool and configuration errors still fail the command. Do not apply findings mechanically or log raw errors to satisfy a rule.

Keep rationale in documentation. Avoid new inline suppressions. The gate rejects blanket and stale nolint directives. Prefer a correction that preserves the contract. For a proven false positive, constrain the exception by linter, path and diagnostic, and by source when possible. Record the owner, reproducer and removal condition here. Review matches over the whole matrix. An exception used only by integration tests can be unused in a default build.

- Test infrastructure may use `httptest.NewRequest` for synthetic inbound requests and `net.Listen` for harness listeners, including cleanup after the test context is canceled. Platform maintainers should revisit this exception if the harness changes. Outbound calls still need an appropriate context.

## Tool upgrades

Change pins deliberately. Compare `golangci-lint linters --json`, `golangci-lint formatters` and `go tool vet help` on both versions. Use `GL_DEBUG=govet,staticcheck,gocritic,revive golangci-lint run -v -c .golangci.yml ./...` to inspect individual checks. Validate both configurations and compare full diagnostics, runtime and memory on the same source. Exercise the generated starter as well as the template. Keep issue limits and diff filters off.

Before making a new rule mandatory, show a failing example and a legitimate control. If a rule becomes unreliable, move that rule to review with a reproducer and owner. For a runner regression, restore the previous compatible pin and configuration together. Preserve import checks, file coverage and runtime tests.
