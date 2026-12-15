#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
expect_startup_failure restock "$1" "$2" "INVENTORY_TARGET needs a host" -e INVENTORY_TARGET=:9090
start_peer inventory "$2-peer"
start_ready restock worker "$1" "$2" -e "INVENTORY_TARGET=$2-peer:9090"
wait_event "$2" "restock required"
