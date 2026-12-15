#!/usr/bin/env bash
set -euo pipefail
key="demo-$(openssl rand -hex 12)"
order() {
    curl --silent --show-error --fail-with-body --max-time 5 \
        -H "Idempotency-Key: $key" -H 'Content-Type: application/json' \
        -d '{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}' \
        "${ORDERS_URL:-http://127.0.0.1:8080}/orders"
}
first=$(order)
second=$(order)
id=$(jq -er '.id | select(length>0)' <<<"$first")
[[ $id == "$(jq -er '.id' <<<"$second")" && "$first" == "$second" ]]
printf '%s\nReplay confirmed: %s\n' "$first" "$id"
