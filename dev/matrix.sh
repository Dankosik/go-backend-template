#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh
base=$(git rev-parse --verify --end-of-options "$1^{commit}")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git archive "$base" | tar -xf - -C "$tmp"
changes=$(git diff --no-renames --name-only --diff-filter=MDT "$base" -- 'services/*/migrations/*.sql')
if [[ -n $changes ]]; then
    legacy=services/orders/migrations/00001_drafts.sql
    if [[ $changes != "$legacy" || $(git rev-parse "$base:$legacy") != 8509a4926423ebaf7006a0b8e982ca5fa724726b ||
          $(git hash-object "$legacy") != 6ab723aa8f094d524077118441b635101a2fb7a2 ]]; then
        echo "Preserve existing SQL migrations and add a new revision instead: $changes" >&2
        exit 1
    fi
fi
for name in catalog orders; do
    docker buildx build --load --file "$tmp/build/Dockerfile" --build-arg "SERVICE=$name" \
      --tag "$(image_tag "$name" "$base")" "$tmp"
done
export BASE_DIR="$tmp" OLD_CATALOG OLD_ORDERS NEW_CATALOG NEW_ORDERS
OLD_CATALOG=$(docker image inspect --format '{{.Id}}' "$(image_tag catalog "$base")")
OLD_ORDERS=$(docker image inspect --format '{{.Id}}' "$(image_tag orders "$base")")
NEW_CATALOG=$(image_id catalog)
NEW_ORDERS=$(image_id orders)
bash dev/test-stack.sh matrix
