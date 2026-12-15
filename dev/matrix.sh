#!/usr/bin/env bash
# Build the actual baseline, never regenerate its client with candidate tools.
set -euo pipefail
source dev/service.sh
base=$(git rev-parse --verify --end-of-options "$1^{commit}")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git archive "$base" | tar -xf - -C "$tmp"
for name in catalog orders; do
    docker buildx build --load --file "$tmp/build/Dockerfile" --build-arg "SERVICE=$name" \
      --tag "$(image_tag "$name" "$base")" "$tmp"
done
OLD_CATALOG=$(image_tag catalog "$base") OLD_ORDERS=$(image_tag orders "$base") bash dev/test-stack.sh matrix
