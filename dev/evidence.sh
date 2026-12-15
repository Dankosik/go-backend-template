#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh
service_targets
dest=bin/evidence
if [[ -e "$dest" ]]; then
    mv "$dest" "$(mktemp -d bin/previous.XXXXXXXX)/evidence"
fi
mkdir -p "$dest"
source_sha=$(git rev-parse HEAD)
printf '%s\n' "$source_sha" >"$dest/source-sha"
git rev-parse "$source_sha^{tree}" >"$dest/source-tree"
git diff --exit-code HEAD --
if [[ -n $(git ls-files --others --exclude-standard) ]]; then
    echo "Use a clean checkout for release evidence." >&2
    exit 1
fi
go version >"$dest/toolchain"
for name in "${targets[@]}"; do
    image=$(image_id "$name")
    if [[ ! -s bin/smoke/$name.image || $(<"bin/smoke/$name.image") != "$image" ]]; then
        echo "Run just smoke on the current $name image before collecting evidence." >&2
        exit 1
    fi
    if [[ $(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") != "$source_sha" ]]; then
        echo "Rebuild $name with just image from the current clean checkout." >&2
        exit 1
    fi
    docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$image" >"$dest/$name.image"
    trivy image --image-src docker --format cyclonedx --output "$dest/$name.cdx.json" "$image"
    if [[ $name != *.* && -d "services/$name/migrations" ]]; then
        git archive --format=tar "$source_sha" "services/$name/migrations" >"$dest/$name-migrations.tar"
        (cd "$dest" && shasum -a 256 "$name-migrations.tar" >"$name-migrations.sha256")
    fi
done
