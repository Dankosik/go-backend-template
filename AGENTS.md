# Project rules

**Think like a maintainer.** You are responsible for the code you write and the decisions you make. Exercise independent engineering judgment. Make choices as if you will be the one maintaining, debugging, and evolving this project for years to come.

- Write everything in English.
- No comments in handwritten code or tests. Express invariants through names, types and tests. Keep rationale in docs. Delete commented-out code. Preserve tool directives and never edit generated files by hand.
- Prefer idiomatic Go and maintained libraries over custom implementations. Preserve service boundaries and wire compatibility.
- Keep business decisions, models and adapters in the owning service. Keep reusable infrastructure in `internal/platform` and generated protocols in adapters.
- Start from the closest available `just add-service` profile. Reuse platform lifecycle and transport packages. Keep operation permissions, retry safety, dependency budgets and readiness with the service. Verify cancellation, error responses and shutdown on the mounted transport.
- In the full template, use typed HTTP operations for ordinary JSON requests. Keep domain packages independent of transport, environment, logging and telemetry. Put shared peer contracts in `internal/clients/<peer>` and map their results to local decisions at the service boundary.
- Preview component changes before applying them. Keep `service.profile`, startup, readiness and image scenarios consistent. Exercise affected examples with `just check-five` and template changes with `just check-profiles` when available.
- When changing generated services, update their source templates, examples and image scenarios together. Preserve the standalone HTTP project's dependency isolation.
- Share a domain rule only when multiple services need the same behavior. Use a focused `internal/shared/<name>` package with standard-library dependencies, no transport or storage code, and tests for the rule. Add its exact module-relative path to `shared_packages` in the root justfile. Test each caller's response to invalid input.
- Test changed behavior. Run `just check` locally and `just pr <full-base-sha>` before submitting.
