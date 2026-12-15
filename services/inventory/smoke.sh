#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
start_ready inventory grpc "$1" "$2"
target=$(docker port "$2" 9090/tcp)
INVENTORY_TARGET="$target" go test -count=1 -tags smoke -run '^TestInventoryImage$' ./services/inventory/internal/grpcserver
