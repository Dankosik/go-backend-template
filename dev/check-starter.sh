#!/usr/bin/env bash
set -euo pipefail
tmp=$(mktemp -d)
export IMAGE_PREFIX
IMAGE_PREFIX="starter-$(openssl rand -hex 8)"
cleanup() {
    docker image rm "$IMAGE_PREFIX-profiles:local" >/dev/null 2>&1 || true
    rm -rf "$tmp"
}
trap cleanup EXIT
just new-project example.org/product profiles "$tmp/product"
cd "$tmp/product"
MISE_TRUSTED_CONFIG_PATHS="$(pwd -P)/mise.toml"
export MISE_TRUSTED_CONFIG_PATHS
unset APP_ENV DATABASE_URL DB_MAX_CONNS OTEL_EXPORTER_OTLP_ENDPOINT
shellcheck dev/*.sh services/*/smoke.sh
just check
just images
just smoke
