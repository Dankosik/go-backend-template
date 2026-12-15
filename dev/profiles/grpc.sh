#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
start_ready __SERVICE__ grpc "$1" "$2"
target=$(docker port "$2" 9090/tcp)
VALIDATION_TARGET="$target" go test -count=1 -tags smoke -run '^TestImageValidation$' ./services/__SERVICE__/internal/grpcserver
