#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
plan="$tmp/plan.json"
jq -es '
    def entry:
        (.image | test("^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$")) and
        (.revision | test("^[a-f0-9]{40}$")) and
        (.platform | test("^linux/[a-z0-9_]+$")) and
        (.configuration | test("^[A-Za-z0-9._-]{1,128}$")) and
        (.schema | type == "number" and . > 0 and floor == .) and
        (.migrations | test("^[a-f0-9]{64}$"));
    if length == 1 and (.[0] | [.old.catalog,.old.orders,.new.catalog,.new.orders] | all(entry))
    then .[0] else error("Invalid release plan") end
' "$1" >"$plan"

prepare() {
    local stage=$1 name=$2 spec image sha platform archive checksum id
    spec=$(jq -er --arg stage "$stage" --arg name "$name" '.[$stage][$name]' "$plan")
    image=$(jq -r .image <<<"$spec")
    sha=$(jq -r .revision <<<"$spec")
    platform=$(jq -r .platform <<<"$spec")
    [[ $(git rev-parse --verify "$sha^{commit}") == "$sha" ]] || fail "Missing source for $stage $name"
    id=$(docker image inspect "$image" | jq -er --arg image "$image" --arg sha "$sha" --arg platform "$platform" '
        .[0] | select((.RepoDigests | index($image)) != null and
          .Config.Labels["org.opencontainers.image.revision"] == $sha and
          (.Os + "/" + .Architecture) == $platform) | .Id') || fail "Image mismatch for $stage $name"
    archive="$tmp/$stage-$name.tar"
    git archive --format=tar "$sha" "services/$name/migrations" >"$archive" || fail "Missing migrations for $stage $name"
    checksum=$(shasum -a 256 "$archive")
    [[ ${checksum%% *} == "$(jq -r .migrations <<<"$spec")" ]] || fail "Migration archive mismatch for $stage $name"
    mkdir -p "$tmp/$stage"
    tar -xf "$archive" -C "$tmp/$stage" || fail "Cannot extract migrations for $stage $name"
    if [[ $name == catalog ]]; then
        git archive "$sha" dev/postgres/seed-catalog.sql | tar -xf - -C "$tmp/$stage" || fail "Missing Catalog seed for $stage"
    fi
    echo "$stage $name $image $id $sha" >&2
    printf '%s\n' "$id"
}

export BASE_DIR="$tmp/old" OLD_CATALOG OLD_ORDERS NEW_CATALOG NEW_ORDERS
OLD_CATALOG=$(prepare old catalog)
OLD_ORDERS=$(prepare old orders)
NEW_CATALOG=$(prepare new catalog)
NEW_ORDERS=$(prepare new orders)
for name in catalog orders; do
    old=$(jq -r --arg name "$name" '.old[$name].revision' "$plan")
    new=$(jq -r --arg name "$name" '.new[$name].revision' "$plan")
    git diff --exit-code --no-renames --diff-filter=MDT "$old" "$new" -- "services/$name/migrations/*.sql"
done
bash dev/test-stack.sh rehearse "$plan" "$tmp/new"
mkdir -p bin/.rehearsals
receipt=$(mktemp -d bin/.rehearsals/run.XXXXXXXX)
cp "$plan" "$receipt/plan.json"
echo "Verified release plan in $receipt/plan.json"
