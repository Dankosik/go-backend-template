#!/usr/bin/env bash
# Local evidence only. A deployment needs separately authenticated provenance.
set -euo pipefail
dest=bin/evidence
if [[ -e "$dest" ]]; then
    mv "$dest" "$(mktemp -d bin/previous.XXXXXXXX)/evidence"
fi
mkdir -p "$dest"
source_sha=$(git rev-parse HEAD)
printf '%s\n' "$source_sha" >"$dest/source-sha"
git diff --exit-code HEAD --
if [[ -n $(git ls-files --others --exclude-standard) ]]; then
    echo "Use a clean checkout for release evidence." >&2
    exit 1
fi
go version >"$dest/toolchain"
for dir in services/*; do
    name=${dir##*/}
    [[ -f "$dir/cmd/$name/main.go" ]] || continue
    tag="shop-$name:local"
    image=$(docker image inspect --format '{{.Id}}' "$tag")
    if [[ $(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") != "$source_sha" ]]; then
        echo "Rebuild $name with just image from the current clean checkout." >&2
        exit 1
    fi
    docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$image" >"$dest/$name.image"
    trivy image --image-src docker --format cyclonedx --output "$dest/$name.cdx.json" "$image"
    if [[ -d "$dir/migrations" ]]; then
        git archive --format=tar HEAD "$dir/migrations" >"$dest/$name-migrations.tar"
        shasum -a 256 "$dest/$name-migrations.tar" >"$dest/$name-migrations.sha256"
    fi
done
