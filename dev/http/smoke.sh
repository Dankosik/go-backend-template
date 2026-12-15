#!/usr/bin/env bash
set -euo pipefail
docker run --name "$2" --pull never --read-only -d \
    -e APP_ENV=local -e HTTP_ADDR=:8080 -e ADMIN_ADDR=:8081 \
    -p 127.0.0.1::8080 -p 127.0.0.1::8081 "$1"
admin=$(docker port "$2" 8081/tcp)
api=$(docker port "$2" 8080/tcp)
curl -fsS --max-time 2 --retry 10 --retry-delay 1 --retry-all-errors "http://$admin/readyz"
status() {
    curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "http://$api/validate?name=$1"
}
[[ $(status Alice) == 204 ]]
[[ $(status %20) == 400 ]]
echo "Accepted a name and rejected a blank name."
