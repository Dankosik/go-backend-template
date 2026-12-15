#!/usr/bin/env bash
set -euo pipefail
opts=(-e APP_ENV=local)
profile=__PROFILE__
case "$profile" in
    http-postgres)
        opts+=(--network "${SMOKE_NETWORK:?}" -e "DATABASE_URL=postgres://__SERVICE___app:__SERVICE___app@db:5432/__SERVICE__?sslmode=disable") ;;
    http-grpc)
        peer="$2-rpc"
        rpc_image=$(bash dev/service.sh image-id __SERVICE__ __SERVICE__-rpc)
        trap 'docker rm -fv "$peer" >/dev/null 2>&1 || true' EXIT
        docker run --pull never --name "$peer" --read-only -d --network "${SMOKE_NETWORK:?}" \
            -e APP_ENV=local -e GRPC_ADDR=:9090 -e ADMIN_ADDR=:8081 -p 127.0.0.1::8081 "$rpc_image"
        curl -fsS --max-time 2 --retry 10 --retry-delay 1 --retry-all-errors "http://$(docker port "$peer" 8081/tcp)/readyz"
        opts+=(--network "$SMOKE_NETWORK" -e "VALIDATION_TARGET=$peer:9090") ;;
esac
docker run --name "$2" --pull never --read-only -d \
    -e HTTP_ADDR=:8080 -e ADMIN_ADDR=:8081 \
    -p 127.0.0.1::8080 -p 127.0.0.1::8081 "${opts[@]}" "$1"
admin=$(docker port "$2" 8081/tcp)
api=$(docker port "$2" 8080/tcp)
curl -fsS --max-time 2 --retry 10 --retry-delay 1 --retry-all-errors "http://$admin/readyz"
status() {
    curl -sS --max-time 4 -o /dev/null -w '%{http_code}' "$@"
}
[[ $(status "http://$api/validate?name=Alice") == 204 ]]
[[ $(status "http://$api/validate?name=%20") == 400 ]]
[[ $(status "http://$api/validate?name=%FF") == 400 ]]
[[ $(status -H 'Content-Type: application/json' -d '{"name":"Alice"}' "http://$api/validate") == 204 ]]
[[ $(status -H 'Content-Type: application/json' -d '{"name":"Alice","other":1}' "http://$api/validate") == 400 ]]
case "$profile" in
    http-postgres) [[ $(status "http://$api/validate?name=Blocked") == 400 ]] ;;
    http-grpc)
        docker stop --time 15 "$peer" >/dev/null
        [[ $(status "http://$api/validate?name=Alice") == 503 ]] ;;
esac
