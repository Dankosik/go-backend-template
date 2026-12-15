#!/usr/bin/env bash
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
seed_catalog() {
    compose exec -T db psql -v ON_ERROR_STOP=1 -U catalog_migrator -d catalog <"$1/dev/postgres/seed-catalog.sql"
}
if [[ $mode == matrix ]]; then
    for svc in catalog orders; do
        GOOSE_DRIVER=postgres GOOSE_DBSTRING="postgres://${svc}_migrator:${svc}_migrator@127.0.0.1:$DB_PORT/$svc?sslmode=disable" \
            goose -dir "${BASE_DIR:?}/services/$svc/migrations" up
    done
    seed_catalog "$BASE_DIR"
else
    for svc in catalog orders; do
        just migrate "$svc"
        just migrate "$svc"
    done
    seed_catalog .
fi
if [[ $mode == integration ]]; then
    prior=$(compose exec -T db psql -At -U catalog_app -d catalog -v ON_ERROR_STOP=1 \
        -c "SELECT title, unit_price_minor, currency, published, display_title IS NULL FROM public.products WHERE id='prior'")
    [[ $prior == 'Original|320|RUB|t|t' ]]
    echo "Catalog v1 row preserved through migration 2 and repeat."
    export CATALOG_DATABASE_URL="postgres://catalog_app:catalog_app@127.0.0.1:$DB_PORT/catalog?sslmode=disable"
    export ORDERS_DATABASE_URL="postgres://orders_app:orders_app@127.0.0.1:$DB_PORT/orders?sslmode=disable"
    go test -count=1 -tags integration -race -v ./internal/... ./services/...
    exit 0
fi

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
    curl -fsS --retry 20 --retry-delay 1 --max-time 2 --retry-all-errors "$1/readyz" >/dev/null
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
check_draft() {
    local key="$project-$1" saved="$scratch/$1" status
    local url="$ORDERS_URL/orders"
    local headers=(-H "Idempotency-Key: $key" -H 'Content-Type: application/json')
    status=$(curl -sS --max-time 5 -o "$scratch/draft" -w '%{http_code}' "${headers[@]}" \
        -d '{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}' "$url")
    [[ $status == 201 ]]
    local id
    id=$(jq -er '.id | select(type=="string" and length>0)' "$scratch/draft")
    if [[ ! -e $saved ]]; then
        cp "$scratch/draft" "$saved"
    fi
    cmp "$saved" "$scratch/draft" || { echo "Replay changed for $1" >&2; exit 1; }
    status=$(curl -sS --max-time 5 -o "$scratch/problem" -w '%{http_code}' "${headers[@]}" \
        -H 'X-Buyer-ID: header-buyer' \
        -d '{"product_id":"p1","expected_price_minor":1249,"currency":"RUB"}' "$url?buyer_id=query-buyer")
    [[ $status == 409 ]]
    jq -e '.code=="idempotency_conflict"' "$scratch/problem" >/dev/null
    local rows
    rows=$(compose exec -T db psql -At -U orders_app -d orders -v ON_ERROR_STOP=1 \
        -c "SELECT id, json_build_array(product_id, title, unit_price_minor, currency) FROM public.drafts WHERE buyer_id='demo-buyer' AND request_key='$key'")
    [[ $rows == "$id|"* && $rows != *$'\n'* ]]
    if [[ ! -e $saved.row ]]; then printf '%s\n' "$rows" >"$saved.row"; fi
    [[ $rows == "$(<"$saved.row")" ]]
    echo "Verified $1 draft $id and rejected conflicting reuse"
}
if [[ $mode == matrix ]]; then
    export CATALOG_IMAGE=${OLD_CATALOG:?} ORDERS_IMAGE=${OLD_ORDERS:?}
    start_pair
    check_draft BeforeUpgrade
    for svc in catalog orders; do
        just migrate "$svc"
        just migrate "$svc"
        check_draft BeforeUpgrade
    done
    seed_catalog .
    last_catalog_image=$CATALOG_IMAGE
    last_catalog_id=$(compose ps -q catalog)
    for pair in old-old old-new old-old new-old new-new new-old old-old; do
        CATALOG_IMAGE=$OLD_CATALOG
        ORDERS_IMAGE=$OLD_ORDERS
        if [[ $pair == new-* ]]; then CATALOG_IMAGE=${NEW_CATALOG:?}; fi
        if [[ $pair == *-new ]]; then ORDERS_IMAGE=${NEW_ORDERS:?}; fi
        echo "Pair $pair $CATALOG_IMAGE $ORDERS_IMAGE"
        start_pair
        current_catalog=$(compose ps -q catalog)
        if [[ ${last_catalog_image:-} == "$CATALOG_IMAGE" ]]; then
            [[ "$current_catalog" == "$last_catalog_id" ]]
        fi
        last_catalog_id=$current_catalog
        last_catalog_image=$CATALOG_IMAGE
        check_draft BeforeUpgrade
        if [[ $pair == old-new || -e $scratch/Mixed ]]; then check_draft Mixed; fi
        if [[ $pair == new-new || -e $scratch/Candidate ]]; then check_draft Candidate; fi
        go test -count=1 -v -tags smoke ./tests/smoke
        if [[ ${CHECK_TITLE_UPGRADE:-0} == 1 ]]; then
            export EXPECT_TITLE="Tea"
            if [[ $pair == new-new ]]; then EXPECT_TITLE="Tea 100 g"; fi
        fi
        go test -count=1 -v -tags integration ./tests/contract
    done
    compose stop -t 18 catalog
    for generation in BeforeUpgrade Mixed Candidate; do check_draft "$generation"; done
    exit 0
fi

private_marker="private-$project"
export SMOKE_RESOURCE_ATTRIBUTES="smoke.marker=$private_marker"
export ORDERS_TEST_SHUTDOWN_TIMEOUT=8s
start_pair
for svc in catalog orders; do
    expected=${CATALOG_IMAGE:?}
    if [[ $svc == orders ]]; then expected=${ORDERS_IMAGE:?}; fi
    [[ $(docker inspect --format '{{.Image}}' "$(compose ps -q "$svc")") == "$expected" ]]
done
export EXPECT_TITLE="Tea 100 g"
go test -count=1 -tags integration -v ./tests/contract
orders_sql() {
    compose exec -T db psql -At -U orders_migrator -d orders -v ON_ERROR_STOP=1 -c "$1"
}
refresh_orders_role() {
    compose exec -T db psql -At -U postgres -d orders -v ON_ERROR_STOP=1 \
        -c "ALTER ROLE orders_app IN DATABASE orders $1" \
        -c "SELECT pg_terminate_backend(pid, 2000) FROM pg_stat_activity
            WHERE datname=current_database() AND usename='orders_app'"
}
refresh_orders_role 'SET default_transaction_read_only TO on'
until_second=$((SECONDS+8))
until [[ $(orders_sql "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND usename='orders_app'") -gt 0 ]]; do
    [[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$ORDERS_ADMIN_URL/readyz") == 503 ]]
    (( SECONDS < until_second )) || exit 1
done
[[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$ORDERS_ADMIN_URL/readyz") == 503 ]]
curl -fsS --max-time 3 "$ORDERS_ADMIN_URL/livez"
refresh_orders_role 'RESET default_transaction_read_only'
wait_ready "$ORDERS_ADMIN_URL"
orders_sql 'REVOKE INSERT ON public.drafts FROM orders_app'
[[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$ORDERS_ADMIN_URL/readyz") == 503 ]]
orders_sql 'GRANT INSERT ON public.drafts TO orders_app'
wait_ready "$ORDERS_ADMIN_URL"
orders_sql 'ALTER TABLE public.drafts DROP CONSTRAINT drafts_buyer_id_request_key_key'
[[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$ORDERS_ADMIN_URL/readyz") == 503 ]]
orders_sql 'ALTER TABLE public.drafts ADD UNIQUE (buyer_id, request_key)'
wait_ready "$ORDERS_ADMIN_URL"
[[ $(orders_sql "SELECT count(*) FROM public.drafts WHERE buyer_id='probe'") == 0 ]]
echo "Readiness follows transaction mode, INSERT permission and idempotency constraint."
export SMOKE_KEY="$project"
go test -count=1 -tags smoke -v ./tests/smoke
post() {
    curl --silent --show-error --max-time 20 -o "$scratch/body" -w '%{http_code}' \
        -A "$private_marker" \
        -H "traceparent: 00-$trace_id-0011223344556677-01" \
        -H "Idempotency-Key: $1" -H 'Content-Type: application/json' \
        -d '{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}' "$ORDERS_URL/orders"
}
trace_id=$(openssl rand -hex 16)
catalog_sql() {
    compose exec -T db psql -U catalog_migrator -d catalog -v ON_ERROR_STOP=1 -c "$1"
}
catalog_sql "UPDATE public.products SET display_title=chr(9) WHERE id='p1'"
[[ $(post "$project-blank") == 201 ]]
jq -e '.item.title=="Tea"' "$scratch/body" >/dev/null
catalog_sql "UPDATE public.products SET display_title=repeat('a',65536) WHERE id='p1'"
[[ $(post "$project-large") == 201 ]]
jq -e '.item.title=="Tea"' "$scratch/body" >/dev/null
catalog_sql "UPDATE public.products SET title=repeat('a',65536), display_title=NULL WHERE id='p1'"
[[ $(post "$project-invalid") == 502 ]]
jq -e '.code=="invalid_catalog_reply"' "$scratch/body" >/dev/null
[[ $(orders_sql "SELECT count(*) FROM public.drafts WHERE request_key='$project-invalid'") == 0 ]]
seed_catalog .
[[ $(post "$project-invalid") == 201 ]]
jq -e '.item.title=="Tea 100 g"' "$scratch/body" >/dev/null
echo "Catalog omitted invalid display titles and rejected an oversized required title before insertion."
trace_id=$(openssl rand -hex 16)
live_trace=$trace_id
[[ $(post "$private_marker") == 201 ]]
trace_id=$(openssl rand -hex 16)
[[ $(post "$SMOKE_KEY") == 201 ]]
cp "$scratch/body" "$scratch/saved"
compose stop -t 15 catalog
[[ $(post "$SMOKE_KEY") == 201 ]]
cmp "$scratch/body" "$scratch/saved"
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
wait_lock() {
    local until_second=$((SECONDS+8))
    until [[ $(orders_sql "SELECT count(*) FROM pg_locks WHERE relation='public.drafts'::regclass AND $1") -gt 0 ]]; do
        (( SECONDS < until_second )) || return 1
        sleep .1
    done
}
orders_port() {
    compose exec -T db env LC_ALL=C timeout 2 bash -c 'exec 3<>/dev/tcp/orders/8080'
}
test_shutdown() {
    local scenario=$1 container locker request until_second
    container=$(compose ps -q orders)
    compose exec -T db psql -U orders_migrator -d orders -v ON_ERROR_STOP=1 <"$scratch/lock" &
    locker=$!
    exec 3>"$scratch/lock"
    printf "SET idle_in_transaction_session_timeout='30s'; BEGIN; LOCK public.drafts IN SHARE MODE;\n" >&3
    wait_lock "mode='ShareLock' AND granted"
    post "$project-$scenario" >"$scratch/status" 2>"$scratch/post.err" &
    request=$!
    wait_lock "mode='RowExclusiveLock' AND NOT granted"
    orders_port
    docker kill --signal TERM "$container" >/dev/null
    until_second=$((SECONDS+5))
    while orders_port 2>"$scratch/port.err"; do
        (( SECONDS < until_second )) || return 1
        sleep .1
    done
    grep -Fq 'Connection refused' "$scratch/port.err"
    if [[ $scenario == drain ]]; then
        printf 'COMMIT;\n' >&3
    fi
    until_second=$((SECONDS+12))
    until [[ $(docker inspect --format '{{.State.Status}}' "$container") == exited ]]; do
        (( SECONDS < until_second )) || return 1
        sleep .2
    done
    exec 3>&-
    wait "$locker"
    if [[ $scenario == drain ]]; then
        wait "$request"
        [[ $(cat "$scratch/status") == 201 ]]
        [[ $(docker inspect --format '{{.State.ExitCode}}' "$container") == 0 ]]
        echo "In-flight draft returned 201 after SIGTERM and listener closure."
    else
        if wait "$request"; then return 1; else
            case $? in 52|56) ;; *) cat "$scratch/post.err" >&2; return 1 ;; esac
        fi
        [[ $(cat "$scratch/status") == 000 ]]
        [[ $(docker inspect --format '{{.State.ExitCode}}' "$container") == 1 ]]
        compose logs --no-log-prefix orders >"$scratch/orders.log"
        grep -Fq 'forced shutdown' "$scratch/orders.log"
        echo "Holding the INSERT past grace forced shutdown and exit 1."
    fi
}
mkfifo "$scratch/lock"
test_shutdown drain
start_pair
test_shutdown forced
compose stop -t 18 catalog
[[ $(docker inspect --format '{{.State.ExitCode}}' "$(compose ps -a -q catalog)") == 0 ]]
compose logs --no-log-prefix collector >"$scratch/collector.log"
for metric in http.server.request.duration rpc.client.call.duration rpc.server.call.duration; do
    grep -Fq "Name: $metric" "$scratch/collector.log"
done
for svc in catalog orders; do
    awk -v service="$svc" '
        /service.name: Str\(/ { selected = index($0, "service.name: Str(" service ")") }
        selected && /Name: pgxpool\.max_connections$/ { max_seen = 1 }
        selected && /Name: pgxpool\.canceled_acquires$/ { canceled_seen = 1 }
        END { exit !(max_seen && canceled_seen) }
    ' "$scratch/collector.log" || { echo "Missing pool metrics for $svc" >&2; exit 1; }
done
[[ $(grep -c "Trace ID .*: $live_trace" "$scratch/collector.log") == 3 ]]
compose logs --no-log-prefix catalog orders >"$scratch/services.log"
if grep -Fq "$private_marker" "$scratch/collector.log" "$scratch/services.log"; then
    echo "Private marker leaked to telemetry or service logs" >&2
    exit 1
fi
echo "Collector received three spans for $live_trace, duration histograms and both services' pool metrics."
echo "Replay, outage recovery and SIGTERM verified."
mkdir -p bin/smoke
printf '%s\n' "$CATALOG_IMAGE" >bin/smoke/catalog.image
printf '%s\n' "$ORDERS_IMAGE" >bin/smoke/orders.image
