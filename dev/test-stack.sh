#!/usr/bin/env bash
set -euo pipefail
mode=${1:?integration, smoke, runtime, matrix or rehearse}
case $mode in integration|smoke|runtime|matrix|rehearse) ;; *) exit 2 ;; esac
project="gbt-$(openssl rand -hex 8)"
scratch=$(mktemp -d)
export CERTS_DIR="$scratch" SMOKE_STATE="$scratch" SMOKE_PROJECT="$project" DB_PORT=0 OTEL_PORT=0
SMOKE_USER="$(id -u):$(id -g)"
export SMOKE_USER
mkdir "$scratch/otlp"
compose() {
    docker compose -p "$project" -f dev/compose.yaml -f dev/test.yaml "$@"
}
cleanup() {
    status=$?
    if [[ -n ${overlap_id:-} ]]; then docker rm -fv "$overlap_id" >/dev/null || status=1; fi
    if (( status != 0 )); then compose logs --tail 30 >&2 || true; fi
    compose --profile telemetry down -v --remove-orphans || status=1
    rm -rf "$scratch"
    exit "$status"
}
overlap_id=
trap cleanup EXIT
source dev/postgres.sh
plan=
candidate=.
if [[ $mode == rehearse ]]; then
    plan=${2:?release plan}
    candidate=${3:?candidate migrations}
    databases=(catalog orders)
    mode=matrix
fi
refresh_db_port() {
    DB_PORT=$(compose port db 5432)
    DB_PORT=${DB_PORT##*:}
}
compose up --wait --wait-timeout 60 -d db
refresh_db_port
provision_databases compose
verify_database() {
    local name=$1
    local check="services/$name/verify.sql"
    local grants
    grants=$(compose exec -T db psql -XAt -v ON_ERROR_STOP=1 -U "${name}_app" -d "$name" -c "
        SELECT NOT has_schema_privilege('public', 'CREATE')
           AND NOT has_database_privilege(current_database(), 'CREATE')
           AND NOT EXISTS (SELECT FROM pg_database WHERE datallowconn AND datname <> current_database()
                           AND has_database_privilege(datname, 'CONNECT'))")
    [[ $grants == t ]] || fail "Excess application privileges for $name"
    case $name in catalog|orders) return ;; esac
    [[ -s $check ]] || fail "Missing application role check: $check"
    compose exec -T db psql -X -v ON_ERROR_STOP=1 -U "${name}_app" -d "$name" -1 -f - <"$check"
}
migrate_database() {
    local svc=$1 dir=$2 stage=$3 expected actual
    GOOSE_DRIVER=postgres GOOSE_DBSTRING="postgres://${svc}_migrator:${svc}_migrator@127.0.0.1:$DB_PORT/$svc?sslmode=disable" \
        goose -dir "$dir/services/$svc/migrations" up
    if [[ -n $plan ]]; then
        expected=$(jq -er --arg stage "$stage" --arg svc "$svc" '.[$stage][$svc].schema' "$plan")
        actual=$(compose exec -T db psql -XAt -v ON_ERROR_STOP=1 -U "${svc}_migrator" -d "$svc" \
            -c 'SELECT version_id FROM goose_db_version WHERE is_applied ORDER BY id DESC LIMIT 1')
        [[ $expected == "$actual" ]] || fail "Wrong $stage schema for $svc: $actual"
    fi
}
upgrade_database() {
    migrate_database "$1" "$candidate" new
    migrate_database "$1" "$candidate" new
    verify_database "$1"
}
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
    for svc in "${databases[@]}"; do
        [[ -d ${BASE_DIR:?}/services/$svc/migrations ]] || continue
        migrate_database "$svc" "$BASE_DIR" old
    done
    seed_catalog "$BASE_DIR"
else
    for svc in "${databases[@]}"; do
        upgrade_database "$svc"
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
    compose "$@" up -d catalog orders
    [[ $(docker inspect --format '{{.Image}}' "$(compose ps -q catalog)") == "$CATALOG_IMAGE" ]]
    [[ $(docker inspect --format '{{.Image}}' "$(compose ps -q orders)") == "$ORDERS_IMAGE" ]]
    CATALOG_TARGET=$(compose port catalog 9090)
    CATALOG_ADMIN_URL="http://$(compose port catalog 8081)"
    ORDERS_URL="http://$(compose port orders 8080)"
    ORDERS_ADMIN_URL="http://$(compose port orders 8082)"
    export CATALOG_TARGET CATALOG_ADMIN_URL ORDERS_URL ORDERS_ADMIN_URL
    wait_ready "$CATALOG_ADMIN_URL"
    wait_ready "$ORDERS_ADMIN_URL"
}
run_smoke() {
    SMOKE_PHASE="$1" go test -count=1 -tags smoke -v ./tests/smoke
}
if [[ $mode == matrix ]]; then
    export CATALOG_IMAGE=${OLD_CATALOG:?} ORDERS_IMAGE=${OLD_ORDERS:?}
    start_pair
    export MATRIX_DRAFTS=BeforeUpgrade
    MATRIX_NEW_DRAFT=BeforeUpgrade run_smoke drafts
    for svc in "${databases[@]}"; do
        upgrade_database "$svc"
        MATRIX_NEW_DRAFT="" run_smoke drafts
    done
    seed_catalog "$candidate"
    old_id=$(compose ps -q orders)
    overlap_id=$(ORDERS_IMAGE="$NEW_ORDERS" compose run --no-deps --service-ports -d orders)
    [[ $overlap_id != "$old_id" && $(docker inspect --format '{{.Image}}' "$overlap_id") == "$NEW_ORDERS" ]]
    wait_ready "http://$(docker port "$overlap_id" 8082/tcp)"
    NEXT_ORDERS_URL="http://$(docker port "$overlap_id" 8080/tcp)" run_smoke overlap
    docker stop --time 18 "$overlap_id" >/dev/null
    [[ $(docker inspect --format '{{.State.ExitCode}}' "$overlap_id") == 0 ]]
    docker rm -v "$overlap_id" >/dev/null
    overlap_id=
    [[ $(compose ps -q orders) == "$old_id" ]]
    MATRIX_DRAFTS+=" Overlap"
    MATRIX_NEW_DRAFT="" run_smoke drafts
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
        new_draft=
        if [[ $pair == old-new ]]; then new_draft=Mixed; fi
        if [[ $pair == new-new ]]; then new_draft=Candidate; fi
        if [[ -n $new_draft ]]; then MATRIX_DRAFTS+=" $new_draft"; fi
        MATRIX_NEW_DRAFT="$new_draft" run_smoke pair
        if [[ ${CHECK_TITLE_UPGRADE:-0} == 1 ]]; then
            export EXPECT_TITLE="Tea"
            if [[ $pair == new-new ]]; then EXPECT_TITLE="Tea 100 g"; fi
        fi
        go test -count=1 -v -tags integration ./tests/contract
    done
    compose stop -t 18 catalog
    MATRIX_NEW_DRAFT="" run_smoke drafts
    exit 0
fi

private_marker="private-$project"
export SMOKE_RESOURCE_ATTRIBUTES="smoke.marker=$private_marker"
export ORDERS_TEST_SHUTDOWN_TIMEOUT=8s
test_shutdown() {
    ORDERS_CONTAINER=$(compose ps -q orders)
    export ORDERS_CONTAINER
    SMOKE_SHUTDOWN="$1" run_smoke shutdown
}
stop_cleanly() {
    compose stop -t "$2" "$1"
    [[ $(docker inspect --format '{{.State.ExitCode}}' "$(compose ps -a -q "$1")") == 0 ]]
}
start_pair
if [[ $mode == runtime ]]; then
    stop_cleanly orders 18
    stop_cleanly catalog 18
    start_pair -f dev/runtime.yaml
    for svc in catalog orders; do
        docker inspect "$(compose ps -q "$svc")" | jq -e '
            .[0] | .HostConfig.NanoCpus == 500000000 and
            .HostConfig.Memory == 268435456 and .HostConfig.MemorySwap == 268435456 and
            all(.Config.Env[]; test("^(GOMAXPROCS|GOGC)=") | not)
        ' >/dev/null || { echo "Unexpected runtime configuration for $svc" >&2; exit 1; }
    done
    run_smoke services
    test_shutdown runtime
    stop_cleanly catalog 18
    stop_cleanly collector 10
    SMOKE_MARKER="$private_marker" run_smoke runtime
    exit 0
fi
export EXPECT_TITLE="Tea 100 g"
go test -count=1 -tags integration -v ./tests/contract
compose exec -T db psql -v ON_ERROR_STOP=1 -U catalog_migrator -d catalog \
    -c 'REVOKE SELECT ON public.products FROM catalog_app'
[[ $(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$CATALOG_ADMIN_URL/readyz") == 503 ]]
compose exec -T db psql -v ON_ERROR_STOP=1 -U catalog_migrator -d catalog \
    -c 'GRANT SELECT ON public.products TO catalog_app'
wait_ready "$CATALOG_ADMIN_URL"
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
run_smoke services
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
refresh_db_port
wait_ready "$CATALOG_ADMIN_URL"
wait_ready "$ORDERS_ADMIN_URL"
[[ $(post "$SMOKE_KEY") == 201 ]]
cmp "$scratch/body" "$scratch/saved"
test_shutdown drain
start_pair
test_shutdown forced
stop_cleanly catalog 18
stop_cleanly collector 10
SMOKE_TRACE="$live_trace" SMOKE_MARKER="$private_marker" run_smoke telemetry
compose logs --no-log-prefix collector >"$scratch/collector.log"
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
SMOKE_NETWORK="${project}_default" bash dev/smoke.sh
