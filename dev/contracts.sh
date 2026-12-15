#!/usr/bin/env bash
set -euo pipefail
base=$(git rev-parse --verify --end-of-options "$1^{commit}")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
buf format --diff --exit-code
buf lint
schema=(buf.yaml api/proto)
if git cat-file -e "$base:buf.lock" 2>/dev/null; then
    schema+=(buf.lock)
fi
git archive "$base" "${schema[@]}" | tar -xf - -C "$tmp"
(cd "$tmp" && buf build -o old.binpb)
buf breaking --against "$tmp/old.binpb"
# Keep the user's working tree intact even when generation fails.
buf generate --output "$tmp"
diff -ru internal/gen/go "$tmp/internal/gen/go"
changes=$(git status --porcelain --untracked-files=all -- internal/gen/go)
if [[ -n "$changes" ]]; then
    echo "Commit generated files before final verification." >&2
    echo "$changes" >&2
    exit 1
fi
