#!/usr/bin/env bash
# Build the actual baseline, never regenerate its client with candidate tools.
set -euo pipefail
base=$(git rev-parse --verify --end-of-options "$1^{commit}")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git archive "$base" | tar -xf - -C "$tmp"
for name in catalog orders; do
    docker buildx build --load --file "$tmp/build/Dockerfile" --build-arg "SERVICE=$name" \
      --tag "shop-$name:$base" "$tmp"
done
OLD_CATALOG="shop-catalog:$base" OLD_ORDERS="shop-orders:$base" bash dev/test-stack.sh matrix
