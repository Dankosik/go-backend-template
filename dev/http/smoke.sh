#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
start_ready __SERVICE__ http "$1" "$2"
api=$(docker port "$2" 8080/tcp)
[[ $(http_status "http://$api/validate?name=Alice") == 204 ]]
[[ $(http_status "http://$api/validate?name=%20") == 400 ]]
echo "Accepted a name and rejected a blank name."
