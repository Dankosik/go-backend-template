#!/usr/bin/env bash
set -euo pipefail
source dev/service.sh

start_image() {
    local owner=$1 kind=$2 image=$3 container=$4
    shift 4
    local options=(-e APP_ENV=local -e ADMIN_ADDR=:8081 -p 127.0.0.1::8081)
    if [[ -n ${SMOKE_NETWORK:-} ]]; then options+=(--network "$SMOKE_NETWORK"); fi
    if [[ -d services/$owner/migrations ]]; then
        : "${SMOKE_NETWORK:?Database services need a disposable network}"
        options+=(-e "DATABASE_URL=postgres://${owner}_app:${owner}_app@db:5432/$owner?sslmode=disable")
    fi
    case $kind in
        http) options+=(-e HTTP_ADDR=:8080 -p 127.0.0.1::8080) ;;
        grpc) options+=(-e GRPC_ADDR=:9090 -p 127.0.0.1::9090) ;;
        worker) ;;
        *) fail "Unknown listener type: $kind" ;;
    esac
    docker run --pull never --name "$container" --read-only -d "${options[@]}" "$@" "$image" >/dev/null
}

wait_ready() {
    local admin
    admin=$(docker port "$1" 8081/tcp)
    curl -fsS --max-time 2 --retry 10 --retry-delay 1 --retry-all-errors "http://$admin/readyz"
}

start_ready() {
    start_image "$@"
    wait_ready "$4"
}

start_peer() {
    local image
    image=$(image_id "$1")
    peer_id=$2
    trap 'docker rm -fv "$peer_id" >/dev/null 2>&1 || true' EXIT
    start_image "${1%%.*}" grpc "$image" "$2"
    wait_ready "$2"
}

http_status() {
    curl -sS --max-time 4 -o /dev/null -w '%{http_code}' "$@"
}

expect_json() {
    local code body
    body=$(mktemp)
    code=$(curl -sS --max-time 4 -o "$body" -w '%{http_code}' -H 'Content-Type: application/json' -d "$2" "$1") || code=000
    if [[ " $3 " != *" $code "* ]] || ! jq -e --argjson status "$code" "$4" "$body" >/dev/null; then
        echo "Unexpected response at $1 (status $code, expected $3)" >&2
        rm -f "$body"
        return 1
    fi
    rm -f "$body"
}

expect_dependency_error() {
    expect_json "$1" "$2" '503 504' ".status == \$status and ((\$status == 503 and .code == \"unavailable\") or (\$status == 504 and .code == \"deadline_exceeded\"))"
}

wait_event() {
    local i logs
    for ((i=0; i<12; i++)); do
        logs=$(docker logs "$1" 2>&1)
        if [[ $logs == *"\"msg\":\"$2\""* ]]; then return 0; fi
        sleep 1
    done
    echo "Missing event $2" >&2
    return 1
}

expect_startup_failure() (
    local owner=$1 image=$2 id="$3-invalid" event=$4 i
    shift 4
    trap 'docker rm -fv "$id" >/dev/null 2>&1 || true' EXIT
    start_image "$owner" worker "$image" "$id" "$@"
    for ((i=0; i<10; i++)); do
        [[ $(docker inspect --format '{{.State.Running}}' "$id") == true ]] || break
        sleep 1
    done
    [[ $(docker inspect --format '{{.State.Status}} {{.State.ExitCode}}' "$id") == "exited 1" ]]
    [[ $(docker logs "$id" 2>&1) == *"\"msg\":\"$event\""* ]] || fail "Expected startup error: $event"
)
