#!/usr/bin/env bash
set -euo pipefail
source dev/image-test.sh
project=${1:?disposable stack required}
discounts="http://$(docker port "$project-discounts" 8080/tcp)/discounts"
shipping="http://$(docker port "$project-shipping" 8080/tcp)/shipping"
quotes="http://$(docker port "$project-quotes" 8080/tcp)/quotes"
inventory=$(docker port "$project-inventory" 9090/tcp)
expect_json "$discounts" '{"subtotal_minor":100000}' 200 '.discount_minor == 10000'
expect_json "$discounts" '{"subtotal_minor":0}' 400 '.code == "invalid_request"'
expect_json "$shipping" '{"grams":2001,"zone":"remote"}' 200 '.fee_minor == 800'
expect_json "$shipping" '{"grams":2001,"zone":"unknown"}' 400 '.code == "invalid_request"'
INVENTORY_TARGET="$inventory" go test -count=1 -tags smoke -run '^TestInventoryImage$' ./services/inventory/internal/grpcserver
expect_json "$quotes" '{"product_id":"p1","quantity":7}' 200 '.total_minor == 8750'
expect_json "$quotes" '{"product_id":"p1","quantity":8}' 409 '.code == "shortage"'
wait_event "$project-restock" "restock required"
docker stop --time 15 "$project-inventory" >/dev/null
expect_dependency_error "$quotes" '{"product_id":"p1","quantity":1}'
admin="http://$(docker port "$project-restock" 8081/tcp)"
for ((i=0;i<12;i++)); do
    [[ $(http_status "$admin/readyz") == 503 ]] && break
    sleep 1
done
[[ $(http_status "$admin/readyz") == 503 ]]
[[ $(http_status "$admin/livez") == 200 ]]
docker start "$project-inventory" >/dev/null
wait_ready "$project-inventory"
wait_ready "$project-restock"
expect_json "$quotes" '{"product_id":"p1","quantity":1}' 200 '.total_minor == 1250'
echo "All five operations, dependency failure and recovery passed."
