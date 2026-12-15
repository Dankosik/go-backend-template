#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
start_ready discounts http "$1" "$2"
url="http://$(docker port "$2" 8080/tcp)/discounts"
expect_json "$url" '{"subtotal_minor":50000}' 200 '.discount_minor == 2500'
expect_json "$url" '{"subtotal_minor":-1}' 400 '.code == "invalid_request"'
