#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
source dev/postgres.sh

mode=${1:?run or check}
shift
[[ $mode == run || $mode == check ]] || fail "Use run or check."
[[ ${APP_ENV-local} == local ]] || fail "Local stacks require APP_ENV=local."
if (( $# == 0 )); then set -- discounts shipping inventory quotes restock; fi
project="local-$(openssl rand -hex 8)"
export SMOKE_NETWORK="${project}_default" DB_PORT=0
nodes=()
owners=()
databases=()
containers=()
stack_db() { docker compose -p "$project" -f dev/compose.yaml "$@"; }

rpc_host() {
    local kind
    require_service_name "$1"
    [[ -f services/$1/service.profile ]] || fail "Missing local peer: $1"
    read -r kind < "services/$1/service.profile"
    case $kind in
        grpc) printf '%s\n' "$1" ;;
        http-grpc) printf '%s-rpc\n' "$1" ;;
        *) fail "Peer $1 has no gRPC listener." ;;
    esac
}

add_owner() {
    local owner=$1 item profile arg
    require_service_name "$owner"
    [[ -d services/$owner ]] || fail "No such service: $owner"
    for item in ${owners[@]+"${owners[@]}"}; do
        if [[ $item == "$owner" ]]; then return; fi
    done
    owners+=("$owner")
    if [[ -d services/$owner/migrations ]]; then databases+=("$owner"); fi
    [[ -f services/$owner/service.profile ]] || fail "Missing services/$owner/service.profile"
    read -r profile < "services/$owner/service.profile"
    while IFS= read -r arg; do
        if [[ $arg == --grpc-client=* ]]; then
            rpc_host "${arg#*=}" >/dev/null
            add_owner "${arg#*=}"
        fi
    done < "services/$owner/service.profile"
    case $profile in
        http-grpc) nodes+=("$owner.$owner-rpc:grpc" "$owner:http") ;;
        http|grpc|worker) nodes+=("$owner:$profile") ;;
        *) fail "Unknown local profile for $owner" ;;
    esac
}
for service in "$@"; do add_owner "$service"; done

cleanup() {
    local node
    for node in ${containers[@]+"${containers[@]}"}; do
        docker stop --time 15 "$node" >/dev/null 2>&1 || true
        docker rm -v "$node" >/dev/null 2>&1 || true
    done
    if (( ${#databases[@]} )); then
        stack_db down -v --remove-orphans
    else
        docker network rm "$SMOKE_NETWORK" >/dev/null
    fi
}
for spec in "${nodes[@]}"; do
    target=${spec%:*}
    bash dev/service.sh image "${target%%.*}" "${target#*.}"
done

if (( ${#databases[@]} )); then
    trap cleanup EXIT
    stack_db up --wait --wait-timeout 60 -d db
    DB_PORT=$(stack_db port db 5432)
    DB_PORT=${DB_PORT##*:}
    provision_databases stack_db
    for service in "${databases[@]}"; do
        just migrate "$service"
        if [[ $service == catalog ]]; then
            stack_db exec -T db psql -v ON_ERROR_STOP=1 -U catalog_migrator -d catalog <dev/postgres/seed-catalog.sql
        fi
    done
else
    docker network create "$SMOKE_NETWORK" >/dev/null
    trap cleanup EXIT
fi
trap 'exit 130' INT
trap 'exit 143' TERM
for spec in "${nodes[@]}"; do
    target=${spec%:*}
    kind=${spec#*:}
    owner=${target%%.*}
    command=${target#*.}
    instance="$project-$target"
    image=$(image_id "$target")
    options=(--network-alias "$command")
    if [[ $target == "$owner" ]]; then
        while IFS= read -r arg; do
            case $arg in
                --grpc-client=*)
                    peer=${arg#*=}
                    key=$(printf %s "$peer" | tr '[:lower:]-' '[:upper:]_')
                    host=$(rpc_host "$peer")
                    options+=(-e "${key}_TARGET=$host:9090") ;;
                http-grpc) options+=(-e "VALIDATION_TARGET=$owner-rpc:9090") ;;
                worker) options+=(-e "POLL_URL=${POLL_URL:-http://127.0.0.1:8081/livez}") ;;
            esac
        done < "services/$owner/service.profile"
    fi
    containers=("$instance" ${containers[@]+"${containers[@]}"})
    start_image "$owner" "$kind" "$image" "$instance" "${options[@]}"
    wait_ready "$instance"
    endpoint=""
    case $kind in
        http) endpoint="http://$(docker port "$instance" 8080/tcp)" ;;
        grpc) endpoint="$(docker port "$instance" 9090/tcp)" ;;
    esac
    printf '%s %s %s admin=http://%s\n' "$target" "$kind" "$endpoint" "$(docker port "$instance" 8081/tcp)"
done
if [[ $mode == check ]]; then
    bash dev/five.sh "$project"
    exit 0
fi
echo "Press Ctrl-C to stop the stack and remove its disposable data."
while true; do
    sleep 2
    for instance in "${containers[@]}"; do
        [[ $(docker inspect --format '{{.State.Running}}' "$instance") == true ]] || fail "$instance stopped"
    done
done
