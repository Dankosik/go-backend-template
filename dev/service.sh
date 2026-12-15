#!/usr/bin/env bash
set -euo pipefail

fail() { echo "$1" >&2; exit 2; }

require_service_name() {
    local LC_ALL=C
    [[ $1 =~ ^[a-z][a-z0-9-]*$ && $1 != *- ]] || fail "Invalid service name: $1"
    case $1 in
        testdata|vendor) fail "Go package discovery skips services named $1." ;;
        smoke|evidence) fail "The output directory bin/$1 is reserved." ;;
    esac
}

service_targets() {
    local LC_ALL=C dir name path binary target actual expected dotglob=0
    local commands=()
    targets=()
    shopt -q dotglob && dotglob=1
    shopt -s dotglob
    for dir in services/*; do
        [[ -d $dir ]] || continue
        name=${dir##*/}
        require_service_name "$name"
        [[ -d $dir/cmd/$name ]] || fail "Missing primary command: $dir/cmd/$name"
        for path in "$dir"/cmd/*; do
            [[ -d $path ]] || continue
            binary=${path##*/}
            require_service_name "$binary"
            commands+=("$PWD/$path")
            target=$name
            if [[ $name != "$binary" ]]; then target="$name.$binary"; fi
            if [[ $# == 0 || ( $1 == "$name" && ${2:-$1} == "$binary" ) ]]; then
                targets+=("$target")
            fi
        done
    done
    (( dotglob )) || shopt -u dotglob
    (( ${#commands[@]} )) || fail "No services found under services/."
    (( ${#targets[@]} )) || fail "Unknown service or command: $*"
    expected=$(printf '%s\n' "${commands[@]}" | sort)
    actual=$(go list -mod=readonly \
        -f '{{if and (eq .Name "main") (or .GoFiles .CgoFiles)}}{{.Dir}}{{end}}' ./... | sort)
    if [[ $actual != "$expected" ]]; then
        printf 'Expected commands under services/<owner>/cmd/<binary>.\nExpected:\n%s\nFound:\n%s\n' "$expected" "$actual" >&2
        exit 2
    fi
}

image_tag() { printf '%s-%s:%s\n' "${IMAGE_PREFIX:-shop}" "$1" "${2:-local}"; }

image_id() {
    docker image inspect --format '{{.Id}}' "$(image_tag "$1")"
}

reset_smoke() {
    local name
    service_targets
    mkdir -p bin/smoke
    for name in "${targets[@]}"; do
        : >"bin/smoke/$name.image"
    done
}

if [[ ${BASH_SOURCE[0]} != "$0" ]]; then return; fi

build_service() {
    mkdir -p bin
    go build -mod=readonly -trimpath -o "bin/$1" "./services/${1%%.*}/cmd/${1#*.}"
}

case $1 in
    check) service_targets; exit ;;
    images|scan) service_targets ;;
    run|migrate)
        [[ ${APP_ENV-local} == local ]] || fail "Local recipes require APP_ENV=local or unset."
        export APP_ENV=local
        service_targets "$2" "${3:-$2}" ;;
    build|image|test) service_targets "$2" "${3:-$2}" ;;
    *) exit 2 ;;
esac

for target in "${targets[@]}"; do
    name=${target%%.*}
    case $1 in
        image|images)
            revision=uncommitted
            if sha=$(git rev-parse --verify HEAD 2>/dev/null); then
                changes=$(git status --porcelain --untracked-files=all)
                if [[ -z $changes ]]; then revision=$sha; fi
            fi
            docker buildx build --load --file build/Dockerfile --build-arg "SERVICE=$name" \
                --build-arg "CMD=${target#*.}" --label "org.opencontainers.image.revision=$revision" \
                --tag "$(image_tag "$target")" . ;;
        scan)
            trivy image --scanners vuln --severity HIGH,CRITICAL --exit-code 1 \
                --image-src docker "$(image_tag "$target")" ;;
        test) go test -count=1 "./services/$name/..." ;;
        build) build_service "$target" ;;
        run|migrate)
            migrations="services/$name/migrations"
            if [[ -d $migrations ]]; then
                port=${DB_PORT:-55432}
                [[ $port =~ ^[0-9]+$ ]] || fail "Expected a numeric DB_PORT."
                if [[ $1 == migrate ]]; then
                    export GOOSE_DRIVER=postgres
                    export GOOSE_DBSTRING="postgres://${name}_migrator:${name}_migrator@127.0.0.1:$port/$name?sslmode=disable"
                    exec goose -dir "$migrations" up
                fi
                export DATABASE_URL="postgres://${name}_app:${name}_app@127.0.0.1:$port/$name?sslmode=disable"
            elif [[ $1 == migrate ]]; then
                fail "No migrations for $name."
            fi
            build_service "$target"
            exec "./bin/$target" ;;
    esac
done
