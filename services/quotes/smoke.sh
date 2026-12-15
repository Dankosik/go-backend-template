#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
start_peer inventory "$2-peer"
start_ready quotes http "$1" "$2" -e "INVENTORY_TARGET=$2-peer:9090"
url="http://$(docker port "$2" 8080/tcp)/quotes"
expect_json "$url" '{"product_id":"p1","quantity":3}' 200 '.total_minor == 3750'
expect_json "$url" '{"product_id":"p2","quantity":1}' 409 '.code == "shortage"'
docker stop --time 15 "$2-peer" >/dev/null
expect_dependency_error "$url" '{"product_id":"p1","quantity":1}'
