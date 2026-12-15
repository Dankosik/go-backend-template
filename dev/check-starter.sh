#!/usr/bin/env bash
set -euo pipefail
mode=${1:-smoke}
case $mode in
    auto)
        if git diff --quiet "$2" -- dev internal/platform .github build docs/runtime.md docs/lint.md go.mod go.sum mise.toml justfile .dockerignore .golangci.yml .gitignore LICENSE AGENTS.md; then
            mode=smoke
        else
            [[ $? == 1 ]] || exit 2
            mode=full
        fi ;;
    smoke|full) ;;
    *) echo "Use check-starter smoke or check-starter full." >&2; exit 2 ;;
esac
tmp=$(mktemp -d)
export IMAGE_PREFIX
IMAGE_PREFIX="starter-$(openssl rand -hex 8)"
cleanup() {
    for service in profiles billing-api; do
        docker image rm "$IMAGE_PREFIX-$service:local" >/dev/null 2>&1 || true
    done
    rm -rf "$tmp"
}
trap cleanup EXIT
just new-project example.org/product profiles "$tmp/product"
cd "$tmp/product"
MISE_TRUSTED_CONFIG_PATHS="$(pwd -P)/mise.toml"
export MISE_TRUSTED_CONFIG_PATHS
unset APP_ENV DATABASE_URL DB_MAX_CONNS OTEL_EXPORTER_OTLP_ENDPOINT
shellcheck -x dev/*.sh services/*/smoke.sh
if [[ $mode == full ]]; then
    unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
    export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
    export GIT_AUTHOR_NAME=Starter GIT_AUTHOR_EMAIL=starter@example.invalid
    export GIT_COMMITTER_NAME=$GIT_AUTHOR_NAME GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL
    git init -q -b main
    git add -- .
    git commit -qm 'Create HTTP project'
    base=$(git rev-parse HEAD)
    just add-service billing-api
    git add -- services/billing-api
    git commit -qm 'Add second HTTP service'
    just pr "$base"
    exit 0
fi
just _fresh
just images
just smoke
