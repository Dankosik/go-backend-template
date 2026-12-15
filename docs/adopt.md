# Adapt the template to your product

## Start an HTTP-only project

From a clean source checkout, review `mise.toml`, install the pinned tools with mise and use the following command. The first argument is the new Go module, the second is the initial service name and the last is a new directory under an existing parent.

```bash
mise exec -- just new-project example.org/product profiles ../product
```

The generator stages a new directory from the current files and refuses to replace an existing destination. `TEMPLATE_REVISION` contains the source commit. A `-dirty` suffix marks a local preview if the checkout has staged, unstaged or untracked changes. Regenerate from a clean commit before publishing. The generator leaves Git initialization and repository ownership to you. Review the generated README, tool pins and CI workflow. Retain the MIT notice. Configure your code owners, registry and private reporting channel. Initialize Git and commit the files before running revision-based checks.

The new project includes the HTTP lifecycle, structured logging with trace correlation, tests, a Dockerfile and checks for every image. It has no database, collector, protobuf generation, Compose stack or shop contracts. `just add-service <name>` works in both projects. Use a distinct `IMAGE_PREFIX` for concurrent builds.

In the generated repository, run `just doctor`, `just check`, `just run profiles` and `just pr <full-base-sha>`. The sample accepts a nonblank name and rejects a blank one. Each image scenario must pass on the actual built image and leave it running for the shutdown check. See the service README for addresses.

## Keep the shop or an existing API

Run the source README demo on synthetic data. Use this path when you need the PostgreSQL, gRPC and mixed-version examples. Rename `example.com/shop` in the module, imports, protobuf `go_package` and documentation. Run `just generate` and `go mod tidy`. The import check reads the module name from Go. Keep the protobuf package and method names. Never edit generated output by hand.

Buf's FILE rules detect a change of `go_package` even if the RPC path stays the same. For an unpublished project, review the exact schema diff and bootstrap with the renamed schema before importing it into a new repository. If GitHub Template already created the initial commit, review the initial transition separately. A normal PR against the original schema will flag that package change. Keep future PR comparisons tied to the event base. Comparing against HEAD only verifies the current tree.

For a supported API, preserve published import paths or coordinate a client migration. Verify supported clients against both server versions and test rollback before retiring any path. Retain deployed migration files and records.

## Maintain the copy

For a project created with `just new-project` since v1.2.0, use a clean, trusted template checkout with full history, the pinned tools and Git with `merge-tree --merge-base` support. From the target template revision run `just upgrade-project ../product profiles`. Supply the original primary service name. Review the recorded `TEMPLATE_REVISION` first. The command executes the old and new template generators locally. Use reviewed revisions only.

The command reconstructs both starters with the product module path and uses a three-way Git merge in temporary clones. The product stays untouched. In the printed review directory compare `local-changes`, `template-changes` and `upstream.patch`. On conflicts inspect `merge` and port the changes on a product branch. A clean merge writes `update.patch` against `product-sha`. Treat the review directory as private. It may contain local context.

Review the patch and verify the product is clean and still at the recorded commit. In the product use `git apply --check /absolute/path/to/update.patch` and then `git apply --index /absolute/path/to/update.patch` on a branch. Review generated defaults and existing services independently. Subsequent services created with `just add-service` may need the same changes to their own startup and smoke code. Commit the reviewed result, run `just check` and `just pr <full-product-base-sha>`, and revert the upgrade commit on regression. Keep the prior revision until the checks and review pass.

For a renamed or deleted primary service, a forked generator, a missing source commit or a full GitHub Template copy, use the manual process below. Track upstream repository and SHA separately from the product commit. Compare the platform, CI, Dockerfile, tool pins and service files by component.

Template tags do not update a generated repository. Review the upstream changelog and diff from the recorded revision. Port applicable fixes, including changes to scripts and existing services created from older starter files. Record the responsible owner, applied commit, checks and any deferred changes before advancing the tracked revision.
