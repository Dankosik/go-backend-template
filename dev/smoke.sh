#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh
service_targets

check_image() (
    local name=$1 script="services/$1/smoke.sh"
    if [[ $name == *.* ]]; then script="services/${name%%.*}/cmd/${name#*.}/smoke.sh"; fi
    [[ -s $script ]] || fail "Missing image scenario: $script"
    shellcheck -x "$script"
    local image container
    image=$(image_id "$name")
    container="gbt-$name-$(openssl rand -hex 8)"
    trap 'docker rm -fv "$container" >/dev/null 2>&1 || true' EXIT
    echo "Checking $name ($image)"
    bash -eu -o pipefail "$script" "$image" "$container"
    [[ $(docker inspect --type container --format '{{.Image}} {{.State.Running}}' "$container") == "$image true" ]] ||
        fail "$name must leave the tested image running as $container"
    docker stop --time 20 "$container" >/dev/null
    [[ $(docker inspect --type container --format '{{.State.ExitCode}}' "$container") == 0 ]] ||
        fail "$name did not stop cleanly"
    printf '%s\n' "$image" >"bin/smoke/$name.image"
)

for name in "${targets[@]}"; do
    if [[ -s bin/smoke/$name.image ]]; then
        [[ $(<"bin/smoke/$name.image") == "$(image_id "$name")" ]] || fail "Image changed during smoke: $name"
    else
        check_image "$name"
    fi
done
