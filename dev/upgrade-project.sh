#!/usr/bin/env bash
set -euo pipefail
project=$(cd -- "$1" && pwd -P)
name=$2
source dev/service.sh
require_service_name "$name"
[[ $(git -C "$project" rev-parse --show-toplevel) == "$project" ]] || fail "Pass the product repository root."
[[ -z $(git status --porcelain) && -z $(git -C "$project" status --porcelain) ]] || fail "Use clean template and product checkouts."
[[ -d $project/services/$name/cmd/$name ]] || fail "Pass the original primary service name."
base=$(git -C "$project" show HEAD:TEMPLATE_REVISION)
if [[ ! $base =~ ^[0-9a-f]{40}$ ]] || ! git merge-base --is-ancestor "$base" HEAD; then
    fail "The recorded template commit must be in the trusted checkout's history."
fi
module=$(cd "$project" && go list -m -f '{{.Path}}')
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
tmp=$(cd "$tmp" && pwd -P)
git clone -q --no-local --no-checkout . "$tmp/source"
git clone -q --no-local --no-checkout "$project" "$tmp/product"
git -C "$tmp/source" checkout -q --detach "$base"
(cd "$tmp/source" && bash dev/new-project.sh "$module" "$name" "$tmp/old")
bash dev/new-project.sh "$module" "$name" "$tmp/new"
snapshot() (
    cd "$1"
    export GIT_DIR="$tmp/product/.git" GIT_WORK_TREE="$1" GIT_INDEX_FILE="$1.index"
    git add -f -A
    git write-tree
)
old=$(snapshot "$tmp/old")
new=$(snapshot "$tmp/new")
mkdir -p bin
out=$(mktemp -d "$PWD/bin/upgrade.XXXXXXXX")
echo "Upgrade review in $out"
(
    cd "$tmp/product"
    git rev-parse HEAD >"$out/product-sha"
    git diff --name-status "$old" HEAD >"$out/local-changes"
    git diff --name-status "$old" "$new" >"$out/template-changes"
    git diff --binary "$old" "$new" >"$out/upstream.patch"
    if ! git merge-tree --write-tree --merge-base="$old" HEAD "$new" >"$out/merge"; then
        cat "$out/merge" >&2
        fail "Review upstream.patch and resolve conflicts in the product. No update patch was produced."
    fi
    read -r merged <"$out/merge"
    git diff --binary HEAD "$merged" >"$out/update.patch"
)
echo "Review update.patch before applying it to the recorded product commit."
