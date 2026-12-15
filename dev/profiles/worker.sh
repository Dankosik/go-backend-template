#!/usr/bin/env bash
set -euo pipefail
invalid="$2-invalid"
trap 'docker rm -fv "$invalid" >/dev/null 2>&1 || true' EXIT
docker run --name "$invalid" -d --pull never --read-only -e APP_ENV=local -e POLL_URL=invalid "$1"
for ((i=0; i<10; i++)); do
    [[ $(docker inspect --format '{{.State.Running}}' "$invalid") == true ]] || break
    sleep 1
done
[[ $(docker inspect --format '{{.State.Status}} {{.State.ExitCode}}' "$invalid") == "exited 1" ]]
docker run --name "$2" --pull never --read-only -d -e APP_ENV=local -e ADMIN_ADDR=:8081 \
    -e POLL_URL=http://127.0.0.1:8081/livez -p 127.0.0.1::8081 "$1"
admin=$(docker port "$2" 8081/tcp)
curl -fsS --max-time 2 --retry 10 --retry-delay 1 --retry-all-errors "http://$admin/readyz"
for ((i=0; i<10; i++)); do
    logs=$(docker logs "$2" 2>&1)
    if [[ $logs == *'"msg":"poll succeeded"'* ]]; then exit 0; fi
    sleep 1
done
echo "No completed poll" >&2
exit 1
