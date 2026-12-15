#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh
name=${2:?service name required}
select_local_service "$name" "${3:-$name}"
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
[[ $1 == run ]] || exit 2
run_service "${targets[0]}"
