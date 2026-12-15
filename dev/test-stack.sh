#!/usr/bin/env bash
# An isolated, disposable stack. Never reuse developer ports, volumes or names.
set -euo pipefail
mode=${1:?integration or smoke}
case $mode in integration|smoke|matrix) ;; *) exit 2 ;; esac
project="gbt-$(openssl rand -hex 8)"
scratch=$(mktemp -d)
export CERTS_DIR="$scratch" DB_PORT=0 OTEL_PORT=0
compose() {
    docker compose -p "$project" -f dev/compose.yaml -f dev/test.yaml "$@"
}
cleanup() {
    status=$?
    if (( status != 0 )); then compose logs --tail 30 >&2 || true; fi
    compose --profile telemetry down -v --remove-orphans || status=1
    rm -rf "$scratch"
    exit "$status"
}
trap cleanup EXIT
compose up --wait --wait-timeout 60 -d db
DB_PORT=$(compose port db 5432)
DB_PORT=${DB_PORT##*:}
export DB_PORT
if [[ $mode == integration ]]; then
    GOOSE_DRIVER=postgres GOOSE_DBSTRING="postgres://catalog_migrator:catalog_migrator@127.0.0.1:$DB_PORT/catalog?sslmode=disable" \
        goose -dir services/catalog/migrations up-to 1
    compose exec -T db psql -v ON_ERROR_STOP=1 -U catalog_migrator -d catalog \
        -c "INSERT INTO public.products VALUES ('prior','Original',320,'RUB',true)"
fi
for svc in catalog orders; do
    just migrate "$svc"
    just migrate "$svc"
done
compose exec -T db psql -U catalog_migrator -d catalog <dev/postgres/seed-catalog.sql
if [[ $mode == integration ]]; then
    prior=$(compose exec -T db psql -At -U catalog_app -d catalog -v ON_ERROR_STOP=1 \
        -c "SELECT title, unit_price_minor, currency, published, display_title IS NULL FROM public.products WHERE id='prior'")
    [[ $prior == 'Original|320|RUB|t|t' ]]
    echo "Catalog v1 row preserved through migration 2 and repeat."
    export CATALOG_DATABASE_URL="postgres://catalog_app:catalog_app@127.0.0.1:$DB_PORT/catalog?sslmode=disable"
    export ORDERS_DATABASE_URL="postgres://orders_app:orders_app@127.0.0.1:$DB_PORT/orders?sslmode=disable"
    go test -count=1 -tags integration -race -v ./services/...
    exit 0
fi

# The parent directory stays private. Each container sees only its own leaf.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
    -subj /CN=disposable-test-ca -keyout "$scratch/ca.key" -out "$scratch/ca.pem"
for svc in catalog orders; do
    leaf="$scratch/$svc"
    mkdir -m 755 "$leaf"
    cp "$scratch/ca.pem" "$leaf/"
    openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes \
        -subj "/CN=$svc" -keyout "$leaf/key.pem" -out "$scratch/request.csr"
    if [[ $svc == catalog ]]; then
        printf 'subjectAltName=DNS:catalog,DNS:localhost,IP:127.0.0.1\nextendedKeyUsage=serverAuth\n'
    else
        printf 'extendedKeyUsage=clientAuth\n'
    fi > "$scratch/leaf.conf"
    openssl x509 -req -in "$scratch/request.csr" -CA "$scratch/ca.pem" -CAkey "$scratch/ca.key" \
        -CAcreateserial -days 1 -extfile "$scratch/leaf.conf" -out "$leaf/cert.pem"
    chmod 644 "$leaf"/*.pem
done
export TLS_CA_FILE="$scratch/ca.pem" TLS_CERT_FILE="$scratch/orders/cert.pem" TLS_KEY_FILE="$scratch/orders/key.pem"
compose up -d collector

wait_ready() {
    curl -fsS --retry 20 --retry-delay 1 --max-time 2 --retry-connrefused "$1/readyz" >/dev/null
}
start_pair() {
    compose up -d catalog orders
    CATALOG_TARGET=$(compose port catalog 9090)
    CATALOG_ADMIN_URL="http://$(compose port catalog 8081)"
    ORDERS_URL="http://$(compose port orders 8080)"
    ORDERS_ADMIN_URL="http://$(compose port orders 8082)"
    export CATALOG_TARGET CATALOG_ADMIN_URL ORDERS_URL ORDERS_ADMIN_URL
    wait_ready "$CATALOG_ADMIN_URL"
    wait_ready "$ORDERS_ADMIN_URL"
}
if [[ $mode == matrix ]]; then
    # Previous, candidate and rollback all share the same upgraded database.
    export SMOKE_KEY="$project" CATALOG_IMAGE ORDERS_IMAGE
    for pair in old-old old-new old-old new-old new-new new-old old-old; do
        CATALOG_IMAGE=${OLD_CATALOG:?set OLD_CATALOG}
        ORDERS_IMAGE=${OLD_ORDERS:?set OLD_ORDERS}
        if [[ $pair == new-* ]]; then CATALOG_IMAGE=${NEW_CATALOG:-shop-catalog:local}; fi
        if [[ $pair == *-new ]]; then ORDERS_IMAGE=${NEW_ORDERS:-shop-orders:local}; fi
        echo "Pair $pair $CATALOG_IMAGE $ORDERS_IMAGE"
        start_pair
        current_catalog=$(compose ps -q catalog)
        if [[ ${last_catalog_image:-} == "$CATALOG_IMAGE" ]]; then
            [[ "$current_catalog" == "$last_catalog_id" ]]
        fi
        last_catalog_id=$current_catalog
        last_catalog_image=$CATALOG_IMAGE
        go test -count=1 -v -tags smoke ./tests/smoke | tee "$scratch/receipt"
        id=$(sed -n 's/^SMOKE_ID=//p' "$scratch/receipt")
        [[ -n $id && ${first_id:-$id} == "$id" ]]
        first_id=$id
        snapshot=$(sed -n 's/^SMOKE_SNAPSHOT=//p' "$scratch/receipt")
        [[ -n $snapshot && ${first_response:-$snapshot} == "$snapshot" ]]
        first_response=$snapshot
        persisted=$(compose exec -T db psql -At -U orders_app -d orders -v ON_ERROR_STOP=1 \
            -c "SELECT id, product_id, title, unit_price_minor, currency FROM public.drafts WHERE buyer_id='demo-buyer' AND request_key='$project'")
        [[ $persisted == "$id|"* && ${first_snapshot:-$persisted} == "$persisted" ]]
        first_snapshot=$persisted
        # A draft created by candidate Orders must also replay on rollback.
        if [[ $pair == new-new || -s "$scratch/candidate" ]]; then
            SMOKE_KEY="$project-upgrade" go test -count=1 -v -tags smoke ./tests/smoke | tee "$scratch/after"
            replay_id=$(sed -n 's/^SMOKE_ID=//p' "$scratch/after")
            [[ -n $replay_id && $replay_id != "$id" ]]
            if [[ ! -s "$scratch/candidate" ]]; then
                grep '^SMOKE_' "$scratch/after" > "$scratch/candidate"
            fi
            grep '^SMOKE_' "$scratch/after" | cmp "$scratch/candidate" -
        fi
        if [[ ${CHECK_TITLE_UPGRADE:-0} == 1 ]]; then
            export EXPECT_TITLE="Чай"
            if [[ $pair == new-new ]]; then EXPECT_TITLE="Чай 100 г"; fi
        fi
        # A fresh key forces a live call even after a saved result is available.
        go test -count=1 -v -tags integration ./tests/contract
    done
    exit 0
fi

start_pair
export EXPECT_TITLE="Чай 100 г"
go test -count=1 -tags integration -v ./tests/contract
orders_sql() {
    compose exec -T db psql -At -U orders_migrator -d orders -v ON_ERROR_STOP=1 -c "$1"
}
orders_sql 'REVOKE INSERT ON public.drafts FROM orders_app'
[[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$ORDERS_ADMIN_URL/readyz") == 503 ]]
orders_sql 'GRANT INSERT ON public.drafts TO orders_app'
wait_ready "$ORDERS_ADMIN_URL"
orders_sql 'ALTER TABLE public.drafts DROP CONSTRAINT drafts_buyer_id_request_key_key'
[[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$ORDERS_ADMIN_URL/readyz") == 503 ]]
orders_sql 'ALTER TABLE public.drafts ADD UNIQUE (buyer_id, request_key)'
wait_ready "$ORDERS_ADMIN_URL"
[[ $(orders_sql "SELECT count(*) FROM public.drafts WHERE buyer_id='probe'") == 0 ]]
echo "Readiness follows INSERT permission and idempotency constraint."
export SMOKE_KEY="$project"
go test -count=1 -tags smoke -v ./tests/smoke
post() {
    curl --silent --show-error --max-time 20 -o "$scratch/body" -w '%{http_code}' \
        -H "traceparent: 00-$trace_id-0011223344556677-01" \
        -H "Idempotency-Key: $1" -H 'Content-Type: application/json' \
        -d '{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}' "$ORDERS_URL/orders"
}
trace_id=$(openssl rand -hex 16)
live_trace=$trace_id
[[ $(post "$project-trace") == 201 ]]
trace_id=$(openssl rand -hex 16)
[[ $(post "$SMOKE_KEY") == 201 ]]
cp "$scratch/body" "$scratch/saved"
compose stop -t 15 catalog
[[ $(post "$SMOKE_KEY") == 201 ]]
cmp "$scratch/body" "$scratch/saved"
# An immediately unavailable peer and a DNS/connect deadline have distinct
# public results. A different status or mismatched code must still fail.
case $(post "$project-new") in
    503) jq -e '.code == "catalog_unavailable"' "$scratch/body" ;;
    504) jq -e '.code == "deadline_exceeded"' "$scratch/body" ;;
    *) echo "Unexpected response while Catalog was down" >&2; exit 1 ;;
esac
curl -fsS "$ORDERS_ADMIN_URL/readyz"
compose start catalog
CATALOG_ADMIN_URL="http://$(compose port catalog 8081)"
wait_ready "$CATALOG_ADMIN_URL"
compose stop db
for admin in "$CATALOG_ADMIN_URL" "$ORDERS_ADMIN_URL"; do
    [[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$admin/readyz") == 503 ]]
    curl -fsS "$admin/livez"
done
compose start db
wait_ready "$CATALOG_ADMIN_URL"
wait_ready "$ORDERS_ADMIN_URL"
[[ $(post "$SMOKE_KEY") == 201 ]]
cmp "$scratch/body" "$scratch/saved"
# Hold a real INSERT until after SIGTERM. Release the transaction only when
# the server has stopped accepting new requests.
mkfifo "$scratch/lock"
compose exec -T db psql -U orders_migrator -d orders -v ON_ERROR_STOP=1 <"$scratch/lock" &
locker=$!
exec 3>"$scratch/lock"
printf 'BEGIN; LOCK public.drafts IN SHARE MODE;\n' >&3
wait_lock() {
    local until_second=$((SECONDS+8))
    until [[ $(orders_sql "SELECT count(*) FROM pg_locks WHERE relation='public.drafts'::regclass AND $1") -gt 0 ]]; do
        (( SECONDS < until_second )) || return 1
        sleep .1
    done
}
wait_lock "mode='ShareLock' AND granted"
post "$project-drain" >"$scratch/status" &
request=$!
wait_lock "mode='RowExclusiveLock' AND NOT granted"
docker kill --signal TERM "$(compose ps -q orders)" >/dev/null
until_second=$((SECONDS+5))
while curl -fs --max-time 1 "$ORDERS_ADMIN_URL/readyz" >/dev/null; do
    (( SECONDS < until_second )) || exit 1
    sleep .1
done
printf 'COMMIT;\n' >&3
exec 3>&-
wait "$locker"
wait "$request"
[[ $(cat "$scratch/status") == 201 ]]
echo "In-flight draft returned 201 after SIGTERM."
compose stop -t 18 orders catalog
compose logs --no-log-prefix collector >"$scratch/collector.log"
for metric in http.server.request.duration rpc.client.call.duration rpc.server.call.duration; do
    grep -Fq "Name: $metric" "$scratch/collector.log"
done
for svc in catalog orders; do
    grep -Fq "service.name: Str($svc)" "$scratch/collector.log"
done
[[ $(grep -c "Trace ID .*: $live_trace" "$scratch/collector.log") == 3 ]]
echo "Collector received all three spans for $live_trace and duration histograms."
for svc in catalog orders; do
    [[ $(docker inspect --format '{{.State.ExitCode}}' "$(compose ps -a -q "$svc")") == 0 ]]
done
echo "Replay, outage recovery and SIGTERM verified."
