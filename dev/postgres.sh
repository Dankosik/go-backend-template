#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh

database_targets() {
    local dir name
    databases=()
    for dir in services/*/migrations; do
        [[ -d $dir ]] || continue
        name=${dir%/migrations}
        name=${name##*/}
        require_service_name "$name"
        case $name in
            postgres|template0|template1) fail "Reserved database name: $name" ;;
        esac
        (( ${#name} <= 54 )) || fail "PostgreSQL role name too long for $name"
        databases+=("$name")
    done
}

provision_databases() {
    local name
    for name in "${databases[@]}"; do
        "$@" exec -T db psql -X -v ON_ERROR_STOP=1 -U postgres -d postgres \
            -v db="$name" -v migrator="${name}_migrator" -v app="${name}_app" \
            <dev/postgres/provision.sql
    done
}

database_targets
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    provision_databases docker compose -f dev/compose.yaml
fi
