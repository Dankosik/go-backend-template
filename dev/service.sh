#!/usr/bin/env bash
# Common service path convention. Arguments are positional, never evaluated.
set -euo pipefail
name=$2
if ! [[ "$name" =~ ^[a-z][a-z0-9-]*$ && -f "services/$name/cmd/$name/main.go" ]]; then
    echo "Expected a service name under services/<name>/cmd/<name>." >&2
    exit 2
fi
target="./services/$name/cmd/$name"
case $1 in
    build)
        mkdir -p bin
        go build -mod=readonly -trimpath -o "bin/$name" "$target" ;;
    image)
        # A dirty build may be useful for development but cannot supply release evidence.
        revision=uncommitted
        if git rev-parse --verify HEAD >/dev/null 2>&1 && [[ -z $(git status --porcelain --untracked-files=all) ]]; then
            revision=$(git rev-parse HEAD)
        fi
        docker buildx build --load --file build/Dockerfile --build-arg "SERVICE=$name" \
            --label "org.opencontainers.image.revision=$revision" --tag "shop-$name:local" . ;;
    test) go test -count=1 "./services/$name/..." ;;
    run|migrate)
        # Local profile only; never use deployment credentials in a demo.
        export APP_ENV=local
        port=${DB_PORT:-55432}
        [[ "$port" =~ ^[0-9]+$ ]] || exit 2
        if [[ $1 == migrate ]]; then
            export GOOSE_DRIVER=postgres
            export GOOSE_DBSTRING="postgres://${name}_migrator:${name}_migrator@127.0.0.1:$port/$name?sslmode=disable"
            exec goose -dir "services/$name/migrations" up
        fi
        export DATABASE_URL="postgres://${name}_app:${name}_app@127.0.0.1:$port/$name?sslmode=disable"
        # Hand signals directly to the service, without a go run supervisor.
        mkdir -p bin
        go build -mod=readonly -trimpath -o "bin/$name" "$target"
        exec "./bin/$name" ;;
    *) exit 2 ;;
esac
