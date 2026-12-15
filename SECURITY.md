# Security policy

Report suspected vulnerabilities through [private vulnerability reporting](https://github.com/Dankosik/go-backend-template/security/advisories/new). For a downstream project, contact its maintainer privately. Do not include sensitive details in a public issue.

Include the affected component, commit or image digest, expected boundary, observed impact and a minimal example using synthetic data. Remove all credentials, user records, connection strings and unredacted logs. Maintainers should acknowledge privately, assess affected releases and forks, coordinate a fix and publish verification guidance when safe.

## Before handling real traffic

- **Authenticate and authorize every operation.** Replace the fixed buyer at the [Orders composition root](services/orders/internal/app/run.go). Check the principal's right to act before calling `orders.Create`, including replays. Map verified issuer, organization and subject to a stable internal buyer. Reject untrusted buyer identifiers. If authorization is unavailable, fail closed. mTLS between services does not establish a buyer's identity.
- **Test isolation.** Submit one key for two buyers, revoke one buyer's access between attempts and simulate an unavailable identity provider. Verify the denied caller never receives a stored snapshot. Test recovery with the actual provider before opening the route.
- **Keep credentials outside the repository.** Replace the synthetic credentials in the local stack. Restrict admin listeners and database access. Verify server names and certificate chains, authorize callers and rotate secrets. Use separate application and migration roles.
- **Control diagnostics.** Use fixed event names and public build metadata. Never format request bodies, tokens, DSNs or provider errors into log messages. Review [telemetry boundaries](internal/platform/observe/README.md).
- **Own deployment policy.** Decide ingress, network isolation, registry trust, retention, backup and restore tests, service objectives and incident response. Review Go and image scan findings. Each security exception needs an owner, affected artifact, mitigation, rationale and expiry.
- **Set a private reporting channel for your fork.** Update this file and check that reports reach the responsible team.
