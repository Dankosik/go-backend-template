# Release and roll back one service

Track four versions independently. The template tag identifies the starting tree, `shop.catalog.v1` identifies the wire contract, each database has a Goose revision, and each deployed image has a registry digest, platform and source commit. A shared package change needs tests for both services. Each owner chooses a rollout date.

## Checks and artifacts

[CI](../.github/workflows/ci.yml) runs on Ubuntu 24.04 with the Go patch in [mise.toml](../mise.toml), `GOWORK=off` and `GOTOOLCHAIN=local`. Actions are pinned by SHA. Repository contents are read-only. Keep test caches separate from trusted release caches. PR jobs need no publishing credentials.

For a PR, GitHub checks the proposed merge commit against the PR base. To repeat the job, use a clean checkout of that merge commit with history and run **`just pr <full-base-commit-SHA>`**. The recipe rejects abbreviated hashes, tags and branch names. Check the base SHA against the PR event. The recipe runs the following steps in order.

| Command | Coverage |
|---|---|
| `shellcheck dev/*.sh`, `just doctor` | Check shell scripts, tool versions and Docker, Compose and Buildx availability. |
| `just verify <base>` | Run static checks, `go mod verify`, fresh unit tests, `contracts <base>`, `lint-migrations <base>`, race tests, `integration`, starter verification, `images`, `smoke`, `smoke-runtime` and `security`. The last step runs govulncheck on Go code and Trivy on the images. HIGH or CRITICAL image findings fail the job. |
| `just matrix <base>` | Build baseline images and apply the baseline migrations and seed. Create a draft before any upgrade. Rehearse all four Catalog and Orders pairings and rollback. For a standalone run, build candidate images first with `just images`. |
| `just evidence` | Collect records in `bin/evidence/` from a clean tree. CI retains the artifact for seven days. |

On a push to `main`, CI compares schemas with the pre-push commit. Each push has a distinct concurrency group, so a newer push cannot replace a queued or running check. Only superseded PR runs are canceled. An initial push with an all-zero previous SHA and a manual run use the checked-out revision. These runs skip `matrix`. Locally, `contracts` and `verify` default to `HEAD`. Pass the supported revision explicitly for compatibility checks.

`just doctor` checks the active Go compiler against the mise pin and Docker builder in both projects. `just check` validates the workflow with actionlint, [build targets](add-service.md), formatting and module tidiness. It runs the [Go validation matrix](lint.md) and regular tests. Use `just lint-review` for additional advisory findings.

The [Catalog TLS contract test](../tests/contract/catalog_test.go) deliberately sets a TLS 1.2 ceiling and checks rejection. Its [G402 exception](../.golangci.yml) matches this file, message and dialer only. Catalog maintainers should remove it when the negative test changes. The HTTP starter omits this exception.

`just test <service>` and `just check` allow Go to reuse successful test results. Both `just verify` and `just pr` run the same static checks once, verify the module cache and force fresh unit and race tests with `-count=1`. Live dependency tests also force fresh execution. To repeat the runtime checks separately, build with `just images` and run `just smoke-runtime` for the [container limits](../dev/runtime.yaml) scenario.

`just check-starter` generates, checks, builds, exercises and stops a separate HTTP project. Run `just check-starter full` before tagging. It commits the generated project in a temporary Git repository, adds a second service and runs the generated project's own `just pr` against its initial commit. It uses the installed tools. `just verify <base>` selects this longer path for changes to tooling, the platform, CI or generation inputs and runs the single-service check otherwise.

`just contracts <base>` checks Buf formatting, lint and breaking changes. It regenerates into a temporary directory, compares against `internal/gen/go` and rejects uncommitted changes there, including untracked files.

### Checking resource limits

The runtime scenario starts the same Catalog and Orders images twice. The second run requests 0.5 CPU, 256 MiB of memory with no swap and `GOMEMLIMIT=192MiB`. These are test inputs. Docker inspection checks the configured limits. The Collector payloads distinguish both runs by instance and show the effective processor limit, memory limit and default `GOGC=100`.

On Go 1.27 the limited process should report the smaller of two and the control's processor count. Use a runner with more than two available CPUs to demonstrate the reduction. On smaller runners the test reports that CPU quota detection is inconclusive and still exercises the remaining checks.

Both constrained services run with `MAX_IN_FLIGHT=1`. A blocked Orders insert must cause another request to return `503 overloaded`. The admitted write must finish during SIGTERM drain. The final Collector payload must show time at capacity and zero remaining handlers in both services, refusals only in Orders, two new drafts and one replay. Measure service latency and capacity separately.

### Review new migrations

Run `just lint-migrations <base>` to review files added under `services/*/migrations/*.sql` since the base. The default base is `HEAD`, which includes staged and untracked additions in the review. With no additions, the command skips [Squawk](https://squawkhq.com/docs/safe_migrations) entirely. Otherwise mise runs version 2.70.0 on demand.

The [check](../dev/lint-migrations.sh) reads the Goose `Up` section, respects `NO TRANSACTION` and targets the PostgreSQL version in Compose. Review `Down` separately. Check warnings for blocking indexes, required columns and missing timeouts against the populated database and the previous service version.

**Squawk is advisory.** Findings and an unavailable tool produce warnings and let verification continue. A green build alone cannot confirm that lint ran. Goose still applies migrations. The [matrix](#checking-stored-data-and-rollback) still enforces migration history and compatibility.

### Checking stored data and rollback

Both `just contracts <base>` and standalone `just matrix <base>` reject edits and deletions of existing SQL migrations relative to the supplied base. This covers pushes through `just verify <base>` even when the matrix is skipped. The only historical exception is the exact pair of Git blobs for the removed comment in Orders migration 1 between v1.0.0 and v1.1.0. Keep published migration archives immutable.

The old processes create a draft with a mixed-case key before the first candidate migration. Each owner upgrades separately while the old processes still run. The matrix checks the original response bytes and stored values after each step and after refreshing the fixture. It also tracks drafts created by the upgraded Orders with old Catalog and by both upgraded services. After rollback, every tracked key must replay and reject a conflicting request with Catalog offline.

Both Orders versions read the original result. On a fresh key the test holds a PostgreSQL lock until it sees two blocked writers. Both must return the same response and exactly one saved row. After the candidate stops the original instance must still serve both keys. The rest of the matrix also checks conflicts and replays after stopping Catalog.

### Rehearse exact shop images

Use `just rehearse plan.json` to supply independent baselines instead of rebuilding both neighbors from one commit. Use only reviewed source revisions and trusted images. Preload each repository digest on the target platform. This command never pushes or pulls the service images. It runs the shop in disposable Compose with synthetic credentials and mTLS. Each passing run saves the plan in a fresh directory under `bin/.rehearsals/` and prints the path. Save this file with the logs, verified provenance, SBOMs and matching configuration records.

The JSON object has `old` and `new` members, each with a `catalog` and an `orders` entry. Old entries describe the rollback pair. Repeat an entry when that service stays unchanged. Each entry supplies these fields.

| Field | Value |
|---|---|
| `image` | Full canonical repository digest, for example `registry.example.org/shop/orders@sha256:…`. |
| `revision` | Full Git SHA matching the image revision label. Keep these commits available locally. |
| `platform` | OS and architecture, for example `linux/amd64`. |
| `configuration` | Public identifier of the separately retained configuration. This records intent. The exercise always uses the test settings in `dev/test.yaml`. |
| `schema` | Positive numeric Goose revision after applying all migrations from this commit. |
| `migrations` | SHA-256 hex string from the service's Git tar archive in build evidence. |

The runner checks each local digest, revision label and platform, pins the resolved image ID, verifies migration archives before applying them, then checks the actual database revisions. It rejects edits to published migrations. The four entries identify the tested neighbors. Repeat for other supported neighbors. This exercise cannot authenticate image provenance or reproduce deployment settings. Supply production verification separately.

### Upgrading from v1.0.0

Run `just images` and `just matrix v1.0.0` with **`CHECK_TITLE_UPGRADE` unset**. Both services already supported `display_title` in v1.0.0. Orders uses a nonempty `display_title` or falls back to `title`. Replays preserve the original snapshot across upgrades and rollback.

Use `CHECK_TITLE_UPGRADE=1 just matrix <base>` only for historical binaries where neither service supported the field. For a fresh draft of `p1`, that check expects `Tea` with either historical binary and `Tea 100 g` with both new binaries.

### Verifying the evidence

Buildx records a local ID per command under `bin/.images/`. Smoke, vulnerability scans, the candidate matrix and evidence use that ID and reject a moved tag. Run `just images` before using this workflow for the first time or after changing `IMAGE_PREFIX`. The source matrix also uses the exact IDs produced by its two baseline builds.

After extracting a checks archive, run `shasum -a 256 -c *-migrations.sha256` in the directory containing the migration archives. Older sidecars include `bin/evidence/` in their paths. Extract those bundles into `bin/evidence/` and verify from its parent repository root.

`just smoke` clears previous image receipts. The shop stack and [service scenarios](add-service.md#required-image-scenario) record the local image IDs they exercised. `just evidence` requires a matching receipt and checks each image's `org.opencontainers.image.revision` label against the clean checkout's SHA. Rebuild and repeat smoke after changing commits or building from a dirty tree. Keep `source-sha`, `source-tree`, the Go version, image IDs and platforms, CycloneDX SBOMs and any migration archives and SHA-256 checksums. Archives come from that commit only for services with migrations.

`just pr` adds `base-sha`. CI adds the PR branch's `head-sha` and `run-attempt`. Match these to the event and run attempt. The `source-sha` identifies the tested merge commit. Save build, scan and test logs too. Local labels and image IDs cannot authenticate build provenance. CI neither publishes nor deploys images.

For deployment, build the selected target in a trusted environment for Linux amd64, verify provenance and match the tested digest in your private registry. Record the revision range in a separate migration artifact. Only the migration job receives migration credentials. Services do not migrate at startup.

## Rehearse an Orders release

Use an isolated stack, synthetic requests and databases that persist throughout the rehearsal. Keep demo Orders local and closed to external traffic.

1. Record both image digests, configuration versions and Goose revisions. Create a draft and keep its ID and snapshot in restricted test records.
2. Test the candidate Orders with Catalog running. If new columns or tables are necessary, apply a compatible migration once as the Orders migrator with bounded lock waits. Check that both binaries can read and write the expanded schema. Defer destructive changes until the rollback window closes.
3. Deploy only Orders. Verify the running digest and `/readyz`. Replay the original request and confirm the same ID, snapshot and single database row. Create and replay another draft. Compare latency, error rates and pool waits with the baseline.
4. On regression, stop the rollout and restore the previous Orders digest and compatible configuration. Leave Catalog and the expanded schema in place. Replay both drafts. Never run `goose down` automatically on image rollback. If the old binary cannot use new data, agree on a forward fix or rehearse recovery before deployment.

The example below assumes a hypothetical Orders migration. The current revisions are Orders 1 and Catalog 2. Keep the existing revision if no migration is needed. Replace O1, O2 and C1 with full digests and record the operator, timestamp, SHA and outcome at each step.

| Stage | Orders / config | Catalog | Orders / Catalog revisions | Evidence |
|---|---|---|---|---|
| Baseline | O1 / cfg7 | C1 | 1 / 2 | Original draft ID and snapshot |
| Migration | O1 / cfg7 | C1 | 2 / 2 | Archive checksum, reads and writes by old binary |
| Orders release | O2 / cfg8 | C1 | 2 / 2 | Running digest, original replay, new draft, row count |
| Rollback | O1 / cfg7 | C1 | 2 / 2 | Both IDs and snapshots after rollback |

## Keep the tools current

The template maintainer in [CODEOWNERS](../.github/CODEOWNERS) owns the build inputs. Each generated repository needs its own owner. Review [Dependabot proposals](../.github/dependabot.yml) weekly and check the remaining pins in the same review. Handle urgent security updates as soon as they are available.

| Input | Update path | Verification |
|---|---|---|
| Application dependencies and protobuf plugins | Review Go module proposals against `go.mod` and `go.sum`. Check the selected graph with `go list -m all`. Keep unrelated CLI dependencies outside this graph. | Check transitive changes, regenerate with `just generate` for a plugin update, review the output and run `just contracts <base-sha>` on a clean commit. |
| Go compiler | The `go` directive sets the minimum. Update the exact `go = "…"` pin in `mise.toml` and the builder tag and digest in [build/Dockerfile](../build/Dockerfile) together. | Check `go version`, `go env GOVERSION GOTOOLCHAIN GOWORK` and `just doctor`. Confirm the digest belongs to the intended tag and supports your target architectures. |
| External tools | Review the versions in `mise.toml`, the mise action's `with.version` and the Squawk pin in [lint-migrations.sh](../dev/lint-migrations.sh) manually. | Run `mise install` after reviewing the diff. Reproduce affected checks and review new diagnostics before accepting rules. |
| CI actions, Docker and Compose | Review proposed action SHAs and image tags and digests against publisher releases. Verify the actual files discovered by the bot. | Run actionlint, build and exercise the images. For PostgreSQL major changes, rehearse data upgrade and recovery before reusing a volume. |

For tooling changes run `just check` and `just pr <full-base-sha>` on a clean commit. Confirm that the full starter rehearsal ran or run `just check-starter full` separately. The rehearsal uses installed tools. Before introducing a lockfile, verify a cold locked installation on every supported host and separately in the smaller generated project. A lock for a source-built CLI can record the top-level version without covering its compiled binary.

If a setup fails, compare `mise ls --current`, the executable paths on the runner and the versions printed by `just doctor`. Check `go env GOMODCACHE GOCACHE` against the workflow paths. Restore caches after checkout and before mise installs govulncheck. Verify a cold fill and an exact-key warm rerun. A cache hit followed by a tar warning means extraction failed. Keep read-only module permissions and fix the ordering or isolate the conflicting cache.

Revert a faulty tooling change as a unit, including related digests, manifests and generated output. Reinstall the reviewed pins, repeat the failing command and run the complete PR checks. For a known vulnerability follow the [security policy](../SECURITY.md) and record the affected versions, owner, mitigation and expiry.

## Before tagging the template

For an urgent product fix, start from the recorded source SHA of the affected image on a maintenance branch. Apply the smallest compatible change. Test it against the deployed schema and neighbor digests including rollback, then build and verify the new digest. Port the fix to main and record which releases still need it. Keep previous images and configuration available until the rollback window closes.

Use forward-only migrations with bounded lock waits. Add new columns before changing readers or writers. For large tables consider adding supported constraints with `NOT VALID`, repairing existing rows and validating separately. Rehearse on representative volumes. Never edit archived migrations, including existing Down blocks.

On one source SHA, collect results from a clean README run, import restrictions, schema generation and compatibility, [Orders scenarios](../api/http/orders.md), database isolation and migrations. Include failure and recovery tests, mTLS, shutdown, telemetry, all image pairs, an independent Orders rollback and the [Profiles exercise](adopt.md). Identify simulated faults, skipped or failed checks, missing evidence and vulnerability decisions.

Verify owners, retain the [MIT license](../LICENSE), update the [changelog](../CHANGELOG.md) and review [real-traffic requirements](../SECURITY.md). Template releases and service deployments are separate operations.
