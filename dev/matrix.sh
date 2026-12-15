#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh
base=$(git rev-parse --verify --end-of-options "$1^{commit}")
bash dev/check-migrations.sh "$base"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git archive "$base" | tar -xf - -C "$tmp"
for name in catalog orders; do
    docker buildx build --load --file "$tmp/build/Dockerfile" --build-arg "SERVICE=$name" \
      --iidfile "$tmp/$name.image" --tag "$(image_tag "$name" "$base")" "$tmp"
done
export BASE_DIR="$tmp" OLD_CATALOG OLD_ORDERS NEW_CATALOG NEW_ORDERS
OLD_CATALOG=$(<"$tmp/catalog.image")
OLD_ORDERS=$(<"$tmp/orders.image")
NEW_CATALOG=$(image_id catalog)
NEW_ORDERS=$(image_id orders)
bash dev/test-stack.sh matrix
