#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
start_ready shipping http "$1" "$2"
url="http://$(docker port "$2" 8080/tcp)/shipping"
expect_json "$url" '{"grams":1001,"zone":"remote"}' 200 '.fee_minor == 725'
expect_json "$url" '{"grams":30001,"zone":"local"}' 400 '.code == "invalid_request"'
