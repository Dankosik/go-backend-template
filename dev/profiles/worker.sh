#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
expect_startup_failure __SERVICE__ "$1" "$2" "POLL_URL requires a trusted HTTP or HTTPS target" -e POLL_URL=invalid
start_ready __SERVICE__ worker "$1" "$2" -e POLL_URL=http://127.0.0.1:8081/livez
wait_event "$2" "worker job completed"
