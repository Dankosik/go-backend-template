#!/usr/bin/env bash
set -euo pipefail
opts=(-e APP_ENV=local)
profile=__PROFILE__
case "$profile" in
    grpc-postgres)
        opts+=(--network "${SMOKE_NETWORK:?}" -e "DATABASE_URL=postgres://__SERVICE___app:__SERVICE___app@db:5432/__SERVICE__?sslmode=disable") ;;
esac
docker run --name "$2" --pull never --read-only -d \
    -e GRPC_ADDR=:9090 -e ADMIN_ADDR=:8081 \
    -p 127.0.0.1::9090 -p 127.0.0.1::8081 "${opts[@]}" "$1"
admin=$(docker port "$2" 8081/tcp)
curl -fsS --max-time 2 --retry 10 --retry-delay 1 --retry-all-errors "http://$admin/readyz"
target=$(docker port "$2" 9090/tcp)
VALIDATION_TARGET="$target" go test -count=1 -tags smoke -run '^TestImageValidation$' ./services/__SERVICE__/internal/grpcserver
