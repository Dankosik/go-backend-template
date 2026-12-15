#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
profile=__PROFILE__
if [[ $profile == http-grpc ]]; then
    start_peer __SERVICE__.__SERVICE__-rpc "$2-peer"
    start_ready __SERVICE__ http "$1" "$2" -e "VALIDATION_TARGET=$2-peer:9090"
else
    start_ready __SERVICE__ http "$1" "$2"
fi
url="http://$(docker port "$2" 8080/tcp)/validate"
[[ $(http_status "$url?name=Alice") == 204 ]]
[[ $(http_status "$url?name=%20") == 400 ]]
[[ $(http_status "$url?name=%FF") == 400 ]]
[[ $(http_status -H 'Content-Type: application/json' -d '{"name":"Alice"}' "$url") == 204 ]]
[[ $(http_status -H 'Content-Type: application/json' -d '{"name":"Alice","other":1}' "$url") == 400 ]]
if [[ -d services/__SERVICE__/migrations ]]; then
    [[ $(http_status "$url?name=Blocked") == 400 ]]
fi
if [[ $profile == http-grpc ]]; then
    docker stop --time 15 "$2-peer" >/dev/null
    [[ $(http_status "$url?name=Alice") == 503 ]]
fi
