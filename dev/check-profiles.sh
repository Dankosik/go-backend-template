#!/usr/bin/env bash
set -euo pipefail

mode=${1:-full}
case $mode in check|full) ;; *) echo "Use check-profiles check or full." >&2; exit 2 ;; esac
tmp=$(mktemp -d)
export IMAGE_PREFIX
IMAGE_PREFIX="profiles-$(openssl rand -hex 8)"
cleanup() {
    local record
    for record in "$tmp"/bin/.images/*; do
        [[ -s $record ]] || continue
        docker image rm "$IMAGE_PREFIX-${record##*/}:local" >/dev/null 2>&1 || true
    done
    rm -rf "$tmp"
}
trap cleanup EXIT
git archive HEAD | tar -xf - -C "$tmp"
cd "$tmp"
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
MISE_TRUSTED_CONFIG_PATHS="$(pwd -P)/mise.toml"
export MISE_TRUSTED_CONFIG_PATHS
prefix=sample
while compgen -G "services/$prefix-*" >/dev/null; do
    prefix="sample-$(openssl rand -hex 4)"
done
for profile in http http-postgres grpc grpc-postgres http-grpc worker; do
    just add-service "$prefix-$profile" "$profile"
done
just add-service "$prefix-composed" http --grpc-client=inventory --http-client --grpc-client="$prefix-http-grpc"
just add-component "$prefix-composed" postgres --apply >/dev/null
just add-service "$prefix-poller" worker --postgres --grpc-client=inventory
shellcheck -x services/"$prefix"-*/smoke.sh services/"$prefix"-*/cmd/*/smoke.sh
just _fresh
if [[ $mode == full ]]; then
    just integration
    just images
    just smoke
fi
